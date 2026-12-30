package aiphttp_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"time"

	"github.com/AndreiCocan/golang-aip/aipstatus"
	"github.com/AndreiCocan/golang-aip/codes"
	"github.com/AndreiCocan/golang-aip/etag"
	"github.com/AndreiCocan/golang-aip/fields"
	aiphttp "github.com/AndreiCocan/golang-aip/http"
)

func Example() {
	// Write a structured AIP-193 JSON error response and decode it back on the client.
	domain := aipstatus.MustNewDomain("library.example.com")
	statusErr := domain.NotFound(
		"BOOK_NOT_FOUND",
		"Book was not found.",
		aipstatus.Options{Metadata: map[string]string{"resource": "publishers/acme/books/les-miserables"}},
	)

	rec := httptest.NewRecorder()
	if err := aiphttp.WriteError(rec, statusErr); err != nil {
		panic(err)
	}
	decoded, err := aiphttp.ReadError(rec.Body)
	if err != nil {
		panic(err)
	}
	fmt.Println(rec.Code, decoded.Code(), decoded.ErrorInfo().Reason)
	// Output:
	// 404 NOT_FOUND BOOK_NOT_FOUND
}

func ExampleWriteError_retryAfter() {
	// Emit an HTTP Retry-After header derived from RetryInfo details when opted in.
	domain := aipstatus.MustNewDomain("library.example.com")
	statusErr := domain.ResourceExhausted(
		"RATE_LIMIT_EXCEEDED",
		"Rate limit exceeded.",
		aipstatus.Options{Details: []aipstatus.Detail{aipstatus.RetryInfo{RetryDelay: 1500 * time.Millisecond}}},
	)

	rec := httptest.NewRecorder()
	if err := aiphttp.WriteError(rec, statusErr, aiphttp.ErrorOptions{RetryAfterHeader: true}); err != nil {
		panic(err)
	}
	fmt.Println(rec.Code, rec.Header().Get(aiphttp.HeaderRetryAfter))
	// Output:
	// 429 2
}

func ExampleCheckIfMatch() {
	// Reject stale conditional mutations with ABORTED when If-Match does not match the current ETag.
	current := etag.MustNewStrong("v2")
	req := httptest.NewRequestWithContext(context.Background(), http.MethodPatch, "/v1/publishers/acme/books/les-miserables", nil)
	req.Header.Set(aiphttp.HeaderIfMatch, `"v1"`)

	err := aiphttp.CheckIfMatch(req, current)
	fmt.Println(aipstatus.CodeOf(err))
	// Output:
	// ABORTED
}

func ExampleCheckIfNoneMatch() {
	// Return HTTP 304 Not Modified with the current ETag when If-None-Match matches on GET.
	current := etag.MustNewStrong("v2")
	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/v1/publishers/acme/books/les-miserables", nil)
	req.Header.Set(aiphttp.HeaderIfNoneMatch, `W/"v2"`)

	matched, err := aiphttp.CheckIfNoneMatch(req, current)
	if err != nil {
		panic(err)
	}
	rec := httptest.NewRecorder()
	if matched {
		aiphttp.WriteNotModified(rec, current)
	}
	fmt.Println(matched, rec.Code, rec.Header().Get(aiphttp.HeaderETag))
	// Output:
	// true 304 "v2"
}

func ExampleExtractFieldMask() {
	// Extract a side-channel partial-response field mask from the $fields query parameter (AIP-157).
	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/v1/publishers/acme/books/les-miserables?$fields=title,author.name", nil)
	mask, err := aiphttp.ExtractFieldMask(req)
	if err != nil {
		panic(err)
	}
	fmt.Println(mask.String())
	// Output:
	// title,author.name
}

func ExampleRequestLocale() {
	// Negotiate the best supported response locale from Accept-Language.
	enUS := codes.MustParseLanguage("en-US")
	frFR := codes.MustParseLanguage("fr-FR")

	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/v1/publishers/acme/books/les-miserables", nil)
	req.Header.Set(aiphttp.HeaderAcceptLanguage, "fr;q=0.9, en;q=0.5")
	locale, matched, err := aiphttp.RequestLocale(req, []codes.Language{enUS, frFR}, enUS)
	if err != nil {
		panic(err)
	}
	fmt.Println(locale.String(), matched)
	// Output:
	// fr-FR true
}

