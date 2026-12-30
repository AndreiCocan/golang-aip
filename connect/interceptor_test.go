package aipconnect

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	"connectrpc.com/connect/v2/connectinprocess"
	"google.golang.org/protobuf/types/known/wrapperspb"

	"github.com/AndreiCocan/golang-aip/aipstatus"
	"github.com/AndreiCocan/golang-aip/codes"
	"github.com/AndreiCocan/golang-aip/fields"
)

func TestNewServerInterceptorValidation(t *testing.T) {
	tests := []struct {
		name string
		cfgs []InterceptorConfig
	}{
		{"invalid domain", []InterceptorConfig{{Errors: ErrorOptions{ErrorDomain: "bad domain"}}}},
		{"invalid default error domain", []InterceptorConfig{{Errors: ErrorOptions{DefaultErrorDomain: "bad domain"}}}},
		{"invalid field mask header", []InterceptorConfig{{FieldMask: FieldMaskOptions{Header: "bad header"}}}},
		{"negative max field mask length", []InterceptorConfig{{FieldMask: FieldMaskOptions{MaxLength: -1}}}},
		{"invalid mask sub-config validated even when disabled", []InterceptorConfig{{DisableFieldMask: true, FieldMask: FieldMaskOptions{MaxLength: -1}}}},
		{"negative max accept-language length", []InterceptorConfig{{Locale: LocaleOptions{MaxLength: -1}}}},
		{"negative max accept-language items", []InterceptorConfig{{Locale: LocaleOptions{MaxItems: -1}}}},
		{"invalid locale sub-config validated even when disabled", []InterceptorConfig{{DisableLocale: true, Locale: LocaleOptions{MaxItems: -1}}}},
		{"zero supported language", []InterceptorConfig{{SupportedLanguages: []codes.Language{{}}}}},
		{"multiple configs rejected", []InterceptorConfig{{}, {}}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := NewServerInterceptor(tt.cfgs...); !errors.Is(err, ErrInvalidOption) {
				t.Fatalf("NewServerInterceptor() error = %v, want %v", err, ErrInvalidOption)
			}
		})
	}

	t.Run("MustNewServerInterceptor panics on invalid option", func(t *testing.T) {
		defer func() {
			if r := recover(); r == nil {
				t.Fatal("expected panic")
			}
		}()
		MustNewServerInterceptor(InterceptorConfig{Errors: ErrorOptions{ErrorDomain: "bad domain"}})
	})
}

