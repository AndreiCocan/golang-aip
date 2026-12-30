package aipstatus_test

import (
	"errors"
	"fmt"
	"time"

	"github.com/AndreiCocan/golang-aip/aipstatus"
)

func Example() {
	// Bind a domain once and use its single-return error builders across handlers.
	domain := aipstatus.MustNewDomain("library.example.com")
	err := domain.NotFound("BOOK_NOT_FOUND", "Book 'publishers/acme/books/les-miserables' was not found.")

	fmt.Println(err)
	fmt.Println(err.Code().HTTPStatus())
	// Output:
	// NOT_FOUND [library.example.com/BOOK_NOT_FOUND]: Book 'publishers/acme/books/les-miserables' was not found.
	// 404
}

func ExampleNew() {
	// Build a structured status error directly with ErrorInfo metadata.
	err, buildErr := aipstatus.New(
		aipstatus.CodeNotFound,
		"Book 'publishers/acme/books/les-miserables' was not found.",
		aipstatus.ErrorInfo{
			Reason:   "BOOK_NOT_FOUND",
			Domain:   "library.example.com",
			Metadata: map[string]string{"book": "publishers/acme/books/les-miserables"},
		},
	)
	if buildErr != nil {
		panic(buildErr)
	}

	fmt.Println(err)
	// Output:
	// NOT_FOUND [library.example.com/BOOK_NOT_FOUND]: Book 'publishers/acme/books/les-miserables' was not found.
}

func ExampleDomain_FieldError() {
	// Emit an INVALID_ARGUMENT error with a single BadRequest field violation.
	domain := aipstatus.MustNewDomain("library.example.com")
	err := domain.FieldError("TITLE_REQUIRED", "book.title", "Title must not be empty.")

	br, ok := aipstatus.DetailAs[aipstatus.BadRequest](err)
	fmt.Println(ok, br.FieldViolations[0].Field, br.FieldViolations[0].Reason)
	// Output:
	// true book.title TITLE_REQUIRED
}

func ExampleIsCode() {
	// Match canonical status codes across wrapped error chains.
	domain := aipstatus.MustNewDomain("library.example.com")
	err := fmt.Errorf("loading book: %w", domain.NotFound("BOOK_NOT_FOUND", "Book not found."))

	fmt.Println(aipstatus.IsCode(err, aipstatus.CodeNotFound))
	fmt.Println(aipstatus.IsCode(err, aipstatus.CodePermissionDenied))
	// Output:
	// true
	// false
}

func ExampleIsReason() {
	// Match both domain and machine-readable reason through wrapped errors.
	domain := aipstatus.MustNewDomain("library.example.com")
	err := fmt.Errorf("publishing book: %w", domain.ResourceExhausted(
		"CATALOG_CAPACITY_EXCEEDED",
		"Publisher catalog reached its active book limit.",
	))

	fmt.Println(aipstatus.IsReason(err, "library.example.com", "CATALOG_CAPACITY_EXCEEDED"))
	fmt.Println(aipstatus.IsReason(err, "library.example.com", "QUOTA_EXCEEDED"))
	// Output:
	// true
	// false
}

func ExampleDetailAs() {
	// Extract a typed detail payload from a wrapped status error.
	domain := aipstatus.MustNewDomain("library.example.com")
	err := fmt.Errorf("calling backend: %w", domain.Unavailable(
		"BACKEND_OVERLOADED",
		"Service temporarily unavailable.",
		aipstatus.Options{
			Details: []aipstatus.Detail{aipstatus.RetryInfo{RetryDelay: 5 * time.Second}},
		},
	))

	retry, ok := aipstatus.DetailAs[aipstatus.RetryInfo](err)
	fmt.Println(ok, retry.RetryDelay)
	// Output:
	// true 5s
}

func ExampleDetailAs_standardDetails() {
	// Attach and read standard structured details on a single status error.
	domain := aipstatus.MustNewDomain("library.example.com")
	err := domain.FailedPrecondition(
		"BOOK_LOCKED",
		"Book cannot be published in its current state.",
		aipstatus.Options{
			Details: []aipstatus.Detail{
				aipstatus.PreconditionFailure{
					Violations: []aipstatus.PreconditionViolation{
						{Type: "STATE", Subject: "publishers/acme/books/les-miserables", Description: "Book is archived."},
					},
				},
				aipstatus.QuotaFailure{
					Violations: []aipstatus.QuotaViolation{
						{Subject: "publishers/acme", Description: "Daily publish limit reached."},
					},
				},
				aipstatus.ResourceInfo{
					ResourceType: "library.example.com/Book",
					ResourceName: "publishers/acme/books/les-miserables",
				},
				aipstatus.Help{
					Links: []aipstatus.HelpLink{
						{Description: "Publishing guide", URL: "https://library.example.com/docs/publish"},
					},
				},
				aipstatus.LocalizedMessage{
					Locale:  "fr-FR",
					Message: "Le livre ne peut pas être publié dans son état actuel.",
				},
			},
		},
	)

	pf, _ := aipstatus.DetailAs[aipstatus.PreconditionFailure](err)
	qf, _ := aipstatus.DetailAs[aipstatus.QuotaFailure](err)
	ri, _ := aipstatus.DetailAs[aipstatus.ResourceInfo](err)
	help, _ := aipstatus.DetailAs[aipstatus.Help](err)
	loc, _ := aipstatus.DetailAs[aipstatus.LocalizedMessage](err)

	fmt.Println(pf.Violations[0].Type, qf.Violations[0].Subject)
	fmt.Println(ri.ResourceType, help.Links[0].URL)
	fmt.Println(loc.Locale)
	// Output:
	// STATE publishers/acme
	// library.example.com/Book https://library.example.com/docs/publish
	// fr-FR
}

