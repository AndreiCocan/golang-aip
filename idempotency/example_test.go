package idempotency_test

import (
	"context"
	"errors"
	"fmt"

	"github.com/AndreiCocan/golang-aip/aipstatus"
	"github.com/AndreiCocan/golang-aip/idempotency"
)

func Example() {
	// Run caches the first CreateBook response by request ID and replays it on retries (AIP-155).
	type book struct {
		Name string `json:"name"`
	}

	runner := idempotency.MustNewRunner(idempotency.NewMemoryStore())
	key := idempotency.Key{
		ID:    "550E8400-E29B-41D4-A716-446655440000",
		Scope: "library.books.create",
	}

	calls := 0
	create := func(context.Context) (book, error) {
		calls++
		return book{Name: "publishers/acme/books/les-miserables"}, nil
	}

	first, replayed1, err := idempotency.Run(context.Background(), runner, key, create)
	if err != nil {
		panic(err)
	}
	second, replayed2, err := idempotency.Run(context.Background(), runner, key, create)
	if err != nil {
		panic(err)
	}

	fmt.Println(first.Name, replayed1)
	fmt.Println(second.Name, replayed2, calls)
	// Output:
	// publishers/acme/books/les-miserables false
	// publishers/acme/books/les-miserables true 1
}

func ExampleParseRequestID() {
	// Validate and lowercase UUIDv4 request_id values.
	id, err := idempotency.ParseRequestID("550E8400-E29B-41D4-A716-446655440000")
	if err != nil {
		panic(err)
	}
	fmt.Println(id.String())
	// Output:
	// 550e8400-e29b-41d4-a716-446655440000
}

func ExampleRun_emptyAndRequired() {
	// An empty Key.ID passes through directly by default; set Required to reject missing IDs.
	runner := idempotency.MustNewRunner(idempotency.NewMemoryStore())
	ctx := context.Background()

	got, replayed, err := idempotency.Run(ctx, runner, idempotency.Key{Scope: "library.books.create"}, func(context.Context) (string, error) {
		return "publishers/acme/books/les-miserables", nil
	})
	if err != nil {
		panic(err)
	}
	fmt.Println("passthrough:", got, replayed)

	_, _, err = idempotency.Run(
		ctx,
		runner,
		idempotency.Key{Scope: "library.books.create"},
		func(context.Context) (string, error) { return "", nil },
		idempotency.RunOptions{Required: true},
	)
	fmt.Println("missing rejected:", errors.Is(err, idempotency.ErrMissingRequestID), aipstatus.CodeOf(err))
	// Output:
	// passthrough: publishers/acme/books/les-miserables false
	// missing rejected: true INVALID_ARGUMENT
}

func ExampleRun_fingerprintMismatch() {
	// Reusing a request_id with a different payload fingerprint fails with INVALID_ARGUMENT.
	runner := idempotency.MustNewRunner(idempotency.NewMemoryStore())
	ctx := context.Background()
	reqID := "550e8400-e29b-41d4-a716-446655440000"

	firstKey := idempotency.Key{
		ID:          reqID,
		Scope:       "library.books.create",
		Fingerprint: idempotency.HashFingerprint([]byte("publishers/acme"), []byte("les-miserables")),
	}
	if _, _, err := idempotency.Run(ctx, runner, firstKey, func(context.Context) (string, error) {
		return "publishers/acme/books/les-miserables", nil
	}); err != nil {
		panic(err)
	}

	differentPayload := idempotency.Key{
		ID:          reqID,
		Scope:       "library.books.create",
		Fingerprint: idempotency.HashFingerprint([]byte("publishers/acme"), []byte("candide")),
	}
	_, _, err := idempotency.Run(ctx, runner, differentPayload, func(context.Context) (string, error) {
		return "publishers/acme/books/candide", nil
	})
	fmt.Println("mismatch:", errors.Is(err, idempotency.ErrFingerprintMismatch), aipstatus.CodeOf(err))
	// Output:
	// mismatch: true INVALID_ARGUMENT
}

func ExampleDryRun() {
	// Route validate_only requests to a preview path without persisting side effects (AIP-163).
	ctx := idempotency.WithValidateOnly(context.Background(), true)
	out, err := idempotency.DryRun(
		ctx,
		func(context.Context) (string, error) {
			return "publishers/acme/books/les-miserables (preview)", nil
		},
		func(context.Context) (string, error) {
			return "publishers/acme/books/les-miserables", nil
		},
	)
	if err != nil {
		panic(err)
	}
	fmt.Println(out)
	// Output:
	// publishers/acme/books/les-miserables (preview)
}

func ExampleRunner_Execute() {
	// Use Runner.Execute directly when caching raw serialized response bytes (such as protobuf).
	runner := idempotency.MustNewRunner(idempotency.NewMemoryStore())
	reqID := idempotency.MustParseRequestID("550E8400-E29B-41D4-A716-446655440000")
	fp := idempotency.HashFingerprint([]byte("publishers/acme"), []byte("les-miserables"))

	calls := 0
	create := func(context.Context) ([]byte, error) {
		calls++
		return []byte(`{"name":"publishers/acme/books/les-miserables"}`), nil
	}

	opts := idempotency.RunOptions{Scope: "library.books.create", Fingerprint: fp}
	first, replayed1, err := runner.Execute(context.Background(), reqID, create, opts)
	if err != nil {
		panic(err)
	}
	second, replayed2, err := runner.Execute(context.Background(), reqID, create, opts)
	if err != nil {
		panic(err)
	}

	fmt.Println("first:", string(first), "replayed:", replayed1)
	fmt.Println("second:", string(second), "replayed:", replayed2, "calls:", calls)
	// Output:
	// first: {"name":"publishers/acme/books/les-miserables"} replayed: false
	// second: {"name":"publishers/acme/books/les-miserables"} replayed: true calls: 1
}