func TestServerInterceptorInProcess(t *testing.T) {
	enUS := codes.MustParseLanguage("en-US")
	frFR := codes.MustParseLanguage("fr-FR")

	unarySpec := connect.Spec{
		Procedure:  "/test.v1.BookService/GetBook",
		StreamType: connect.StreamTypeUnary,
	}
	streamSpec := connect.Spec{
		Procedure:  "/test.v1.BookService/WatchBooks",
		StreamType: connect.StreamTypeServer,
	}

	t.Run("extracts field mask and locale on unary and streaming RPCs", func(t *testing.T) {
		supported := []codes.Language{enUS, frFR}
		srv := connect.NewServer(MustNewServerInterceptor(InterceptorConfig{
			Errors:             ErrorOptions{ErrorDomain: "library.googleapis.com"},
			SupportedLanguages: supported,
			DefaultLocale:      enUS,
		}))
		supported[1] = enUS
		srv.Register(
			connect.Method{
				Spec: unarySpec,
				Handler: func(ctx context.Context, _ connect.Spec, stream connect.ServerStream) error {
					var req wrapperspb.StringValue
					if err := stream.Receive(&req); err != nil {
						return err
					}
					mask, hasMask := fields.MaskFromContext(ctx)
					locale, hasLocale := codes.LanguageFromContext(ctx)
					out := req.GetValue() + "|"
					if hasMask {
						out += mask.String()
					}
					out += "|"
					if hasLocale {
						out += locale.String()
					}
					return stream.Send(wrapperspb.String(out))
				},
			},
			connect.Method{
				Spec: streamSpec,
				Handler: func(ctx context.Context, _ connect.Spec, stream connect.ServerStream) error {
					var req wrapperspb.StringValue
					if err := stream.Receive(&req); err != nil {
						return err
					}
					locale, _ := codes.LanguageFromContext(ctx)
					if err := stream.Send(wrapperspb.String("one:" + locale.String())); err != nil {
						return err
					}
					return stream.Send(wrapperspb.String("two:" + locale.String()))
				},
			},
		)

		client := connect.NewClient(connectinprocess.New(srv))

		ctx, info := connect.NewClientContext(t.Context())
		if err := SetFieldMask(info.RequestHeader(), fields.MustParse("title,author")); err != nil {
			t.Fatal(err)
		}
		if err := SetAcceptLanguage(info.RequestHeader(), frFR, enUS); err != nil {
			t.Fatal(err)
		}
		var res wrapperspb.StringValue
		if err := client.CallUnary(ctx, unarySpec, wrapperspb.String("b1"), &res); err != nil {
			t.Fatalf("CallUnary() error = %v", err)
		}
		if res.GetValue() != "b1|title,author|fr-FR" {
			t.Fatalf("response = %q, want b1|title,author|fr-FR", res.GetValue())
		}

		var defaultRes wrapperspb.StringValue
		if err := client.CallUnary(t.Context(), unarySpec, wrapperspb.String("b2"), &defaultRes); err != nil {
			t.Fatalf("CallUnary(default) error = %v", err)
		}
		if defaultRes.GetValue() != "b2||en-US" {
			t.Fatalf("default response = %q, want b2||en-US", defaultRes.GetValue())
		}

		streamCtx, streamInfo := connect.NewClientContext(t.Context())
		if err := SetAcceptLanguage(streamInfo.RequestHeader(), frFR); err != nil {
			t.Fatal(err)
		}
		cs, err := client.CallServerStream(streamCtx, streamSpec, wrapperspb.String("watch"))
		if err != nil {
			t.Fatalf("CallServerStream() error = %v", err)
		}
		defer func() { _ = cs.Close() }()
		var got []string
		for {
			var msg wrapperspb.StringValue
			err := cs.Receive(&msg)
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				t.Fatalf("Receive() error = %v", err)
			}
			got = append(got, msg.GetValue())
		}
		if len(got) != 2 || got[0] != "one:fr-FR" || got[1] != "two:fr-FR" {
			t.Fatalf("stream messages = %v", got)
		}
	})

	t.Run("sub-config ErrorDomain overrides Errors.ErrorDomain", func(t *testing.T) {
		srv := connect.NewServer(MustNewServerInterceptor(InterceptorConfig{
			Errors:    ErrorOptions{ErrorDomain: "library.googleapis.com"},
			FieldMask: FieldMaskOptions{ErrorDomain: "masks.example.com"},
			Locale:    LocaleOptions{ErrorDomain: "locales.example.com"},
		}))
		srv.Register(connect.Method{
			Spec: unarySpec,
			Handler: func(_ context.Context, _ connect.Spec, stream connect.ServerStream) error {
				var req wrapperspb.StringValue
				if err := stream.Receive(&req); err != nil {
					return err
				}
				return stream.Send(&req)
			},
		})
		client := connect.NewClient(connectinprocess.New(srv))

		var res wrapperspb.StringValue
		ctxMask, infoMask := connect.NewClientContext(t.Context())
		infoMask.RequestHeader().Set(HeaderFieldMask, "title..bad")
		err := client.CallUnary(ctxMask, unarySpec, wrapperspb.String("x"), &res)
		decoded, decErr := FromError(err)
		if decErr != nil || decoded.ErrorInfo().Domain != "masks.example.com" {
			t.Fatalf("mask override domain = (%v, %v), want masks.example.com", decoded, decErr)
		}

		ctxLoc, infoLoc := connect.NewClientContext(t.Context())
		infoLoc.RequestHeader().Set(HeaderAcceptLanguage, "bad_tag")
		err = client.CallUnary(ctxLoc, unarySpec, wrapperspb.String("x"), &res)
		decoded, decErr = FromError(err)
		if decErr != nil || decoded.ErrorInfo().Domain != "locales.example.com" {
			t.Fatalf("locale override domain = (%v, %v), want locales.example.com", decoded, decErr)
		}
	})

	t.Run("opt-out flags, default locale without supported list, and short-circuit validation", func(t *testing.T) {
		deDE := codes.MustParseLanguage("de-DE")
		srv := connect.NewServer(MustNewServerInterceptor(InterceptorConfig{
			DisableFieldMask: true,
			DefaultLocale:    deDE,
		}))
		srv.Register(connect.Method{
			Spec: unarySpec,
			Handler: func(ctx context.Context, _ connect.Spec, stream connect.ServerStream) error {
				var req wrapperspb.StringValue
				if err := stream.Receive(&req); err != nil {
					return err
				}
				_, hasMask := fields.MaskFromContext(ctx)
				locale, _ := codes.LanguageFromContext(ctx)
				out := locale.String()
				if hasMask {
					out = "HAS_MASK:" + out
				}
				return stream.Send(wrapperspb.String(out))
			},
		})
		client := connect.NewClient(connectinprocess.New(srv))

		ctx, info := connect.NewClientContext(t.Context())
		info.RequestHeader().Set(HeaderFieldMask, "invalid..mask")
		info.RequestHeader().Set(HeaderAcceptLanguage, "fr-FR;q=0.8, fr-FR;q=0")
		var res wrapperspb.StringValue
		if err := client.CallUnary(ctx, unarySpec, wrapperspb.String("x"), &res); err != nil {
			t.Fatalf("CallUnary() error = %v", err)
		}
		if res.GetValue() != "de-DE" {
			t.Fatalf("response = %q, want de-DE", res.GetValue())
		}

		ctx2, info2 := connect.NewClientContext(t.Context())
		info2.RequestHeader().Set(HeaderAcceptLanguage, "fr-FR")
		if err := client.CallUnary(ctx2, unarySpec, wrapperspb.String("x"), &res); err != nil {
			t.Fatalf("CallUnary(fr-FR) error = %v", err)
		}
		if res.GetValue() != "fr-FR" {
			t.Fatalf("response = %q, want fr-FR", res.GetValue())
		}
	})

	t.Run("DisableLocale leaves locale unset and nil next returns nil", func(t *testing.T) {
		ic := MustNewServerInterceptor(InterceptorConfig{DisableLocale: true})
		fn := ic(nil)
		if err := fn(t.Context(), unarySpec, nil); err != nil {
			t.Fatalf("nil next returned %v, want nil", err)
		}
		called := false
		fn2 := ic(func(ctx context.Context, _ connect.Spec, _ connect.ServerStream) error {
			called = true
			if _, ok := codes.LanguageFromContext(ctx); ok {
				t.Errorf("expected no locale when DisableLocale is true")
			}
			return nil
		})
		if err := fn2(t.Context(), unarySpec, nil); err != nil || !called {
			t.Fatalf("fn2 = (%v, called=%v)", err, called)
		}
	})

	t.Run("DefaultErrorDomain rewrites extraction and handler default domains", func(t *testing.T) {
		srv := connect.NewServer(MustNewServerInterceptor(InterceptorConfig{
			Errors: ErrorOptions{DefaultErrorDomain: "library.example.com"},
		}))
		srv.Register(connect.Method{
			Spec: unarySpec,
			Handler: func(_ context.Context, _ connect.Spec, stream connect.ServerStream) error {
				var req wrapperspb.StringValue
				if err := stream.Receive(&req); err != nil {
					return err
				}
				if req.GetValue() == "field" {
					_, err := fields.Parse("title..bad")
					return err
				}
				return errors.New("secret")
			},
		})
		client := connect.NewClient(connectinprocess.New(srv))

		badCtx, badInfo := connect.NewClientContext(t.Context())
		badInfo.RequestHeader().Set(HeaderFieldMask, "title..bad")
		var res wrapperspb.StringValue
		err := client.CallUnary(badCtx, unarySpec, wrapperspb.String("ok"), &res)
		decoded, decErr := FromError(err)
		if decErr != nil || decoded.ErrorInfo().Domain != "library.example.com" {
			t.Fatalf("extraction decoded = (%v, %v), want domain library.example.com", decoded, decErr)
		}

		err = client.CallUnary(t.Context(), unarySpec, wrapperspb.String("field"), &res)
		decoded, decErr = FromError(err)
		if decErr != nil || decoded.ErrorInfo().Domain != "library.example.com" {
			t.Fatalf("handler field decoded = (%v, %v), want domain library.example.com", decoded, decErr)
		}

		err = client.CallUnary(t.Context(), unarySpec, wrapperspb.String("opaque"), &res)
		decoded, decErr = FromError(err)
		if decErr != nil || decoded.ErrorInfo().Domain != "library.example.com" {
			t.Fatalf("opaque decoded = (%v, %v), want domain library.example.com", decoded, decErr)
		}
	})
}

