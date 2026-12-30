package aipgrpc

import (
	"context"
	"errors"
	"io"
	"net"
	"strings"
	"testing"

	"google.golang.org/grpc"
	grpccodes "google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	grpcstatus "google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
	"google.golang.org/protobuf/types/known/wrapperspb"

	"github.com/AndreiCocan/golang-aip/aipstatus"
	"github.com/AndreiCocan/golang-aip/codes"
	"github.com/AndreiCocan/golang-aip/fields"
)

func TestNewInterceptorValidation(t *testing.T) {
	tests := []struct {
		name string
		cfgs []InterceptorConfig
	}{
		{"invalid_domain", []InterceptorConfig{{Errors: ErrorOptions{ErrorDomain: "bad domain"}}}},
		{"invalid_default_error_domain", []InterceptorConfig{{Errors: ErrorOptions{DefaultErrorDomain: "bad domain"}}}},
		{"invalid_metadata_key", []InterceptorConfig{{FieldMask: FieldMaskOptions{MetadataKey: "mask-bin"}}}},
		{"invalid_max_mask_length", []InterceptorConfig{{FieldMask: FieldMaskOptions{MaxLength: -1}}}},
		{"invalid_mask_subconfig_even_when_disabled", []InterceptorConfig{{DisableFieldMask: true, FieldMask: FieldMaskOptions{MaxLength: -1}}}},
		{"invalid_max_accept_language_len", []InterceptorConfig{{Locale: LocaleOptions{MaxLength: -1}}}},
		{"invalid_max_accept_language_items", []InterceptorConfig{{Locale: LocaleOptions{MaxItems: -1}}}},
		{"invalid_locale_subconfig_even_when_disabled", []InterceptorConfig{{DisableLocale: true, Locale: LocaleOptions{MaxItems: -1}}}},
		{"zero_supported_language", []InterceptorConfig{{SupportedLanguages: []codes.Language{{}}}}},
		{"multiple_configs_rejected", []InterceptorConfig{{}, {}}},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := NewUnaryServerInterceptor(tc.cfgs...); !errors.Is(err, ErrInvalidOption) {
				t.Fatalf("NewUnaryServerInterceptor() error = %v, want %v", err, ErrInvalidOption)
			}
			if _, err := NewStreamServerInterceptor(tc.cfgs...); !errors.Is(err, ErrInvalidOption) {
				t.Fatalf("NewStreamServerInterceptor() error = %v, want %v", err, ErrInvalidOption)
			}
		})
	}

	t.Run("must_constructors_panic_on_invalid_option", func(t *testing.T) {
		assertPanics := func(fn func()) {
			t.Helper()
			defer func() {
				if r := recover(); r == nil {
					t.Fatalf("expected panic")
				}
			}()
			fn()
		}
		assertPanics(func() {
			MustNewUnaryServerInterceptor(InterceptorConfig{Errors: ErrorOptions{ErrorDomain: "bad domain"}})
		})
		assertPanics(func() {
			MustNewStreamServerInterceptor(InterceptorConfig{Errors: ErrorOptions{ErrorDomain: "bad domain"}})
		})
	})
}

