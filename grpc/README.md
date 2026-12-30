# github.com/AndreiCocan/golang-aip/grpc

`package aipgrpc` adapts `google.golang.org/grpc` servers and clients to the transport-agnostic core packages in `golang-aip`.

## Installation

Requires Go 1.26.0 or later.

```bash
go get github.com/AndreiCocan/golang-aip/grpc
```

## Overview

`aipgrpc` connects gRPC servers and clients to `aipstatus`, `fields`, and `codes`:

- **Unary and streaming server interceptors**: `NewUnaryServerInterceptor`, `MustNewUnaryServerInterceptor`, `NewStreamServerInterceptor`, and `MustNewStreamServerInterceptor` extract side-channel field masks (`x-goog-fieldmask`) into `fields.WithMask`, negotiate `accept-language` into `codes.WithLanguage`, and convert handler errors into gRPC status errors with standard `google.rpc` error details.
- **Bidirectional status conversion**: Convert between `*aipstatus.Error` and `*status.Status` / gRPC errors (`ToStatus`, `ToError`, `FromStatus`, `FromError`, `ToCode`, `FromCode`).
- **Incoming and outgoing metadata helpers**: Extract incoming field masks and locales (`ExtractFieldMask`, `AcceptLanguages`, `RequestLocale`) and write outgoing client metadata without mutating existing context metadata (`SetFieldMask`, `SetAcceptLanguage`).

All configured interceptors are immutable and safe for concurrent use.

## Recipes

### Server Interceptors (`InterceptorConfig`, Unary and Stream)

Configure `InterceptorConfig` once at startup and attach both unary and streaming interceptors to your `grpc.Server`:

```go
package librarygrpc

import (
	"google.golang.org/grpc"

	"github.com/AndreiCocan/golang-aip/codes"
	aipgrpc "github.com/AndreiCocan/golang-aip/grpc"
)

func NewGRPCServer() (*grpc.Server, error) {
	enUS := codes.MustParseLanguage("en-US")
	frFR := codes.MustParseLanguage("fr-FR")

	cfg := aipgrpc.InterceptorConfig{
		SupportedLanguages: []codes.Language{enUS, frFR},
		DefaultLocale:      enUS,
		Errors: aipgrpc.ErrorOptions{
			DefaultErrorDomain: "library.example.com",
			StripDebugInfo:     true,
		},
	}

	unary, err := aipgrpc.NewUnaryServerInterceptor(cfg)
	if err != nil {
		return nil, err
	}
	stream, err := aipgrpc.NewStreamServerInterceptor(cfg)
	if err != nil {
		return nil, err
	}

	return grpc.NewServer(
		grpc.ChainUnaryInterceptor(unary),
		grpc.ChainStreamInterceptor(stream),
	), nil
}
```

### Reading Context State Inside gRPC Handlers

Inside unary and streaming handlers, read the extracted field mask and negotiated locale from the shared core context helpers (`fields.MaskFromContext` and `codes.LanguageFromContext`), and return `*aipstatus.Error` values directly so the interceptor encodes them via `ToError`:

```go
package librarygrpc

import (
	"context"

	"github.com/AndreiCocan/golang-aip/aipstatus"
	"github.com/AndreiCocan/golang-aip/codes"
	"github.com/AndreiCocan/golang-aip/fields"
)

var errDomain = aipstatus.MustNewDomain("library.example.com")

type Book struct {
	Name   string
	Title  string
	Author string
}

func GetBook(ctx context.Context, name string) (*Book, error) {
	mask, hasMask := fields.MaskFromContext(ctx)
	locale, _ := codes.LanguageFromContext(ctx)

	if name != "publishers/acme/books/les-miserables" {
		return nil, errDomain.NotFound(
			"BOOK_NOT_FOUND",
			"Book was not found.",
			aipstatus.Options{
				Metadata: map[string]string{"resource": name},
			},
		)
	}

	book := &Book{
		Name:   name,
		Title:  "Les Miserables",
		Author: "authors/victor-hugo",
	}
	if locale.String() == "fr-FR" {
		book.Title = "Les Misérables"
	}
	if hasMask && !mask.Covers("author") {
		book.Author = ""
	}
	return book, nil
}
```

### Direct Status Conversion (`ToStatus` / `ToError` / `FromStatus` / `FromError`)

Use `ToStatus` and `ToError` when converting errors outside the server interceptor, and `FromStatus` / `FromError` on gRPC clients to recover typed `aipstatus` details:

```go
package librarygrpc

import (
	"fmt"
	"time"

	"google.golang.org/grpc/status"

	"github.com/AndreiCocan/golang-aip/aipstatus"
	aipgrpc "github.com/AndreiCocan/golang-aip/grpc"
)

func statusRoundTrip() error {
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

	// Convert to a *status.Status directly.
	st, err := aipgrpc.ToStatus(statusErr, aipgrpc.ToStatusOptions{
		StripDebugInfo: true,
	})
	if err != nil {
		return err
	}
	decodedFromStatus, err := aipgrpc.FromStatus(st)
	if err != nil {
		return err
	}

	// Or convert any Go error into a gRPC status error and decode on the client.
	wireErr := aipgrpc.ToError(statusErr, aipgrpc.ErrorOptions{
		DefaultErrorDomain: domain.String(),
		StripDebugInfo:     true,
	})
	decoded, err := aipgrpc.FromError(wireErr)
	if err != nil {
		return err
	}

	retry, _ := aipstatus.DetailAs[aipstatus.RetryInfo](decoded)
	fmt.Println(status.Code(wireErr), decodedFromStatus.ErrorInfo().Reason, retry.RetryDelay)
	return nil
}
```

### Outgoing Client Metadata (`SetFieldMask` / `SetAcceptLanguage`)

Attach partial-response field masks and `Accept-Language` preferences to outgoing gRPC call contexts without mutating existing metadata maps:

```go
package librarygrpc

import (
	"context"

	"github.com/AndreiCocan/golang-aip/codes"
	"github.com/AndreiCocan/golang-aip/fields"
	aipgrpc "github.com/AndreiCocan/golang-aip/grpc"
)

func prepareCallContext(ctx context.Context) (context.Context, error) {
	ctx, err := aipgrpc.SetFieldMask(ctx, fields.MustParse("name,title"))
	if err != nil {
		return nil, err
	}
	ctx, err = aipgrpc.SetAcceptLanguage(
		ctx,
		codes.MustParseLanguage("fr-FR"),
		codes.MustParseLanguage("en-US"),
	)
	if err != nil {
		return nil, err
	}
	return ctx, nil
}
```