func TestServerInterceptorMultiProtocolHTTP(t *testing.T) {
	enUS := codes.MustParseLanguage("en-US")
	frFR := codes.MustParseLanguage("fr-FR")

	echoSpec := connect.Spec{
		Procedure:  "/test.v1.LibraryService/Echo",
		StreamType: connect.StreamTypeUnary,
	}
	failStatusSpec := connect.Spec{
		Procedure:  "/test.v1.LibraryService/FailStatus",
		StreamType: connect.StreamTypeUnary,
	}
	failRemoteSpec := connect.Spec{
		Procedure:  "/test.v1.LibraryService/FailRemote",
		StreamType: connect.StreamTypeUnary,
	}
	streamFailSpec := connect.Spec{
		Procedure:  "/test.v1.LibraryService/StreamFail",
		StreamType: connect.StreamTypeServer,
	}

	downstreamSrv := connect.NewServer()
	downstreamSrv.Register(connect.Method{
		Spec: failRemoteSpec,
		Handler: func(context.Context, connect.Spec, connect.ServerStream) error {
			return connect.NewError(connect.CodePermissionDenied, "secret downstream detail")
		},
	})
	downstreamClient := connect.NewClient(connectinprocess.New(downstreamSrv))

	srv := connect.NewServer(MustNewServerInterceptor(InterceptorConfig{
		SupportedLanguages: []codes.Language{enUS, frFR},
		DefaultLocale:      enUS,
		Errors: ErrorOptions{
			ErrorDomain:    "library.googleapis.com",
			StripDebugInfo: true,
		},
	}))
	srv.Register(
		connect.Method{
			Spec: echoSpec,
			Handler: func(ctx context.Context, _ connect.Spec, stream connect.ServerStream) error {
				var req wrapperspb.StringValue
				if err := stream.Receive(&req); err != nil {
					return err
				}
				mask, _ := fields.MaskFromContext(ctx)
				locale, _ := codes.LanguageFromContext(ctx)
				return stream.Send(wrapperspb.String(mask.String() + "|" + locale.String()))
			},
		},
		connect.Method{
			Spec: failStatusSpec,
			Handler: func(_ context.Context, _ connect.Spec, stream connect.ServerStream) error {
				var req wrapperspb.StringValue
				if err := stream.Receive(&req); err != nil {
					return err
				}
				return aipstatus.MustNew(
					aipstatus.CodeResourceExhausted,
					"Rate limit exceeded.",
					aipstatus.ErrorInfo{
						Reason:   "RATE_LIMIT_EXCEEDED",
						Domain:   "library.googleapis.com",
						Metadata: map[string]string{"resource": req.GetValue()},
					},
					aipstatus.Options{
						Details: []aipstatus.Detail{
							aipstatus.RetryInfo{RetryDelay: 3 * time.Second},
							aipstatus.LocalizedMessage{Locale: "fr-FR", Message: "Limite dépassée."},
							aipstatus.DebugInfo{Detail: "must be stripped"},
						},
					},
				)
			},
		},
		connect.Method{
			Spec: failRemoteSpec,
			Handler: func(ctx context.Context, _ connect.Spec, stream connect.ServerStream) error {
				var req wrapperspb.StringValue
				if err := stream.Receive(&req); err != nil {
					return err
				}
				var res wrapperspb.StringValue
				return downstreamClient.CallUnary(ctx, failRemoteSpec, &req, &res)
			},
		},
		connect.Method{
			Spec: streamFailSpec,
			Handler: func(_ context.Context, _ connect.Spec, stream connect.ServerStream) error {
				var req wrapperspb.StringValue
				if err := stream.Receive(&req); err != nil {
					return err
				}
				if err := stream.Send(wrapperspb.String("first")); err != nil {
					return err
				}
				return aipstatus.MustNew(
					aipstatus.CodeAborted,
					"Stream aborted.",
					aipstatus.ErrorInfo{Reason: "STREAM_ABORTED", Domain: "library.googleapis.com"},
				)
			},
		},
	)

	mux := http.NewServeMux()
	connecthttp.Mount(mux, srv)
	httpSrv := httptest.NewUnstartedServer(mux)
	httpSrv.EnableHTTP2 = true
	httpSrv.StartTLS()
	t.Cleanup(httpSrv.Close)

	protocols := []struct {
		name string
		opts []connecthttp.Option
	}{
		{"connect", nil},
		{"grpc", []connecthttp.Option{connecthttp.WithGRPC()}},
		{"grpcweb", []connecthttp.Option{connecthttp.WithGRPCWeb()}},
	}

	for _, protoCase := range protocols {
		t.Run(protoCase.name, func(t *testing.T) {
			transport := connecthttp.NewTransport(httpSrv.Client(), httpSrv.URL, protoCase.opts...)
			client := connect.NewClient(transport)

			ctx, info := connect.NewClientContext(t.Context())
			if err := SetFieldMask(info.RequestHeader(), fields.MustParse("title,author")); err != nil {
				t.Fatal(err)
			}
			if err := SetAcceptLanguage(info.RequestHeader(), frFR); err != nil {
				t.Fatal(err)
			}
			var echoRes wrapperspb.StringValue
			if err := client.CallUnary(ctx, echoSpec, wrapperspb.String("hi"), &echoRes); err != nil {
				t.Fatalf("Echo() error = %v", err)
			}
			if echoRes.GetValue() != "title,author|fr-FR" {
				t.Fatalf("Echo() = %q, want title,author|fr-FR", echoRes.GetValue())
			}

			var failRes wrapperspb.StringValue
			err := client.CallUnary(t.Context(), failStatusSpec, wrapperspb.String("books/1"), &failRes)
			if err == nil {
				t.Fatalf("FailStatus() succeeded, want error")
			}
			decoded, decErr := FromError(err)
			if decErr != nil {
				t.Fatalf("FromError(FailStatus) error = %v", decErr)
			}
			if decoded.Code() != aipstatus.CodeResourceExhausted || decoded.ErrorInfo().Reason != "RATE_LIMIT_EXCEEDED" {
				t.Errorf("decoded = (%v, %+v)", decoded.Code(), decoded.ErrorInfo())
			}
			if retry, ok := aipstatus.DetailAs[aipstatus.RetryInfo](decoded); !ok || retry.RetryDelay != 3*time.Second {
				t.Errorf("RetryInfo = (%+v, %v)", retry, ok)
			}
			if lm, ok := aipstatus.DetailAs[aipstatus.LocalizedMessage](decoded); !ok || lm.Locale != "fr-FR" {
				t.Errorf("LocalizedMessage = (%+v, %v)", lm, ok)
			}
			if _, ok := aipstatus.DetailAs[aipstatus.DebugInfo](decoded); ok {
				t.Errorf("expected DebugInfo stripped over wire")
			}

			remoteErr := client.CallUnary(t.Context(), failRemoteSpec, wrapperspb.String("x"), &failRes)
			decodedRemote, decErr := FromError(remoteErr)
			if decErr != nil {
				t.Fatalf("FromError(FailRemote) error = %v", decErr)
			}
			if decodedRemote.Code() != aipstatus.CodeInternal || decodedRemote.Message() != "Internal server error." || decodedRemote.ErrorInfo().Reason != ReasonInternal {
				t.Errorf("remote error leaked or wrong status: %v", decodedRemote)
			}

			badCtx, badInfo := connect.NewClientContext(t.Context())
			badInfo.RequestHeader().Set(HeaderFieldMask, "title..bad")
			badErr := client.CallUnary(badCtx, echoSpec, wrapperspb.String("x"), &failRes)
			decodedBad, decErr := FromError(badErr)
			if decErr != nil {
				t.Fatalf("FromError(bad mask) error = %v", decErr)
			}
			if decodedBad.Code() != aipstatus.CodeInvalidArgument || decodedBad.ErrorInfo().Reason != fields.ReasonInvalidSyntax {
				t.Errorf("bad mask status = (%v, %+v)", decodedBad.Code(), decodedBad.ErrorInfo())
			}

			cs, err := client.CallServerStream(t.Context(), streamFailSpec, wrapperspb.String("go"))
			if err != nil {
				t.Fatalf("CallServerStream() error = %v", err)
			}
			defer func() { _ = cs.Close() }()
			var first wrapperspb.StringValue
			if err := cs.Receive(&first); err != nil || first.GetValue() != "first" {
				t.Fatalf("first stream msg = (%q, %v)", first.GetValue(), err)
			}
			var second wrapperspb.StringValue
			streamErr := cs.Receive(&second)
			decodedStream, decErr := FromError(streamErr)
			if decErr != nil {
				t.Fatalf("FromError(stream) error = %v", decErr)
			}
			if decodedStream.Code() != aipstatus.CodeAborted || decodedStream.ErrorInfo().Reason != "STREAM_ABORTED" {
				t.Errorf("stream status = (%v, %+v)", decodedStream.Code(), decodedStream.ErrorInfo())
			}
		})
	}
}

func BenchmarkServerInterceptor(b *testing.B) {
	enUS := codes.MustParseLanguage("en-US")
	frFR := codes.MustParseLanguage("fr-FR")

	ic := MustNewServerInterceptor(InterceptorConfig{
		SupportedLanguages: []codes.Language{enUS, frFR},
		DefaultLocale:      enUS,
	})
	spec := connect.Spec{
		Procedure:  "/bench.v1.Service/Get",
		StreamType: connect.StreamTypeUnary,
	}
	srv := connect.NewServer(ic)
	srv.Register(connect.Method{
		Spec: spec,
		Handler: func(context.Context, connect.Spec, connect.ServerStream) error {
			return nil
		},
	})

	info := &connect.CallInfo{}
	info.RequestHeader().Set(HeaderFieldMask, "name,title,author.name")
	info.RequestHeader().Set(HeaderAcceptLanguage, "fr-FR, en-US;q=0.8")
	ctx := b.Context()

	b.ReportAllocs()
	for b.Loop() {
		if err := srv.Call(ctx, spec.Procedure, info, nil); err != nil {
			b.Fatal(err)
		}
	}
}
