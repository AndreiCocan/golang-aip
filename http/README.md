# github.com/AndreiCocan/golang-aip/http

`package aiphttp` adapts Go standard library `net/http` servers, clients, and popular HTTP routers to the core packages in `golang-aip`. It depends only on the Go standard library and core `golang-aip`, with zero external runtime dependencies.

## Installation

Requires Go 1.26.0 or later.

```bash
go get github.com/AndreiCocan/golang-aip/http
```

## Overview

`aiphttp` provides composable HTTP/1.1+JSON building blocks:

- **Error encoding and decoding**: Write structured `*aipstatus.Error` envelopes (`WriteError`, `MarshalError`) with optional `Retry-After` headers and debug stripping, and decode them on clients (`ReadError`, `UnmarshalError`).
- **Conditional ETag handling**: Parse and evaluate RFC 7232/9110 `If-Match`, `If-None-Match`, and `ETag` headers (`CheckIfMatch`, `CheckIfNoneMatch`, `WriteETag`, `WriteNotModified`).
- **Side-channel field masks and locale negotiation**: Extract `$fields` / `X-Goog-FieldMask` (`ExtractFieldMask`) and negotiate `Accept-Language` (`RequestLocale`, `AcceptLanguages`).
- **Standard method query parsing**: Parse `List`, `Get`, `Create`, `Update`, and `Delete` query parameters accepting both camelCase and snake_case (`ParseListQuery`, `ParseGetQuery`, `ParseCreateQuery`, `ParseUpdateQuery`, `ParseDeleteQuery`).
- **Composable middleware and handlers**: `NewMiddleware` / `MustNewMiddleware` attaches extracted masks (`fields.WithMask`) and negotiated locales (`codes.WithLanguage`) onto `r.Context()`; `NewHandler` / `MustNewHandler` turns error-returning handlers into `http.Handler` values that write structured error responses automatically.

All constructed middleware and handlers are immutable and safe for concurrent use.

## Recipes

### `net/http` (`http.ServeMux`)

Use Go 1.22+ method and path patterns on `http.ServeMux` with `MustNewMiddleware` and `MustNewHandler`:

```go
package main

import (
	"encoding/json"
	"net/http"

	"github.com/AndreiCocan/golang-aip/aipstatus"
	"github.com/AndreiCocan/golang-aip/codes"
	"github.com/AndreiCocan/golang-aip/etag"
	"github.com/AndreiCocan/golang-aip/fields"
	aiphttp "github.com/AndreiCocan/golang-aip/http"
)

func newLibraryHandler(currentTag etag.ETag) http.Handler {
	domain := aipstatus.MustNewDomain("library.example.com")
	enUS := codes.MustParseLanguage("en-US")
	frFR := codes.MustParseLanguage("fr-FR")

	errOpts := aiphttp.ErrorOptions{
		DefaultErrorDomain: domain.String(),
		StripDebugInfo:     true,
		RetryAfterHeader:   true,
	}

	mw := aiphttp.MustNewMiddleware(aiphttp.MiddlewareConfig{
		SupportedLanguages: []codes.Language{enUS, frFR},
		DefaultLocale:      enUS,
		Errors:             errOpts,
	})

	mux := http.NewServeMux()

	mux.Handle("GET /v1/publishers/{publisher}/books", aiphttp.MustNewHandler(func(w http.ResponseWriter, r *http.Request) error {
		q, err := aiphttp.ParseListQuery(r, aiphttp.QueryOptions{
			ErrorDomain:         domain.String(),
			RejectUnknownParams: true,
			AllowedParams:       []string{aiphttp.QueryParamFieldMask},
		})
		if err != nil {
			return err
		}
		mask, _ := fields.MaskFromContext(r.Context())
		locale, _ := codes.LanguageFromContext(r.Context())

		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		return json.NewEncoder(w).Encode(map[string]any{
			"publisher": r.PathValue("publisher"),
			"pageSize":  q.PaginationRequest().PageSize,
			"filter":    q.Filter,
			"orderBy":   q.OrderBy,
			"mask":      mask.String(),
			"locale":    locale.String(),
		})
	}, errOpts))

	mux.Handle("GET /v1/publishers/{publisher}/books/{book}", aiphttp.MustNewHandler(func(w http.ResponseWriter, r *http.Request) error {
		matched, err := aiphttp.CheckIfNoneMatch(r, currentTag)
		if err != nil {
			return err
		}
		if matched {
			aiphttp.WriteNotModified(w, currentTag)
			return nil
		}
		aiphttp.WriteETag(w, currentTag)
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		return json.NewEncoder(w).Encode(map[string]string{
			"name": "publishers/" + r.PathValue("publisher") + "/books/" + r.PathValue("book"),
		})
	}, errOpts))

	mux.Handle("PATCH /v1/publishers/{publisher}/books/{book}", aiphttp.MustNewHandler(func(w http.ResponseWriter, r *http.Request) error {
		if err := aiphttp.CheckIfMatch(r, currentTag, aiphttp.IfMatchOptions{
			ErrorDomain: domain.String(),
			Required:    true,
		}); err != nil {
			return err
		}
		uq, err := aiphttp.ParseUpdateQuery(r, aiphttp.QueryOptions{
			ErrorDomain:       domain.String(),
			AllowValidateOnly: true,
		})
		if err != nil {
			return err
		}
		_ = uq
		aiphttp.WriteETag(w, etag.MustNewStrong("v3"))
		w.WriteHeader(http.StatusOK)
		return nil
	}, errOpts))

	return mw(mux)
}
```

