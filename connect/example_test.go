package aipconnect_test

import (
	"context"
	"fmt"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connectinprocess"
	"google.golang.org/protobuf/types/known/wrapperspb"

	"github.com/AndreiCocan/golang-aip/aipstatus"
	"github.com/AndreiCocan/golang-aip/codes"
	aipconnect "github.com/AndreiCocan/golang-aip/connect"
	"github.com/AndreiCocan/golang-aip/fields"
)

func Example() {
	// Convert an aipstatus.Error to a Connect error with google.rpc details and decode it back.
	domain := aipstatus.MustNewDomain("library.example.com")
	statusErr := domain.NotFound(
		"BOOK_NOT_FOUND",
		"Book was not found.",
		aipstatus.Options{Metadata: map[string]string{"resource": "publishers/acme/books/les-miserables"}},
	)

	cerr, err := aipconnect.ToError(statusErr)
	if err != nil {
		panic(err)
	}
	decoded, err := aipconnect.FromError(cerr)
	if err != nil {
		panic(err)
	}
	fmt.Println(cerr.Code(), decoded.Code(), decoded.ErrorInfo().Reason)
	// Output:
	// not_found NOT_FOUND BOOK_NOT_FOUND
}

func ExampleToError_stripDebugInfo() {
	// Strip internal DebugInfo while preserving client-facing RetryInfo details on the wire.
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

	cerr, err := aipconnect.ToError(statusErr, aipconnect.ErrorOptions{StripDebugInfo: true})
	if err != nil {
		panic(err)
	}
	decoded, err := aipconnect.FromError(cerr)
	if err != nil {
		panic(err)
	}
	retry, _ := aipstatus.DetailAs[aipstatus.RetryInfo](decoded)
	_, hasDebug := aipstatus.DetailAs[aipstatus.DebugInfo](decoded)
	fmt.Println(cerr.Code(), retry.RetryDelay, hasDebug)
	// Output:
	// resource_exhausted 2s false
}

func ExampleSetFieldMask() {
	// Write a partial-response field mask header on a Connect client and parse it on the server.
	var hdr connect.Header
	if err := aipconnect.SetFieldMask(&hdr, fields.MustParse("title,author")); err != nil {
		panic(err)
	}
	mask, err := aipconnect.ExtractFieldMask(&hdr)
	if err != nil {
		panic(err)
	}
	fmt.Println(mask.String())
	// Output:
	// title,author
}

func ExampleRequestLocale() {
	// Send Accept-Language headers via Connect and negotiate the best supported locale.
	var hdr connect.Header
	enUS := codes.MustParseLanguage("en-US")
	frFR := codes.MustParseLanguage("fr-FR")

	if err := aipconnect.SetAcceptLanguage(&hdr, frFR, enUS); err != nil {
		panic(err)
	}
	locale, matched, err := aipconnect.RequestLocale(&hdr, []codes.Language{enUS, frFR}, enUS)
	if err != nil {
		panic(err)
	}
	fmt.Println(locale.String(), matched)
	// Output:
	// fr-FR true
}

func ExampleNewServerInterceptor_workflow() {
	// Run an in-process Connect client and server with field mask and locale context propagation.
	enUS := codes.MustParseLanguage("en-US")
	frFR := codes.MustParseLanguage("fr-FR")
	spec := connect.Spec{
		Procedure:  "/library.v1.LibraryService/GetBook",
		StreamType: connect.StreamTypeUnary,
	}

	srv := connect.NewServer(aipconnect.MustNewServerInterceptor(aipconnect.InterceptorConfig{
		SupportedLanguages: []codes.Language{enUS, frFR},
		DefaultLocale:      enUS,
		Errors: aipconnect.ErrorOptions{
			ErrorDomain:    "library.example.com",
			StripDebugInfo: true,
		},
	}))
	srv.Register(connect.Method{
		Spec: spec,
		Handler: func(ctx context.Context, _ connect.Spec, stream connect.ServerStream) error {
			var req wrapperspb.StringValue
			if err := stream.Receive(&req); err != nil {
				return err
			}
			mask, _ := fields.MaskFromContext(ctx)
			locale, _ := codes.LanguageFromContext(ctx)
			return stream.Send(wrapperspb.String(req.GetValue() + " " + mask.String() + " " + locale.String()))
		},
	})

	client := connect.NewClient(connectinprocess.New(srv))
	ctx, info := connect.NewClientContext(context.Background())
	if err := aipconnect.SetFieldMask(info.RequestHeader(), fields.MustParse("title,author")); err != nil {
		panic(err)
	}
	if err := aipconnect.SetAcceptLanguage(info.RequestHeader(), frFR); err != nil {
		panic(err)
	}

	var res wrapperspb.StringValue
	if err := client.CallUnary(ctx, spec, wrapperspb.String("publishers/acme/books/les-miserables"), &res); err != nil {
		panic(err)
	}
	fmt.Println(res.GetValue())
	// Output:
	// publishers/acme/books/les-miserables title,author fr-FR
}