func TestUnaryServerInterceptorDirect(t *testing.T) {
	enUS := codes.MustParseLanguage("en-US")
	frFR := codes.MustParseLanguage("fr-FR")

	t.Run("default_locale_is_en_US", func(t *testing.T) {
		interceptor := MustNewUnaryServerInterceptor()
		var gotLocale codes.Language
		var hasLocale, hasMask bool
		resp, err := interceptor(t.Context(), "req", nil, func(ctx context.Context, req any) (any, error) {
			_, hasMask = fields.MaskFromContext(ctx)
			gotLocale, hasLocale = codes.LanguageFromContext(ctx)
			return req, nil
		})
		if err != nil || resp != "req" {
			t.Fatalf("interceptor() = (%v, %v)", resp, err)
		}
		if hasMask {
			t.Errorf("expected no mask when omitted")
		}
		if !hasLocale || gotLocale != enUS {
			t.Errorf("locale = (%v, %v), want (%v, true)", gotLocale, hasLocale, enUS)
		}
	})

	t.Run("clones_supported_languages_and_subconfig_domain_override", func(t *testing.T) {
		supported := []codes.Language{enUS, frFR}
		interceptor := MustNewUnaryServerInterceptor(InterceptorConfig{
			SupportedLanguages: supported,
			DefaultLocale:      enUS,
			Errors:             ErrorOptions{ErrorDomain: "library.googleapis.com"},
			FieldMask:          FieldMaskOptions{ErrorDomain: "masks.example.com"},
			Locale:             LocaleOptions{ErrorDomain: "locales.example.com"},
		})
		supported[1] = enUS

		ctx := metadata.NewIncomingContext(t.Context(), metadata.Pairs(MetadataKeyAcceptLanguage, "fr;q=0.9"))
		var gotLocale codes.Language
		if _, err := interceptor(ctx, nil, nil, func(ctx context.Context, _ any) (any, error) {
			gotLocale, _ = codes.LanguageFromContext(ctx)
			return "ok", nil
		}); err != nil || gotLocale != frFR {
			t.Fatalf("got = (%v, %v), want (%v, nil)", gotLocale, err, frFR)
		}

		badMaskCtx := metadata.NewIncomingContext(t.Context(), metadata.Pairs(MetadataKeyFieldMask, "title..bad"))
		_, err := interceptor(badMaskCtx, nil, nil, func(context.Context, any) (any, error) { return "ok", nil })
		decoded, decErr := FromError(err)
		if decErr != nil || decoded.ErrorInfo().Domain != "masks.example.com" {
			t.Fatalf("mask override domain = (%v, %v), want masks.example.com", decoded, decErr)
		}

		badLocCtx := metadata.NewIncomingContext(t.Context(), metadata.Pairs(MetadataKeyAcceptLanguage, "bad_tag"))
		_, err = interceptor(badLocCtx, nil, nil, func(context.Context, any) (any, error) { return "ok", nil })
		decoded, decErr = FromError(err)
		if decErr != nil || decoded.ErrorInfo().Domain != "locales.example.com" {
			t.Fatalf("locale override domain = (%v, %v), want locales.example.com", decoded, decErr)
		}
	})

	t.Run("without_supported_languages_picks_first_acceptable_preference", func(t *testing.T) {
		interceptor := MustNewUnaryServerInterceptor()
		ctx := metadata.NewIncomingContext(t.Context(), metadata.Pairs(MetadataKeyAcceptLanguage, "de;q=0, fr-FR;q=0.9"))
		var gotLocale codes.Language
		_, err := interceptor(ctx, nil, nil, func(ctx context.Context, _ any) (any, error) {
			gotLocale, _ = codes.LanguageFromContext(ctx)
			return "ok", nil
		})
		if err != nil || gotLocale != frFR {
			t.Fatalf("got = (%v, %v), want (%v, nil)", gotLocale, err, frFR)
		}

		exclCtx := metadata.NewIncomingContext(t.Context(), metadata.Pairs(MetadataKeyAcceptLanguage, "fr-FR;q=0.8, fr-FR;q=0"))
		_, err = interceptor(exclCtx, nil, nil, func(ctx context.Context, _ any) (any, error) {
			gotLocale, _ = codes.LanguageFromContext(ctx)
			return "ok", nil
		})
		if err != nil || gotLocale != enUS {
			t.Fatalf("excluded got = (%v, %v), want fallback (%v, nil)", gotLocale, err, enUS)
		}
	})

	t.Run("default_error_domain_rewrites_default_domains", func(t *testing.T) {
		interceptor := MustNewUnaryServerInterceptor(InterceptorConfig{
			Errors: ErrorOptions{DefaultErrorDomain: "library.example.com"},
		})
		badCtx := metadata.NewIncomingContext(t.Context(), metadata.Pairs(MetadataKeyFieldMask, "title..bad"))
		_, err := interceptor(badCtx, nil, nil, func(context.Context, any) (any, error) {
			return "ok", nil
		})
		decoded, decErr := FromError(err)
		if decErr != nil || decoded.ErrorInfo().Domain != "library.example.com" {
			t.Fatalf("extraction error = (%v, %v), want domain library.example.com", decoded, decErr)
		}

		_, err = interceptor(t.Context(), nil, nil, func(context.Context, any) (any, error) {
			return nil, errors.New("secret")
		})
		decoded, decErr = FromError(err)
		if decErr != nil || decoded.ErrorInfo().Domain != "library.example.com" {
			t.Fatalf("fallback error = (%v, %v), want domain library.example.com", decoded, decErr)
		}
	})

	t.Run("without_mask_and_without_locale_leaves_context_unset", func(t *testing.T) {
		interceptor := MustNewUnaryServerInterceptor(InterceptorConfig{
			DisableFieldMask: true,
			DisableLocale:    true,
		})
		ctx := metadata.NewIncomingContext(t.Context(), metadata.Pairs(
			MetadataKeyFieldMask, "title..bad",
			MetadataKeyAcceptLanguage, "bad!!tag",
		))
		var hasMask, hasLocale bool
		_, err := interceptor(ctx, nil, nil, func(ctx context.Context, _ any) (any, error) {
			_, hasMask = fields.MaskFromContext(ctx)
			_, hasLocale = codes.LanguageFromContext(ctx)
			return "ok", nil
		})
		if err != nil {
			t.Fatalf("unexpected error = %v", err)
		}
		if hasMask || hasLocale {
			t.Fatalf("expected neither mask nor locale set")
		}
	})

	t.Run("short_circuits_invalid_metadata_and_maps_handler_errors", func(t *testing.T) {
		interceptor := MustNewUnaryServerInterceptor(InterceptorConfig{
			SupportedLanguages: []codes.Language{enUS, frFR},
			DefaultLocale:      enUS,
			Errors: ErrorOptions{
				ErrorDomain:               "library.googleapis.com",
				StripDebugInfo:            true,
				DisablePreserveGRPCStatus: true,
				FallbackMapper: func(err error) *aipstatus.Error {
					if errors.Is(err, io.EOF) {
						return aipstatus.MustNew(
							aipstatus.CodeUnavailable,
							"Upstream closed.",
							aipstatus.ErrorInfo{Reason: "UPSTREAM_EOF", Domain: "library.googleapis.com"},
						)
					}
					return nil
				},
			},
		})

		called := false
		badCtx := metadata.NewIncomingContext(t.Context(), metadata.Pairs(MetadataKeyFieldMask, "title..bad"))
		_, err := interceptor(badCtx, nil, nil, func(context.Context, any) (any, error) {
			called = true
			return "ok", nil
		})
		if called {
			t.Fatalf("handler must not be called on invalid field mask")
		}
		decoded, decErr := FromError(err)
		if decErr != nil || decoded.Code() != aipstatus.CodeInvalidArgument || decoded.ErrorInfo().Domain != "library.googleapis.com" {
			t.Fatalf("FromError() = (%v, %v)", decoded, decErr)
		}

		_, err = interceptor(t.Context(), nil, nil, func(context.Context, any) (any, error) {
			return nil, io.EOF
		})
		decoded, decErr = FromError(err)
		if decErr != nil || decoded.Code() != aipstatus.CodeUnavailable || decoded.ErrorInfo().Reason != "UPSTREAM_EOF" {
			t.Fatalf("mapped error = (%v, %v)", decoded, decErr)
		}

		var nilCtx context.Context
		if _, err := interceptor(nilCtx, nil, nil, nil); !errors.Is(err, ErrInvalidOption) {
			t.Fatalf("nil handler error = %v, want %v", err, ErrInvalidOption)
		}
	})
}