### `chi`

`aiphttp.NewMiddleware` and `aiphttp.MustNewMiddleware` match `chi`'s native `func(http.Handler) http.Handler` middleware signature directly:

```go
package libraryhttp

import (
	"encoding/json"
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/AndreiCocan/golang-aip/codes"
	"github.com/AndreiCocan/golang-aip/fields"
	aiphttp "github.com/AndreiCocan/golang-aip/http"
)

func NewChiRouter() http.Handler {
	enUS := codes.MustParseLanguage("en-US")
	frFR := codes.MustParseLanguage("fr-FR")

	errOpts := aiphttp.ErrorOptions{
		DefaultErrorDomain: "library.example.com",
		StripDebugInfo:     true,
		RetryAfterHeader:   true,
	}

	r := chi.NewRouter()
	r.Use(aiphttp.MustNewMiddleware(aiphttp.MiddlewareConfig{
		SupportedLanguages: []codes.Language{enUS, frFR},
		DefaultLocale:      enUS,
		Errors:             errOpts,
	}))

	r.Method(http.MethodGet, "/v1/publishers/{publisher}/books", aiphttp.MustNewHandler(func(w http.ResponseWriter, r *http.Request) error {
		q, err := aiphttp.ParseListQuery(r)
		if err != nil {
			return err
		}
		mask, _ := fields.MaskFromContext(r.Context())
		locale, _ := codes.LanguageFromContext(r.Context())

		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		return json.NewEncoder(w).Encode(map[string]any{
			"publisher": chi.URLParam(r, "publisher"),
			"pageSize":  q.PaginationRequest().PageSize,
			"mask":      mask.String(),
			"locale":    locale.String(),
		})
	}, errOpts))

	return r
}
```

### `gin`

Wrap `ExtractFieldMask`, `RequestLocale`, `ParseListQuery`, and `WriteError` in a thin Gin middleware so handlers can read the same `fields.MaskFromContext` and `codes.LanguageFromContext` context values:

