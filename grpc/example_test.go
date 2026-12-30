package aipgrpc_test

import (
	"context"
	"fmt"
	"net"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/test/bufconn"
	"google.golang.org/protobuf/types/known/wrapperspb"

	"github.com/AndreiCocan/golang-aip/aipstatus"
	"github.com/AndreiCocan/golang-aip/codes"
	"github.com/AndreiCocan/golang-aip/fields"
	aipgrpc "github.com/AndreiCocan/golang-aip/grpc"
)

func Example() {
	// Convert an aipstatus.Error to a gRPC status with google.rpc details and decode it back.
	domain := aipstatus.MustNewDomain("library.example.com")
	statusErr := domain.NotFound(
		"BOOK_NOT_FOUND",
		"Book was not found.",
		aipstatus.Options{Metadata: map[string]string{"resource": "publishers/acme/books/les-miserables"}},
	)

	st, err := aipgrpc.ToStatus(statusErr)
	if err != nil {
		panic(err)
	}
	decoded, err := aipgrpc.FromStatus(st)
	if err != nil {
		panic(err)
	}
	fmt.Println(st.Code(), decoded.Code(), decoded.ErrorInfo().Reason)
	// Output:
	// NotFound NOT_FOUND BOOK_NOT_FOUND
}

func ExampleToError() {
	// Round-trip error details over gRPC while stripping internal DebugInfo at the boundary.
	domain := aipstatus.MustNewDomain("library.example.com")
	statusErr := domain.ResourceExhausted(
		"RATE_LIMIT_EXCEEDED",
		"Rate limit exceeded.",
		aipstatus.Options{
			Details: []aipstatus.Detail{
				aipstatus.RetryInfo{RetryDelay: 2 * time.Second},
				aipstatus.DebugInfo{Detail: "internal trace"},
			},
		},
	)

	wireErr := aipgrpc.ToError(statusErr, aipgrpc.ErrorOptions{
		ErrorDomain:    "library.example.com",
		StripDebugInfo: true,
	})
	decoded, err := aipgrpc.FromError(wireErr)
	if err != nil {
		panic(err)
	}
	retry, _ := aipstatus.DetailAs[aipstatus.RetryInfo](decoded)
	_, hasDebug := aipstatus.DetailAs[aipstatus.DebugInfo](decoded)
	fmt.Println(decoded.Code(), decoded.ErrorInfo().Reason, retry.RetryDelay, hasDebug)
	// Output:
	// RESOURCE_EXHAUSTED RATE_LIMIT_EXCEEDED 2s false
}

func ExampleSetFieldMask() {
	// Attach a partial-response field mask to outgoing metadata and extract it on the server.
	outCtx, err := aipgrpc.SetFieldMask(context.Background(), fields.MustParse("title,author.name"))
	if err != nil {
		panic(err)
	}
	md, _ := metadata.FromOutgoingContext(outCtx)

	inCtx := metadata.NewIncomingContext(context.Background(), md)
	mask, err := aipgrpc.ExtractFieldMask(inCtx)
	if err != nil {
		panic(err)
	}
	fmt.Println(mask.String())
	// Output:
	// title,author.name
}

func ExampleSetAcceptLanguage() {
	// Send Accept-Language preferences in outgoing metadata and negotiate a supported locale.
	enUS := codes.MustParseLanguage("en-US")
	frFR := codes.MustParseLanguage("fr-FR")

	outCtx, err := aipgrpc.SetAcceptLanguage(context.Background(), frFR, enUS)
	if err != nil {
		panic(err)
	}
	md, _ := metadata.FromOutgoingContext(outCtx)

	inCtx := metadata.NewIncomingContext(context.Background(), md)
	locale, matched, err := aipgrpc.RequestLocale(inCtx, []codes.Language{enUS, frFR}, enUS)
	if err != nil {
		panic(err)
	}
	fmt.Println(locale.String(), matched)
	// Output:
	// fr-FR true
}

func ExampleNewUnaryServerInterceptor_workflow() {
	// Wire unary and stream interceptors on an in-memory bufconn gRPC server.
	enUS := codes.MustParseLanguage("en-US")
	frFR := codes.MustParseLanguage("fr-FR")
	cfg := aipgrpc.InterceptorConfig{
		SupportedLanguages: []codes.Language{enUS, frFR},
		DefaultLocale:      enUS,
		Errors: aipgrpc.ErrorOptions{
			ErrorDomain:    "library.example.com",
			StripDebugInfo: true,
		},
	}

	desc := grpc.ServiceDesc{
		ServiceName: "library.v1.LibraryService",
		HandlerType: (*any)(nil),
		Methods: []grpc.MethodDesc{
			{
				MethodName: "GetBook",
				Handler: func(_ any, ctx context.Context, dec func(any) error, interceptor grpc.UnaryServerInterceptor) (any, error) {
					req := new(wrapperspb.StringValue)
					if err := dec(req); err != nil {
						return nil, err
					}
					handler := func(ctx context.Context, req any) (any, error) {
						mask, _ := fields.MaskFromContext(ctx)
						locale, _ := codes.LanguageFromContext(ctx)
						name := req.(*wrapperspb.StringValue).GetValue()
						return wrapperspb.String(name + " " + mask.String() + " " + locale.String()), nil
					}
					return interceptor(ctx, req, &grpc.UnaryServerInfo{FullMethod: "/library.v1.LibraryService/GetBook"}, handler)
				},
			},
		},
		Streams: []grpc.StreamDesc{
			{
				StreamName:    "WatchBooks",
				ServerStreams: true,
				Handler: func(_ any, stream grpc.ServerStream) error {
					locale, _ := codes.LanguageFromContext(stream.Context())
					return stream.SendMsg(wrapperspb.String("stream:" + locale.String()))
				},
			},
		},
	}

	lis := bufconn.Listen(1 << 20)
	srv := grpc.NewServer(
		grpc.UnaryInterceptor(aipgrpc.MustNewUnaryServerInterceptor(cfg)),
		grpc.StreamInterceptor(aipgrpc.MustNewStreamServerInterceptor(cfg)),
	)
	srv.RegisterService(&desc, struct{}{})
	go func() { _ = srv.Serve(lis) }()
	defer srv.GracefulStop()

	conn, err := grpc.NewClient(
		"passthrough:///bufnet",
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) {
			return lis.DialContext(ctx)
		}),
		grpc.WithTransportCredentials(insecure.NewCredentials()),
	)
	if err != nil {
		panic(err)
	}
	defer func() { _ = conn.Close() }()

	ctx, err := aipgrpc.SetFieldMask(context.Background(), fields.MustParse("title,author"))
	if err != nil {
		panic(err)
	}
	ctx, err = aipgrpc.SetAcceptLanguage(ctx, frFR, enUS)
	if err != nil {
		panic(err)
	}

	var unaryResp wrapperspb.StringValue
	if err := conn.Invoke(ctx, "/library.v1.LibraryService/GetBook", wrapperspb.String("publishers/acme/books/les-miserables"), &unaryResp); err != nil {
		panic(err)
	}

	stream, err := conn.NewStream(ctx, &desc.Streams[0], "/library.v1.LibraryService/WatchBooks")
	if err != nil {
		panic(err)
	}
	var streamResp wrapperspb.StringValue
	if err := stream.RecvMsg(&streamResp); err != nil {
		panic(err)
	}

	fmt.Println(unaryResp.GetValue())
	fmt.Println(streamResp.GetValue())
	// Output:
	// publishers/acme/books/les-miserables title,author fr-FR
	// stream:fr-FR
}
