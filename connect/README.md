# github.com/AndreiCocan/golang-aip/connect

`package aipconnect` adapts Connect RPC v2 (`connectrpc.com/connect/v2`) servers and clients to the transport-agnostic core packages and protobuf converters in `golang-aip`.

## Installation

Requires Go 1.26.0 or later.

```bash
go get github.com/AndreiCocan/golang-aip/connect
```

## Overview

`aipconnect` provides unified request metadata handling and structured protobuf error details across Connect, gRPC, gRPC-Web, and Vanguard HTTP/JSON transcoding:

- **Server interceptor**: `NewServerInterceptor` / `MustNewServerInterceptor` handles both unary and streaming RPCs, extracting `X-Goog-FieldMask` into `fields.WithMask`, negotiating `Accept-Language` into `codes.WithLanguage`, and converting handler errors into `*connect.Error` values carrying standard `google.rpc` details.
- **Bidirectional error conversion**: `ToError` and `FromError` convert between `*aipstatus.Error` and `*connect.Error` using unprefixed protobuf detail type names compatible with Connect, gRPC, gRPC-Web, and Vanguard. Remote `*connect.Error` values are never passed through as client-facing errors by default; they are mapped to safe generic internal errors while retaining the original error in the local cause chain.
- **Header helpers**: Read and write `X-Goog-FieldMask` and `Accept-Language` on `*connect.Header` (`ExtractFieldMask`, `SetFieldMask`, `AcceptLanguages`, `RequestLocale`, `SetAcceptLanguage`).

All configured interceptors are immutable and safe for concurrent use.

## Recipes

### Server Interceptor (`InterceptorConfig` / `NewServerInterceptor`)

Construct the interceptor once at startup and pass it to `connect.NewServer`. Handlers read `fields.MaskFromContext` and `codes.LanguageFromContext` and return `*aipstatus.Error` values directly:

```go
package libraryconnect

import (
	"context"

	"connectrpc.com/connect/v2"
	"google.golang.org/protobuf/types/known/wrapperspb"

	"github.com/AndreiCocan/golang-aip/aipstatus"
	"github.com/AndreiCocan/golang-aip/codes"
	aipconnect "github.com/AndreiCocan/golang-aip/connect"
	"github.com/AndreiCocan/golang-aip/fields"
)

var errDomain = aipstatus.MustNewDomain("library.example.com")

func NewConnectServer() (*connect.Server, error) {
	enUS := codes.MustParseLanguage("en-US")
	frFR := codes.MustParseLanguage("fr-FR")

	interceptor, err := aipconnect.NewServerInterceptor(aipconnect.InterceptorConfig{
		SupportedLanguages: []codes.Language{enUS, frFR},
		DefaultLocale:      enUS,
		Errors: aipconnect.ErrorOptions{
			DefaultErrorDomain: errDomain.String(),
			StripDebugInfo:     true,
		},
	})
	if err != nil {
		return nil, err
	}

	srv := connect.NewServer(interceptor)
	srv.Register(connect.Method{
		Spec: connect.Spec{
			Procedure:  "/library.v1.LibraryService/GetBook",
			StreamType: connect.StreamTypeUnary,
		},
		Handler: func(ctx context.Context, _ connect.Spec, stream connect.ServerStream) error {
			var req wrapperspb.StringValue
			if err := stream.Receive(&req); err != nil {
				return err
			}

			mask, _ := fields.MaskFromContext(ctx)
			locale, _ := codes.LanguageFromContext(ctx)

			if req.GetValue() != "publishers/acme/books/les-miserables" {
				return errDomain.NotFound(
					"BOOK_NOT_FOUND",
					"Book was not found.",
					aipstatus.Options{
						Metadata: map[string]string{"resource": req.GetValue()},
					},
				)
			}

			return stream.Send(wrapperspb.String(req.GetValue() + " " + mask.String() + " " + locale.String()))
		},
	})

	return srv, nil
}
```

### Error Conversion and Client Headers (`ToError` / `FromError` / `SetFieldMask` / `SetAcceptLanguage`)