type fakeServerStream struct {
	grpc.ServerStream
	ctx context.Context //nolint:containedctx // Test double implementing grpc.ServerStream.Context().
}

func (f *fakeServerStream) Context() context.Context {
	return f.ctx
}

func TestStreamServerInterceptorDirect(t *testing.T) {
	enUS := codes.MustParseLanguage("en-US")
	frFR := codes.MustParseLanguage("fr-FR")

	t.Run("enriches_stream_context_and_converts_errors", func(t *testing.T) {
		interceptor := MustNewStreamServerInterceptor(InterceptorConfig{
			Errors:             ErrorOptions{ErrorDomain: "library.googleapis.com"},
			SupportedLanguages: []codes.Language{enUS, frFR},
			DefaultLocale:      enUS,
		})
		ctx := metadata.NewIncomingContext(t.Context(), metadata.Pairs(
			MetadataKeyFieldMask, "title,author",
			MetadataKeyAcceptLanguage, "fr;q=0.9",
		))
		ss := &fakeServerStream{ctx: ctx}

		var gotMask fields.Mask
		var gotLocale codes.Language
		err := interceptor(nil, ss, nil, func(_ any, stream grpc.ServerStream) error {
			gotMask, _ = fields.MaskFromContext(stream.Context())
			gotLocale, _ = codes.LanguageFromContext(stream.Context())
			return errors.New("secret failure")
		})
		if !gotMask.Equal(fields.MustParse("title,author")) {
			t.Errorf("mask = %v, want title,author", gotMask)
		}
		if gotLocale != frFR {
			t.Errorf("locale = %v, want fr-FR", gotLocale)
		}
		decoded, decErr := FromError(err)
		if decErr != nil || decoded.Code() != aipstatus.CodeInternal || strings.Contains(decoded.Message(), "secret") {
			t.Fatalf("FromError() = (%v, %v)", decoded, decErr)
		}
	})

	t.Run("does_not_wrap_stream_when_disabled", func(t *testing.T) {
		interceptor := MustNewStreamServerInterceptor(InterceptorConfig{DisableFieldMask: true, DisableLocale: true})
		ss := &fakeServerStream{ctx: t.Context()}
		var passed grpc.ServerStream
		if err := interceptor(nil, ss, nil, func(_ any, stream grpc.ServerStream) error {
			passed = stream
			return nil
		}); err != nil {
			t.Fatalf("unexpected error = %v", err)
		}
		if passed != ss {
			t.Fatalf("expected original ServerStream when context unchanged")
		}
	})

	t.Run("handles_nil_stream_and_handler_and_extraction_error", func(t *testing.T) {
		interceptor := MustNewStreamServerInterceptor()
		if err := interceptor(nil, nil, nil, nil); !errors.Is(err, ErrInvalidOption) {
			t.Fatalf("nil stream/handler error = %v, want %v", err, ErrInvalidOption)
		}
		if err := interceptor(nil, &fakeServerStream{ctx: t.Context()}, nil, nil); !errors.Is(err, ErrInvalidOption) {
			t.Fatalf("nil handler error = %v, want %v", err, ErrInvalidOption)
		}
		err := interceptor(nil, nil, nil, func(any, grpc.ServerStream) error {
			return errors.New("boom")
		})
		if decoded, decErr := FromError(err); decErr != nil || decoded.Code() != aipstatus.CodeInternal {
			t.Fatalf("nil stream handler error = (%v, %v)", decoded, decErr)
		}

		badSS := &fakeServerStream{
			ctx: metadata.NewIncomingContext(t.Context(), metadata.Pairs(MetadataKeyAcceptLanguage, "bad!!tag")),
		}
		if err := interceptor(nil, badSS, nil, nil); !errors.Is(err, ErrInvalidOption) {
			t.Fatalf("nil stream handler with bad metadata error = %v, want %v", err, ErrInvalidOption)
		}
		unary := MustNewUnaryServerInterceptor()
		if _, err := unary(badSS.Context(), nil, nil, nil); !errors.Is(err, ErrInvalidOption) {
			t.Fatalf("nil unary handler with bad metadata error = %v, want %v", err, ErrInvalidOption)
		}
		called := false
		err = interceptor(nil, badSS, nil, func(any, grpc.ServerStream) error {
			called = true
			return nil
		})
		if called {
			t.Fatalf("handler must not be called on metadata extraction failure")
		}
		if decoded, decErr := FromError(err); decErr != nil || decoded.Code() != aipstatus.CodeInvalidArgument {
			t.Fatalf("extraction error = (%v, %v)", decoded, decErr)
		}
	})
}