func ExampleParseListQuery() {
	// Parse standard List query parameters accepting either camelCase or snake_case names.
	req := httptest.NewRequestWithContext(
		context.Background(),
		http.MethodGet,
		"/v1/publishers/acme/books?pageSize=25&orderBy=title+desc&showDeleted=true",
		nil,
	)
	q, err := aiphttp.ParseListQuery(req, aiphttp.QueryOptions{RejectUnknownParams: true})
	if err != nil {
		panic(err)
	}
	fmt.Println(q.PaginationRequest().PageSize, q.OrderBy, q.ShowDeleted)
	// Output:
	// 25 title desc true
}

func ExampleParseCreateQuery() {
	// Parse Create, Update, and Delete query parameters with opt-in validateOnly support.
	opts := aiphttp.QueryOptions{AllowValidateOnly: true}

	createReq := httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/v1/publishers/acme/books?bookId=les-miserables&validateOnly=true", nil)
	cq, err := aiphttp.ParseCreateQuery(createReq, "book_id", opts)
	if err != nil {
		panic(err)
	}

	updateReq := httptest.NewRequestWithContext(context.Background(), http.MethodPatch, "/v1/publishers/acme/books/les-miserables?updateMask=title,rating&allowMissing=true", nil)
	uq, err := aiphttp.ParseUpdateQuery(updateReq, opts)
	if err != nil {
		panic(err)
	}

	deleteReq := httptest.NewRequestWithContext(context.Background(), http.MethodDelete, "/v1/publishers/acme/books/les-miserables?force=true&allowMissing=true", nil)
	dq, err := aiphttp.ParseDeleteQuery(deleteReq, opts)
	if err != nil {
		panic(err)
	}

	fmt.Println("create:", cq.ResourceID, cq.ValidateOnly)
	fmt.Println("update:", uq.UpdateMask.String(), uq.AllowMissing)
	fmt.Println("delete:", dq.Force, dq.AllowMissing)
	// Output:
	// create: les-miserables true
	// update: title,rating true
	// delete: true true
}

func ExampleNewMiddleware_workflow() {
	// Wire a standard net/http ServeMux with Middleware for List and conditional Update handlers.
	enUS := codes.MustParseLanguage("en-US")
	frFR := codes.MustParseLanguage("fr-FR")
	currentTag := etag.MustNewStrong("v2")

	mw := aiphttp.MustNewMiddleware(aiphttp.MiddlewareConfig{
		SupportedLanguages: []codes.Language{enUS, frFR},
		DefaultLocale:      enUS,
		Errors: aiphttp.ErrorOptions{
			ErrorDomain:    "library.example.com",
			StripDebugInfo: true,
		},
	})

	mux := http.NewServeMux()
	mux.Handle("GET /v1/publishers/{publisher}/books", aiphttp.MustNewHandler(func(w http.ResponseWriter, r *http.Request) error {
		q, err := aiphttp.ParseListQuery(r)
		if err != nil {
			return err
		}
		mask, _ := fields.MaskFromContext(r.Context())
		locale, _ := codes.LanguageFromContext(r.Context())
		fmt.Println("list:", r.PathValue("publisher"), q.PaginationRequest().PageSize, mask.String(), locale.String())
		w.WriteHeader(http.StatusOK)
		return nil
	}))
	mux.Handle("PATCH /v1/publishers/{publisher}/books/{book}", aiphttp.MustNewHandler(func(w http.ResponseWriter, r *http.Request) error {
		if err := aiphttp.CheckIfMatch(r, currentTag); err != nil {
			return err
		}
		uq, err := aiphttp.ParseUpdateQuery(r)
		if err != nil {
			return err
		}
		fmt.Println("update:", r.PathValue("book"), uq.UpdateMask.String())
		aiphttp.WriteETag(w, etag.MustNewStrong("v3"))
		w.WriteHeader(http.StatusOK)
		return nil
	}))

	handler := mw(mux)

	listReq := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/v1/publishers/acme/books?pageSize=10&$fields=title,author", nil)
	listReq.Header.Set(aiphttp.HeaderAcceptLanguage, "fr;q=0.9, en;q=0.5")
	listRec := httptest.NewRecorder()
	handler.ServeHTTP(listRec, listReq)

	updateReq := httptest.NewRequestWithContext(context.Background(), http.MethodPatch, "/v1/publishers/acme/books/les-miserables?updateMask=title", nil)
	updateReq.Header.Set(aiphttp.HeaderIfMatch, `"v2"`)
	updateRec := httptest.NewRecorder()
	handler.ServeHTTP(updateRec, updateReq)

	fmt.Println("statuses:", listRec.Code, updateRec.Code, updateRec.Header().Get(aiphttp.HeaderETag))
	// Output:
	// list: acme 10 title,author fr-FR
	// update: les-miserables title
	// statuses: 200 200 "v3"
}