Attach `X-Goog-FieldMask` and `Accept-Language` on outgoing Connect v2 client calls via `connect.NewClientContext`, and decode structured `*connect.Error` details with `FromError`:

```go
package libraryconnect

import (
	"context"
	"fmt"

	"connectrpc.com/connect/v2"
	"google.golang.org/protobuf/types/known/wrapperspb"

	"github.com/AndreiCocan/golang-aip/aipstatus"
	"github.com/AndreiCocan/golang-aip/codes"
	aipconnect "github.com/AndreiCocan/golang-aip/connect"
	"github.com/AndreiCocan/golang-aip/fields"
)

func fetchBook(ctx context.Context, client *connect.Client, name string) (string, error) {
	callCtx, info := connect.NewClientContext(ctx)
	if err := aipconnect.SetFieldMask(info.RequestHeader(), fields.MustParse("name,title")); err != nil {
		return "", err
	}
	if err := aipconnect.SetAcceptLanguage(
		info.RequestHeader(),
		codes.MustParseLanguage("fr-FR"),
		codes.MustParseLanguage("en-US"),
	); err != nil {
		return "", err
	}

	spec := connect.Spec{
		Procedure:  "/library.v1.LibraryService/GetBook",
		StreamType: connect.StreamTypeUnary,
	}
	var res wrapperspb.StringValue
	if err := client.CallUnary(callCtx, spec, wrapperspb.String(name), &res); err != nil {
		if statusErr, decErr := aipconnect.FromError(err); decErr == nil {
			if retry, ok := aipstatus.DetailAs[aipstatus.RetryInfo](statusErr); ok {
				fmt.Println("retry after:", retry.RetryDelay)
			}
			return "", statusErr
		}
		return "", err
	}
	return res.GetValue(), nil
}
```

To convert an error directly into a `*connect.Error` outside the interceptor:

```go
cerr, err := aipconnect.ToError(statusErr, aipconnect.ErrorOptions{
	DefaultErrorDomain: "library.example.com",
	StripDebugInfo:     true,
})
```

### Connect + Vanguard HTTP/JSON Transcoding Server

Mount your Connect v2 server with `connecthttp.Mount` and wrap it in a `connectrpc.com/vanguard` transcoder so REST/JSON (`google.api.http`), Connect, gRPC, and gRPC-Web clients all share the exact same `InterceptorConfig`, context keys (`fields.MaskFromContext`, `codes.LanguageFromContext`), and `aipstatus.Domain` errors:

```go
package main

import (
	"net/http"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	"connectrpc.com/vanguard"

	"github.com/AndreiCocan/golang-aip/aipstatus"
	"github.com/AndreiCocan/golang-aip/codes"
	aipconnect "github.com/AndreiCocan/golang-aip/connect"
)

func newTranscodedHandler(register func(srv *connect.Server)) (http.Handler, error) {
	domain := aipstatus.MustNewDomain("library.example.com")
	enUS := codes.MustParseLanguage("en-US")
	frFR := codes.MustParseLanguage("fr-FR")

	interceptor := aipconnect.MustNewServerInterceptor(aipconnect.InterceptorConfig{
		SupportedLanguages: []codes.Language{enUS, frFR},
		DefaultLocale:      enUS,
		Errors: aipconnect.ErrorOptions{
			DefaultErrorDomain: domain.String(),
			StripDebugInfo:     true,
		},
	})

	srv := connect.NewServer(interceptor)
	register(srv)

	rpcMux := http.NewServeMux()
	connecthttp.Mount(rpcMux, srv)

	// Vanguard transcodes google.api.http annotations (such as
	// GET /v1/publishers/{publisher}/books/{book}) onto the Connect service.
	// Standard google.rpc error details packed by aipconnect.NewServerInterceptor
	// are automatically serialized as HTTP/1.1+JSON error bodies for REST clients
	// and binary status details for gRPC and Connect clients.
	svc := vanguard.NewService("library.v1.LibraryService", rpcMux)
	return vanguard.NewTranscoder([]*vanguard.Service{svc})
}
```