```go
package libraryhttp

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/AndreiCocan/golang-aip/codes"
	"github.com/AndreiCocan/golang-aip/fields"
	aiphttp "github.com/AndreiCocan/golang-aip/http"
)

func NewGinEngine() *gin.Engine {
	enUS := codes.MustParseLanguage("en-US")
	frFR := codes.MustParseLanguage("fr-FR")
	supported := []codes.Language{enUS, frFR}
	errOpts := aiphttp.ErrorOptions{
		DefaultErrorDomain: "library.example.com",
		StripDebugInfo:     true,
		RetryAfterHeader:   true,
	}

	r := gin.New()
	r.Use(func(c *gin.Context) {
		ctx := c.Request.Context()

		mask, err := aiphttp.ExtractFieldMask(c.Request, aiphttp.FieldMaskOptions{
			ErrorDomain: "library.example.com",
		})
		if err != nil {
			_ = aiphttp.WriteError(c.Writer, err, errOpts)
			c.Abort()
			return
		}
		if !mask.IsOmitted() {
			ctx = fields.WithMask(ctx, mask)
		}

		locale, _, err := aiphttp.RequestLocale(c.Request, supported, enUS, aiphttp.LocaleOptions{
			ErrorDomain: "library.example.com",
		})
		if err != nil {
			_ = aiphttp.WriteError(c.Writer, err, errOpts)
			c.Abort()
			return
		}
		ctx = codes.WithLanguage(ctx, locale)
		c.Request = c.Request.WithContext(ctx)
		c.Next()
	})

	r.GET("/v1/publishers/:publisher/books", func(c *gin.Context) {
		q, err := aiphttp.ParseListQuery(c.Request)
		if err != nil {
			_ = aiphttp.WriteError(c.Writer, err, errOpts)
			return
		}
		mask, _ := fields.MaskFromContext(c.Request.Context())
		locale, _ := codes.LanguageFromContext(c.Request.Context())

		c.JSON(http.StatusOK, gin.H{
			"publisher": c.Param("publisher"),
			"pageSize":  q.PaginationRequest().PageSize,
			"mask":      mask.String(),
			"locale":    locale.String(),
		})
	})

	return r
}
```

### `echo`

Attach an Echo middleware for field masks and locales and delegate `e.HTTPErrorHandler` to `aiphttp.WriteError`:

```go
package libraryhttp

import (
	"net/http"

	"github.com/labstack/echo/v4"

	"github.com/AndreiCocan/golang-aip/codes"
	"github.com/AndreiCocan/golang-aip/fields"
	aiphttp "github.com/AndreiCocan/golang-aip/http"
)

func NewEchoServer() *echo.Echo {
	enUS := codes.MustParseLanguage("en-US")
	frFR := codes.MustParseLanguage("fr-FR")
	supported := []codes.Language{enUS, frFR}
	errOpts := aiphttp.ErrorOptions{
		DefaultErrorDomain: "library.example.com",
		StripDebugInfo:     true,
		RetryAfterHeader:   true,
	}

	e := echo.New()
	e.HTTPErrorHandler = func(err error, c echo.Context) {
		if c.Response().Committed {
			return
		}
		_ = aiphttp.WriteError(c.Response().Writer, err, errOpts)
	}

	e.Use(func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c echo.Context) error {
			req := c.Request()
			ctx := req.Context()

			mask, err := aiphttp.ExtractFieldMask(req, aiphttp.FieldMaskOptions{
				ErrorDomain: "library.example.com",
			})
			if err != nil {
				return err
			}
			if !mask.IsOmitted() {
				ctx = fields.WithMask(ctx, mask)
			}

			locale, _, err := aiphttp.RequestLocale(req, supported, enUS, aiphttp.LocaleOptions{
				ErrorDomain: "library.example.com",
			})
			if err != nil {
				return err
			}
			ctx = codes.WithLanguage(ctx, locale)
			c.SetRequest(req.WithContext(ctx))
			return next(c)
		}
	})

	e.GET("/v1/publishers/:publisher/books", func(c echo.Context) error {
		q, err := aiphttp.ParseListQuery(c.Request())
		if err != nil {
			return err
		}
		mask, _ := fields.MaskFromContext(c.Request().Context())
		locale, _ := codes.LanguageFromContext(c.Request().Context())

		return c.JSON(http.StatusOK, map[string]any{
			"publisher": c.Param("publisher"),
			"pageSize":  q.PaginationRequest().PageSize,
			"mask":      mask.String(),
			"locale":    locale.String(),
		})
	})

	return e
}
```

### Client Error Decoding (`ReadError`)

Decode non-2xx HTTP/1.1+JSON error responses back into `*aipstatus.Error` on HTTP clients:

```go
package libraryhttp

import (
	"fmt"
	"net/http"

	"github.com/AndreiCocan/golang-aip/aipstatus"
	aiphttp "github.com/AndreiCocan/golang-aip/http"
)

func checkResponse(resp *http.Response) error {
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return nil
	}
	statusErr, err := aiphttp.ReadError(resp.Body)
	if err != nil {
		return fmt.Errorf("decode error response (HTTP %d): %w", resp.StatusCode, err)
	}
	if retry, ok := aipstatus.DetailAs[aipstatus.RetryInfo](statusErr); ok {
		fmt.Println("retry after:", retry.RetryDelay)
	}
	return statusErr
}
```