type echoService interface {
	Echo(context.Context, *wrapperspb.StringValue) (*wrapperspb.StringValue, error)
	StreamEcho(grpc.ServerStream) error
}

type echoServer struct {
	unaryFn  func(context.Context, *wrapperspb.StringValue) (*wrapperspb.StringValue, error)
	streamFn func(grpc.ServerStream) error
}

func (s *echoServer) Echo(ctx context.Context, req *wrapperspb.StringValue) (*wrapperspb.StringValue, error) {
	return s.unaryFn(ctx, req)
}

func (s *echoServer) StreamEcho(ss grpc.ServerStream) error {
	return s.streamFn(ss)
}

func echoUnaryHandler(srv any, ctx context.Context, dec func(any) error, interceptor grpc.UnaryServerInterceptor) (any, error) { //nolint:revive // Matches grpc.MethodDesc.Handler signature.
	in := new(wrapperspb.StringValue)
	if err := dec(in); err != nil {
		return nil, err
	}
	if interceptor == nil {
		return srv.(echoService).Echo(ctx, in)
	}
	info := &grpc.UnaryServerInfo{Server: srv, FullMethod: "/test.EchoService/Echo"}
	handler := func(ctx context.Context, req any) (any, error) {
		return srv.(echoService).Echo(ctx, req.(*wrapperspb.StringValue))
	}
	return interceptor(ctx, in, info, handler)
}