func ExamplePermissionDenied() {
	// Format a permission error that does not disclose whether the resource exists.
	err, buildErr := aipstatus.PermissionDenied(
		"library.example.com",
		"library.books.get",
		"publishers/acme/books/les-miserables",
	)
	if buildErr != nil {
		panic(buildErr)
	}

	fmt.Println(err.Code())
	fmt.Println(err.Message())
	// Output:
	// PERMISSION_DENIED
	// Permission 'library.books.get' denied on resource 'publishers/acme/books/les-miserables' (or it might not exist).
}

func ExampleOptions_cause() {
	// Keep internal causes inspectable with errors.Is without exposing them in Error().
	dbErr := errors.New("connection reset by peer")
	domain := aipstatus.MustNewDomain("library.example.com")
	err := domain.Unavailable(
		"STORAGE_UNAVAILABLE",
		"Service temporarily unavailable.",
		aipstatus.Options{Cause: dbErr},
	)

	fmt.Println(err)
	fmt.Println(errors.Is(err, dbErr))
	// Output:
	// UNAVAILABLE [library.example.com/STORAGE_UNAVAILABLE]: Service temporarily unavailable.
	// true
}

func ExampleWithDomain() {
	// Replace the ErrorInfo domain unconditionally at a service boundary.
	original := aipstatus.MustNew(
		aipstatus.CodeInvalidArgument,
		"Invalid name.",
		aipstatus.ErrorInfo{Reason: "INVALID_NAME", Domain: "legacy.example.com"},
	)

	rewritten := aipstatus.WithDomain(original, "library.example.com")
	fmt.Println(rewritten)
	// Output:
	// INVALID_ARGUMENT [library.example.com/INVALID_NAME]: Invalid name.
}

func ExampleRewriteDefaultDomain() {
	// Rewrite library default domains to the API domain while keeping explicit domains intact.
	libraryErr := aipstatus.MustNew(
		aipstatus.CodeInvalidArgument,
		"Invalid resource name.",
		aipstatus.ErrorInfo{
			Reason: "INVALID_RESOURCE_NAME",
			Domain: "github.com/AndreiCocan/golang-aip/resourcename",
		},
	)

	rewritten := aipstatus.RewriteDefaultDomain(libraryErr, "library.example.com")
	fmt.Println(rewritten)
	// Output:
	// INVALID_ARGUMENT [library.example.com/INVALID_RESOURCE_NAME]: Invalid resource name.
}

func ExampleDomain_workflow() {
	// Combine domain builders, internal causes, metadata, and user-facing help links.
	domain := aipstatus.MustNewDomain("library.example.com")
	cause := errors.New("missing title")

	err := domain.FieldError(
		"TITLE_REQUIRED",
		"book.title",
		"Title must not be empty.",
		aipstatus.Options{
			Cause:    cause,
			Metadata: map[string]string{"book": "publishers/acme/books/les-miserables"},
			Details: []aipstatus.Detail{
				aipstatus.Help{
					Links: []aipstatus.HelpLink{
						{Description: "Book schema", URL: "https://library.example.com/docs/books"},
					},
				},
			},
		},
	)

	fmt.Println(aipstatus.IsCode(err, aipstatus.CodeInvalidArgument))
	fmt.Println(aipstatus.IsReason(err, "library.example.com", "TITLE_REQUIRED"))
	fmt.Println(errors.Is(err, cause))
	if br, ok := aipstatus.DetailAs[aipstatus.BadRequest](err); ok {
		fmt.Println(br.FieldViolations[0].Field)
	}
	if help, ok := aipstatus.DetailAs[aipstatus.Help](err); ok {
		fmt.Println(help.Links[0].URL)
	}
	// Output:
	// true
	// true
	// true
	// book.title
	// https://library.example.com/docs/books
}