func echoStreamHandler(srv any, stream grpc.ServerStream) error {
	return srv.(echoService).StreamEcho(stream)
}

var echoServiceDesc = grpc.ServiceDesc{
	ServiceName: "test.EchoService",
	HandlerType: (*echoService)(nil),
	Methods: []grpc.MethodDesc{
		{MethodName: "Echo", Handler: echoUnaryHandler},
	},
	Streams: []grpc.StreamDesc{
		{StreamName: "StreamEcho", Handler: echoStreamHandler, ServerStreams: true, ClientStreams: true},
	},
}

func TestInterceptorsBufconnEndToEnd(t *testing.T) {
	enUS := codes.MustParseLanguage("en-US")
	frFR := codes.MustParseLanguage("fr-FR")

	cfg := InterceptorConfig{
		SupportedLanguages: []codes.Language{enUS, frFR},
		DefaultLocale:      enUS,
		Errors: ErrorOptions{
			ErrorDomain:    "library.googleapis.com",
			StripDebugInfo: true,
		},
	}

	srvImpl := &echoServer{
		unaryFn: func(ctx context.Context, req *wrapperspb.StringValue) (*wrapperspb.StringValue, error) {
			switch req.GetValue() {
			case "aip-error":
				return nil, aipstatus.MustNew(
					aipstatus.CodeNotFound,
					"Book was not found.",
					aipstatus.ErrorInfo{Reason: "BOOK_NOT_FOUND", Domain: "library.googleapis.com"},
					aipstatus.Options{
						Details: []aipstatus.Detail{
							aipstatus.DebugInfo{Detail: "internal trace"},
							aipstatus.ResourceInfo{ResourceType: "library.googleapis.com/Book", ResourceName: "books/1"},
						},
					},
				)
			case "opaque-error":
				return nil, errors.New("secret sql error")
			default:
				mask, hasMask := fields.MaskFromContext(ctx)
				locale, _ := codes.LanguageFromContext(ctx)
				maskStr := "<omitted>"
				if hasMask {
					maskStr = mask.String()
				}
				return wrapperspb.String(maskStr + "|" + locale.String()), nil
			}
		},
		streamFn: func(ss grpc.ServerStream) error {
			req := new(wrapperspb.StringValue)
			if err := ss.RecvMsg(req); err != nil {
				return err
			}
			if req.GetValue() == "fail" {
				return aipstatus.MustNew(
					aipstatus.CodePermissionDenied,
					"Permission denied.",
					aipstatus.ErrorInfo{Reason: "PERMISSION_DENIED", Domain: "library.googleapis.com"},
					aipstatus.Options{Details: []aipstatus.Detail{aipstatus.DebugInfo{Detail: "secret stream trace"}}},
				)
			}
			mask, hasMask := fields.MaskFromContext(ss.Context())
			locale, _ := codes.LanguageFromContext(ss.Context())
			maskStr := "<omitted>"
			if hasMask {
				maskStr = mask.String()
			}
			return ss.SendMsg(wrapperspb.String(maskStr + "|" + locale.String()))
		},
	}

	lis := bufconn.Listen(1 << 20)
	srv := grpc.NewServer(
		grpc.UnaryInterceptor(MustNewUnaryServerInterceptor(cfg)),
		grpc.StreamInterceptor(MustNewStreamServerInterceptor(cfg)),
	)
	srv.RegisterService(&echoServiceDesc, srvImpl)
	go func() {
		_ = srv.Serve(lis)
	}()
	t.Cleanup(func() {
		srv.GracefulStop()
		_ = lis.Close()
	})

	conn, err := grpc.NewClient(
		"passthrough:///bufnet",
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) {
			return lis.DialContext(ctx)
		}),
		grpc.WithTransportCredentials(insecure.NewCredentials()),
	)
	if err != nil {
		t.Fatalf("grpc.NewClient() error = %v", err)
	}
	t.Cleanup(func() {
		_ = conn.Close()
	})

	t.Run("unary_success_with_metadata_helpers_round_trip", func(t *testing.T) {
		ctx, err := SetFieldMask(t.Context(), fields.MustParse("title,author"))
		if err != nil {
			t.Fatalf("SetFieldMask() error = %v", err)
		}
		ctx, err = SetAcceptLanguage(ctx, frFR, enUS)
		if err != nil {
			t.Fatalf("SetAcceptLanguage() error = %v", err)
		}
		resp := new(wrapperspb.StringValue)
		if err := conn.Invoke(ctx, "/test.EchoService/Echo", wrapperspb.String("ok"), resp); err != nil {
			t.Fatalf("Invoke() error = %v", err)
		}
		if resp.GetValue() != "title,author|fr-FR" {
			t.Fatalf("resp = %q, want title,author|fr-FR", resp.GetValue())
		}

		clearedCtx, err := SetFieldMask(ctx, fields.Omitted())
		if err != nil {
			t.Fatalf("SetFieldMask(Omitted) error = %v", err)
		}
		clearedCtx, err = SetAcceptLanguage(clearedCtx)
		if err != nil {
			t.Fatalf("SetAcceptLanguage(empty) error = %v", err)
		}
		resp2 := new(wrapperspb.StringValue)
		if err := conn.Invoke(clearedCtx, "/test.EchoService/Echo", wrapperspb.String("ok"), resp2); err != nil {
			t.Fatalf("Invoke(cleared) error = %v", err)
		}
		if resp2.GetValue() != "<omitted>|en-US" {
			t.Fatalf("cleared resp = %q, want <omitted>|en-US", resp2.GetValue())
		}
	})

	t.Run("unary_default_locale_when_metadata_omitted", func(t *testing.T) {
		resp := new(wrapperspb.StringValue)
		if err := conn.Invoke(t.Context(), "/test.EchoService/Echo", wrapperspb.String("ok"), resp); err != nil {
			t.Fatalf("Invoke() error = %v", err)
		}
		if resp.GetValue() != "<omitted>|en-US" {
			t.Fatalf("resp = %q, want <omitted>|en-US", resp.GetValue())
		}
	})

	t.Run("unary_invalid_metadata_over_wire", func(t *testing.T) {
		ctx := metadata.NewOutgoingContext(t.Context(), metadata.Pairs(MetadataKeyFieldMask, "title..bad"))
		resp := new(wrapperspb.StringValue)
		err := conn.Invoke(ctx, "/test.EchoService/Echo", wrapperspb.String("ok"), resp)
		if grpcstatus.Code(err) != grpccodes.InvalidArgument {
			t.Fatalf("grpc code = %v, want InvalidArgument (err=%v)", grpcstatus.Code(err), err)
		}
		decoded, decErr := FromError(err)
		if decErr != nil {
			t.Fatalf("FromError() error = %v", decErr)
		}
		if decoded.Code() != aipstatus.CodeInvalidArgument || decoded.ErrorInfo().Domain != "library.googleapis.com" {
			t.Fatalf("decoded = %v", decoded)
		}
	})

	t.Run("unary_aip_error_strips_debug_info_over_wire", func(t *testing.T) {
		resp := new(wrapperspb.StringValue)
		err := conn.Invoke(t.Context(), "/test.EchoService/Echo", wrapperspb.String("aip-error"), resp)
		decoded, decErr := FromError(err)
		if decErr != nil {
			t.Fatalf("FromError() error = %v", decErr)
		}
		if decoded.Code() != aipstatus.CodeNotFound || decoded.ErrorInfo().Reason != "BOOK_NOT_FOUND" {
			t.Fatalf("decoded = %v", decoded)
		}
		if _, hasDebug := aipstatus.DetailAs[aipstatus.DebugInfo](decoded); hasDebug {
			t.Fatalf("expected DebugInfo stripped over wire")
		}
		if ri, ok := aipstatus.DetailAs[aipstatus.ResourceInfo](decoded); !ok || ri.ResourceName != "books/1" {
			t.Fatalf("ResourceInfo = (%+v, %v)", ri, ok)
		}
	})

	t.Run("unary_opaque_error_does_not_leak_over_wire", func(t *testing.T) {
		resp := new(wrapperspb.StringValue)
		err := conn.Invoke(t.Context(), "/test.EchoService/Echo", wrapperspb.String("opaque-error"), resp)
		decoded, decErr := FromError(err)
		if decErr != nil {
			t.Fatalf("FromError() error = %v", decErr)
		}
		if decoded.Code() != aipstatus.CodeInternal || strings.Contains(decoded.Message(), "sql") {
			t.Fatalf("decoded = %v", decoded)
		}
	})

	t.Run("stream_success_and_error_over_wire", func(t *testing.T) {
		streamDesc := &grpc.StreamDesc{StreamName: "StreamEcho", ServerStreams: true, ClientStreams: true}

		ctx, err := SetFieldMask(t.Context(), fields.MustParse("name,title"))
		if err != nil {
			t.Fatalf("SetFieldMask() error = %v", err)
		}
		ctx, err = SetAcceptLanguage(ctx, frFR)
		if err != nil {
			t.Fatalf("SetAcceptLanguage() error = %v", err)
		}
		cs, err := conn.NewStream(ctx, streamDesc, "/test.EchoService/StreamEcho")
		if err != nil {
			t.Fatalf("NewStream() error = %v", err)
		}
		if err := cs.SendMsg(wrapperspb.String("ok")); err != nil {
			t.Fatalf("SendMsg() error = %v", err)
		}
		resp := new(wrapperspb.StringValue)
		if err := cs.RecvMsg(resp); err != nil {
			t.Fatalf("RecvMsg() error = %v", err)
		}
		if resp.GetValue() != "name,title|fr-FR" {
			t.Fatalf("stream resp = %q, want name,title|fr-FR", resp.GetValue())
		}

		failCS, err := conn.NewStream(t.Context(), streamDesc, "/test.EchoService/StreamEcho")
		if err != nil {
			t.Fatalf("NewStream(fail) error = %v", err)
		}
		if err := failCS.SendMsg(wrapperspb.String("fail")); err != nil {
			t.Fatalf("SendMsg(fail) error = %v", err)
		}
		err = failCS.RecvMsg(new(wrapperspb.StringValue))
		decoded, decErr := FromError(err)
		if decErr != nil {
			t.Fatalf("FromError(stream) error = %v", decErr)
		}
		if decoded.Code() != aipstatus.CodePermissionDenied || decoded.ErrorInfo().Reason != "PERMISSION_DENIED" {
			t.Fatalf("stream decoded = %v", decoded)
		}
		if _, hasDebug := aipstatus.DetailAs[aipstatus.DebugInfo](decoded); hasDebug {
			t.Fatalf("expected stream DebugInfo stripped over wire")
		}
	})
}

func BenchmarkUnaryServerInterceptor(b *testing.B) {
	enUS := codes.MustParseLanguage("en-US")
	frFR := codes.MustParseLanguage("fr-FR")
	interceptor := MustNewUnaryServerInterceptor(InterceptorConfig{
		SupportedLanguages: []codes.Language{enUS, frFR},
		DefaultLocale:      enUS,
	})
	ctx := metadata.NewIncomingContext(context.Background(), metadata.Pairs(
		MetadataKeyFieldMask, "title,author",
		MetadataKeyAcceptLanguage, "fr;q=0.9, en;q=0.5",
	))
	handler := func(ctx context.Context, req any) (any, error) {
		_, _ = fields.MaskFromContext(ctx)
		_, _ = codes.LanguageFromContext(ctx)
		return req, nil
	}
	b.ReportAllocs()
	for b.Loop() {
		if _, err := interceptor(ctx, nil, nil, handler); err != nil {
			b.Fatalf("interceptor() error = %v", err)
		}
	}
}
