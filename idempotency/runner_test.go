package idempotency

import (
	"bytes"
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/AndreiCocan/golang-aip/aipstatus"
)

func TestNewRunnerOptionValidation(t *testing.T) {
	store := NewMemoryStore()

	tests := []struct {
		name  string
		store Store
		cfg   []RunnerConfig
	}{
		{name: "nil_store", store: nil},
		{name: "multiple_configs", store: store, cfg: []RunnerConfig{{}, {}}},
		{name: "negative_ttl", store: store, cfg: []RunnerConfig{{TTL: -time.Second}}},
		{name: "negative_lease_ttl", store: store, cfg: []RunnerConfig{{LeaseTTL: -time.Second}}},
		{name: "negative_wait_interval", store: store, cfg: []RunnerConfig{{WaitForInFlight: -time.Millisecond}}},
		{name: "whitespace_field", store: store, cfg: []RunnerConfig{{Field: "  "}}},
		{name: "invalid_domain", store: store, cfg: []RunnerConfig{{ErrorDomain: "bad domain"}}},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := NewRunner(tc.store, tc.cfg...)
			if !errors.Is(err, ErrInvalidOption) {
				t.Errorf("NewRunner err = %v, want ErrInvalidOption", err)
			}
		})
	}

	defer func() {
		if recover() == nil {
			t.Errorf("MustNewRunner(nil) should panic")
		}
	}()
	MustNewRunner(nil)
}

func TestRunnerExecuteValidationAndBasics(t *testing.T) {
	store := NewMemoryStore()
	runner := MustNewRunner(store)
	reqID := NewRequestID()
	ctx := context.Background()

	var nilRunner *Runner
	if _, _, err := nilRunner.Execute(ctx, reqID, func(context.Context) ([]byte, error) { return nil, nil }); !errors.Is(err, ErrInvalidOption) {
		t.Errorf("nil runner err = %v, want ErrInvalidOption", err)
	}
	var nilCtx context.Context
	if _, _, err := runner.Execute(nilCtx, reqID, func(context.Context) ([]byte, error) { return nil, nil }); !errors.Is(err, ErrInvalidOption) {
		t.Errorf("nil ctx err = %v, want ErrInvalidOption", err)
	}
	if _, _, err := runner.Execute(ctx, reqID, nil); !errors.Is(err, ErrInvalidOption) {
		t.Errorf("nil fn err = %v, want ErrInvalidOption", err)
	}
	if _, _, err := runner.Execute(ctx, reqID, func(context.Context) ([]byte, error) { return nil, nil }, RunOptions{}, RunOptions{}); !errors.Is(err, ErrInvalidOption) {
		t.Errorf("multiple opts err = %v, want ErrInvalidOption", err)
	}
	if _, _, err := runner.Execute(ctx, reqID, func(context.Context) ([]byte, error) { return nil, nil }, RunOptions{Scope: "\xff"}); !errors.Is(err, ErrInvalidOption) {
		t.Errorf("invalid utf8 scope err = %v, want ErrInvalidOption", err)
	}
	if _, _, err := runner.Execute(ctx, reqID, func(context.Context) ([]byte, error) { return nil, nil }, RunOptions{Field: "  "}); !errors.Is(err, ErrInvalidOption) {
		t.Errorf("whitespace field err = %v, want ErrInvalidOption", err)
	}
	if _, _, err := runner.Execute(ctx, reqID, func(context.Context) ([]byte, error) { return nil, nil }, RunOptions{ErrorDomain: "bad domain"}); !errors.Is(err, ErrInvalidOption) {
		t.Errorf("invalid domain err = %v, want ErrInvalidOption", err)
	}

	calls := 0
	resp, replayed, err := runner.Execute(ctx, RequestID{}, func(context.Context) ([]byte, error) {
		calls++
		return []byte("no-id"), nil
	})
	if err != nil || replayed || string(resp) != "no-id" || calls != 1 || store.Len() != 0 {
		t.Fatalf("optional zero RequestID execute = (%q, %v, %v, calls=%d, store=%d)", resp, replayed, err, calls, store.Len())
	}

	_, _, err = runner.Execute(ctx, RequestID{}, func(context.Context) ([]byte, error) {
		t.Fatal("fn should not run when request ID is missing and required")
		return nil, nil
	}, RunOptions{Required: true, Field: "request_id", ErrorDomain: "example.com/books"})
	assertStatusError(t, err, aipstatus.CodeInvalidArgument, ReasonMissingRequestID, ErrMissingRequestID, "example.com/books", "request_id")
}

func TestRunnerExecuteValidateOnly(t *testing.T) {
	store := NewMemoryStore()
	reqRunner := MustNewRunner(store, RunnerConfig{Required: true})
	reqID := NewRequestID()
	validateCtx := WithValidateOnly(context.Background(), true)

	_, _, err := reqRunner.Execute(validateCtx, RequestID{}, func(context.Context) ([]byte, error) {
		t.Fatal("fn must not execute when required request ID is missing on validate_only")
		return nil, nil
	})
	assertStatusError(t, err, aipstatus.CodeInvalidArgument, ReasonMissingRequestID, ErrMissingRequestID, "", "")

	resp, replayed, err := reqRunner.Execute(validateCtx, reqID, func(context.Context) ([]byte, error) {
		return []byte("preview"), nil
	})
	if err != nil || replayed || string(resp) != "preview" {
		t.Fatalf("validate_only execute = (%q, %v, %v), want (preview, false, nil)", resp, replayed, err)
	}
	if store.Len() != 0 {
		t.Errorf("validate_only must skip store completely, got store.Len() = %d", store.Len())
	}
}

func TestRunnerExecuteReplayFingerprintFailureAndPanic(t *testing.T) {
	store := NewMemoryStore()
	runner := MustNewRunner(
		store,
		RunnerConfig{
			PersistFailure: func(err error) bool {
				return aipstatus.CodeOf(err) == aipstatus.CodeAlreadyExists
			},
		},
	)
	ctx := context.Background()

	t.Run("replay_and_resolver_and_fingerprint", func(t *testing.T) {
		reqID := NewRequestID()
		fp1 := HashFingerprint([]byte("payload-1"))
		fp2 := HashFingerprint([]byte("payload-2"))
		calls := 0

		resp1, replayed1, err := runner.Execute(ctx, reqID, func(context.Context) ([]byte, error) {
			calls++
			return []byte("v1"), nil
		}, RunOptions{Scope: "books.create", Fingerprint: fp1})
		if err != nil || replayed1 || string(resp1) != "v1" || calls != 1 {
			t.Fatalf("first execute = (%q, %v, %v, calls=%d)", resp1, replayed1, err, calls)
		}

		resp2, replayed2, err := runner.Execute(ctx, reqID, func(context.Context) ([]byte, error) {
			calls++
			return []byte("v2"), nil
		}, RunOptions{Scope: "books.create", Fingerprint: fp1})
		if err != nil || !replayed2 || string(resp2) != "v1" || calls != 1 {
			t.Fatalf("replay execute = (%q, %v, %v, calls=%d)", resp2, replayed2, err, calls)
		}

		resp3, replayed3, err := runner.Execute(ctx, reqID, func(context.Context) ([]byte, error) {
			calls++
			return nil, nil
		}, RunOptions{
			Scope:       "books.create",
			Fingerprint: fp1,
			ReplayResolver: func(_ context.Context, cached []byte) ([]byte, error) {
				return append(cached, []byte("-fresh")...), nil
			},
		})
		if err != nil || !replayed3 || string(resp3) != "v1-fresh" || calls != 1 {
			t.Fatalf("resolved replay = (%q, %v, %v, calls=%d)", resp3, replayed3, err, calls)
		}

		_, _, err = runner.Execute(ctx, reqID, func(context.Context) ([]byte, error) {
			return nil, nil
		}, RunOptions{Scope: "books.create", Fingerprint: fp2, Field: "request_id"})
		assertStatusError(t, err, aipstatus.CodeInvalidArgument, ReasonFingerprintMismatch, ErrFingerprintMismatch, "", "request_id")
	})

	t.Run("persisted_failure_replay", func(t *testing.T) {
		reqID := NewRequestID()
		wantErr := aipstatus.MustNew(
			aipstatus.CodeAlreadyExists,
			"Book already exists.",
			aipstatus.ErrorInfo{
				Reason:   "BOOK_ALREADY_EXISTS",
				Domain:   "example.com/books",
				Metadata: map[string]string{"book": "books/1"},
			},
		)
		calls := 0

		_, replayed1, err1 := runner.Execute(ctx, reqID, func(context.Context) ([]byte, error) {
			calls++
			return nil, wantErr
		})
		if replayed1 || !errors.Is(err1, wantErr) || calls != 1 {
			t.Fatalf("first failure = (%v, %v, calls=%d)", replayed1, err1, calls)
		}

		_, replayed2, err2 := runner.Execute(ctx, reqID, func(context.Context) ([]byte, error) {
			calls++
			return []byte("should-not-run"), nil
		})
		if !replayed2 || calls != 1 {
			t.Fatalf("replayed failure = (replayed=%v, calls=%d), want (true, 1)", replayed2, calls)
		}
		if aipstatus.CodeOf(err2) != aipstatus.CodeAlreadyExists {
			t.Errorf("replayed failure code = %v, want ALREADY_EXISTS", aipstatus.CodeOf(err2))
		}
		if !errors.Is(err2, aipstatus.MatchReason("example.com/books", "BOOK_ALREADY_EXISTS")) {
			t.Errorf("replayed failure did not preserve ErrorInfo: %v", err2)
		}

		_, _, errMismatch := runner.Execute(ctx, reqID, func(context.Context) ([]byte, error) {
			return nil, nil
		}, RunOptions{Fingerprint: HashFingerprint([]byte("different"))})
		assertStatusError(t, errMismatch, aipstatus.CodeInvalidArgument, ReasonFingerprintMismatch, ErrFingerprintMismatch, "", "")
	})

	t.Run("persisted_plain_error_and_resolver_error_and_custom_clock", func(t *testing.T) {
		now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
		customRunner := MustNewRunner(
			NewMemoryStore(),
			RunnerConfig{
				Clock:          func() time.Time { return now },
				TTL:            time.Minute,
				PersistFailure: func(err error) bool { return err != nil },
			},
		)
		plainErr := errors.New("plain domain failure")
		reqID := NewRequestID()

		_, replayed1, err1 := customRunner.Execute(ctx, reqID, func(context.Context) ([]byte, error) {
			return nil, plainErr
		})
		if replayed1 || !errors.Is(err1, plainErr) {
			t.Fatalf("first plain failure = (%v, %v)", replayed1, err1)
		}

		_, replayed2, err2 := customRunner.Execute(ctx, reqID, func(context.Context) ([]byte, error) {
			return []byte("unexpected"), nil
		})
		if !replayed2 || aipstatus.CodeOf(err2) != aipstatus.CodeUnknown {
			t.Fatalf("replayed plain failure = (%v, %v), want (true, CodeUnknown)", replayed2, err2)
		}

		reqID2 := NewRequestID()
		if _, _, err := customRunner.Execute(ctx, reqID2, func(context.Context) ([]byte, error) {
			return []byte("cached"), nil
		}); err != nil {
			t.Fatalf("seed reqID2 err = %v", err)
		}
		resolverErr := errors.New("resolver failed")
		_, replayedRes, errRes := customRunner.Execute(ctx, reqID2, func(context.Context) ([]byte, error) {
			return nil, nil
		}, RunOptions{
			ReplayResolver: func(context.Context, []byte) ([]byte, error) {
				return nil, resolverErr
			},
		})
		if replayedRes || !errors.Is(errRes, resolverErr) {
			t.Fatalf("resolver error = (%v, %v), want (false, %v)", replayedRes, errRes, resolverErr)
		}
	})

	t.Run("transient_failure_releases_lease", func(t *testing.T) {
		reqID := NewRequestID()
		transient := errors.New("temporary timeout")

		_, replayed, err := runner.Execute(ctx, reqID, func(context.Context) ([]byte, error) {
			return nil, transient
		})
		if replayed || !errors.Is(err, transient) {
			t.Fatalf("transient failure = (%v, %v)", replayed, err)
		}

		resp, replayed2, err2 := runner.Execute(ctx, reqID, func(context.Context) ([]byte, error) {
			return []byte("recovered"), nil
		})
		if err2 != nil || replayed2 || string(resp) != "recovered" {
			t.Fatalf("retry after transient failure = (%q, %v, %v)", resp, replayed2, err2)
		}
	})

	t.Run("panic_releases_lease_and_repanics", func(t *testing.T) {
		reqID := NewRequestID()
		panicked := false
		func() {
			defer func() {
				if r := recover(); r == "boom" {
					panicked = true
				}
			}()
			_, _, _ = runner.Execute(ctx, reqID, func(context.Context) ([]byte, error) {
				panic("boom")
			})
		}()
		if !panicked {
			t.Fatalf("expected panic to propagate")
		}

		resp, replayed, err := runner.Execute(ctx, reqID, func(context.Context) ([]byte, error) {
			return []byte("after-panic"), nil
		})
		if err != nil || replayed || string(resp) != "after-panic" {
			t.Fatalf("execute after panic = (%q, %v, %v)", resp, replayed, err)
		}
	})

	t.Run("complete_uses_without_cancel", func(t *testing.T) {
		reqID := NewRequestID()
		reqCtx, cancel := context.WithCancel(ctx)
		resp, replayed, err := runner.Execute(reqCtx, reqID, func(context.Context) ([]byte, error) {
			cancel()
			return []byte("committed-despite-cancel"), nil
		})
		if err != nil || replayed || string(resp) != "committed-despite-cancel" {
			t.Fatalf("execute with cancel inside fn = (%q, %v, %v)", resp, replayed, err)
		}

		replayResp, replayed2, err2 := runner.Execute(ctx, reqID, func(context.Context) ([]byte, error) {
			t.Fatal("should have replayed committed result")
			return nil, nil
		})
		if err2 != nil || !replayed2 || string(replayResp) != "committed-despite-cancel" {
			t.Fatalf("replay after canceled ctx = (%q, %v, %v)", replayResp, replayed2, err2)
		}
	})
}

type failingCodec struct {
	marshalErr   error
	unmarshalErr error
	marshalCalls int
	unmarshalCnt int
}

func (c *failingCodec) Marshal(v any) ([]byte, error) {
	c.marshalCalls++
	if c.marshalErr != nil {
		return nil, c.marshalErr
	}
	return jsonCodec{}.Marshal(v)
}

func (c *failingCodec) Unmarshal(data []byte, dst any) error {
	c.unmarshalCnt++
	if c.unmarshalErr != nil {
		return c.unmarshalErr
	}
	return jsonCodec{}.Unmarshal(data, dst)
}

func TestRunTyped(t *testing.T) {
	type book struct {
		Name  string `json:"name"`
		Title string `json:"title"`
	}

	ctx := context.Background()
	validID := "550E8400-E29B-41D4-A716-446655440000"

	t.Run("validation_errors", func(t *testing.T) {
		runner := MustNewRunner(NewMemoryStore())
		noop := func(context.Context) (book, error) { return book{}, nil }

		var nilRunner *Runner
		if _, _, err := Run(ctx, nilRunner, Key{ID: validID}, noop); !errors.Is(err, ErrInvalidOption) {
			t.Errorf("nil runner err = %v, want ErrInvalidOption", err)
		}
		var nilCtx context.Context
		//nolint:contextcheck // Intentionally passing nil context to verify ErrInvalidOption.
		if _, _, err := Run(nilCtx, runner, Key{ID: validID}, noop); !errors.Is(err, ErrInvalidOption) {
			t.Errorf("nil ctx err = %v, want ErrInvalidOption", err)
		}
		if _, _, err := Run[book](ctx, runner, Key{ID: validID}, nil); !errors.Is(err, ErrInvalidOption) {
			t.Errorf("nil fn err = %v, want ErrInvalidOption", err)
		}
		if _, _, err := Run(ctx, runner, Key{ID: validID}, noop, RunOptions{}, RunOptions{}); !errors.Is(err, ErrInvalidOption) {
			t.Errorf("multiple opts err = %v, want ErrInvalidOption", err)
		}
		if _, _, err := Run(ctx, runner, Key{ID: validID, Scope: "\xff"}, noop); !errors.Is(err, ErrInvalidOption) {
			t.Errorf("invalid key scope err = %v, want ErrInvalidOption", err)
		}
		if _, _, err := Run(ctx, runner, Key{ID: validID, Scope: "a"}, noop, RunOptions{Scope: "b"}); !errors.Is(err, ErrInvalidOption) {
			t.Errorf("conflicting scope err = %v, want ErrInvalidOption", err)
		}
		if _, _, err := Run(ctx, runner, Key{ID: validID, Fingerprint: []byte("a")}, noop, RunOptions{Fingerprint: []byte("b")}); !errors.Is(err, ErrInvalidOption) {
			t.Errorf("conflicting fingerprint err = %v, want ErrInvalidOption", err)
		}
		if _, _, err := Run(ctx, runner, Key{ID: "not-a-uuid"}, noop, RunOptions{Field: "request_id"}); err == nil {
			t.Fatal("invalid request ID succeeded")
		} else {
			assertStatusError(t, err, aipstatus.CodeInvalidArgument, ReasonInvalidRequestID, ErrInvalidRequestID, "", "request_id")
		}
	})

	t.Run("empty_and_validate_only_bypass_store_and_codec", func(t *testing.T) {
		store := NewMemoryStore()
		codec := &failingCodec{marshalErr: errors.New("boom"), unmarshalErr: errors.New("boom")}
		runner := MustNewRunner(store, RunnerConfig{Codec: codec})

		got, replayed, err := Run(ctx, runner, Key{Scope: "books.create"}, func(context.Context) (book, error) {
			return book{Name: "publishers/acme/books/1", Title: "Dune"}, nil
		})
		if err != nil || replayed || got.Title != "Dune" {
			t.Fatalf("empty ID Run = (%+v, %v, %v)", got, replayed, err)
		}
		if store.Len() != 0 || codec.marshalCalls != 0 || codec.unmarshalCnt != 0 {
			t.Errorf("empty ID touched store (%d) or codec (%d/%d)", store.Len(), codec.marshalCalls, codec.unmarshalCnt)
		}

		vCtx := WithValidateOnly(ctx, true)
		if _, _, err := Run(vCtx, runner, Key{ID: "bad-id"}, func(context.Context) (book, error) {
			t.Fatal("fn must not run for invalid ID even under validate_only")
			return book{}, nil
		}); !errors.Is(err, ErrInvalidRequestID) {
			t.Fatalf("validate_only invalid ID err = %v, want ErrInvalidRequestID", err)
		}

		got2, replayed2, err := Run(vCtx, runner, Key{ID: validID, Scope: "books.create"}, func(context.Context) (book, error) {
			return book{Name: "publishers/acme/books/preview"}, nil
		})
		if err != nil || replayed2 || got2.Name != "publishers/acme/books/preview" {
			t.Fatalf("validate_only Run = (%+v, %v, %v)", got2, replayed2, err)
		}
		if store.Len() != 0 || codec.marshalCalls != 0 || codec.unmarshalCnt != 0 {
			t.Errorf("validate_only touched store (%d) or codec (%d/%d)", store.Len(), codec.marshalCalls, codec.unmarshalCnt)
		}
	})

	t.Run("fresh_replay_resolver_and_persisted_failure", func(t *testing.T) {
		store := NewMemoryStore()
		runner := MustNewRunner(store, RunnerConfig{
			PersistFailure: func(err error) bool {
				return aipstatus.CodeOf(err) == aipstatus.CodeAlreadyExists
			},
		})
		fp := HashFingerprint([]byte("publishers/acme"), []byte("book-1"))
		key := Key{ID: validID, Scope: "books.create", Fingerprint: fp}
		want := book{Name: "publishers/acme/books/book-1", Title: "Dune"}

		calls := 0
		got1, replayed1, err := Run(ctx, runner, key, func(context.Context) (book, error) {
			calls++
			return want, nil
		})
		if err != nil || replayed1 || calls != 1 {
			t.Fatalf("fresh Run = (%+v, %v, %v, calls=%d)", got1, replayed1, err, calls)
		}
		if diff := cmp.Diff(want, got1); diff != "" {
			t.Errorf("fresh diff (-want +got):\n%s", diff)
		}

		got2, replayed2, err := Run(ctx, runner, key, func(context.Context) (book, error) {
			calls++
			return book{Title: "wrong"}, nil
		})
		if err != nil || !replayed2 || calls != 1 {
			t.Fatalf("replay Run = (%+v, %v, %v, calls=%d)", got2, replayed2, err, calls)
		}
		if diff := cmp.Diff(want, got2); diff != "" {
			t.Errorf("replay diff (-want +got):\n%s", diff)
		}

		got3, replayed3, err := Run(ctx, runner, key, func(context.Context) (book, error) {
			calls++
			return book{}, nil
		}, RunOptions{
			ReplayResolver: func(context.Context, []byte) ([]byte, error) {
				return []byte(`{"name":"publishers/acme/books/book-1","title":"Dune Revised"}`), nil
			},
		})
		if err != nil || !replayed3 || got3.Title != "Dune Revised" || calls != 1 {
			t.Fatalf("resolved replay Run = (%+v, %v, %v, calls=%d)", got3, replayed3, err, calls)
		}

		failKey := Key{ID: NewRequestID().String(), Scope: "books.create"}
		wantErr := aipstatus.MustNew(aipstatus.CodeAlreadyExists, "Book exists.", aipstatus.ErrorInfo{
			Reason: "BOOK_EXISTS",
			Domain: "example.com/books",
		})
		if _, replayed, err := Run(ctx, runner, failKey, func(context.Context) (book, error) {
			return book{}, wantErr
		}); replayed || !errors.Is(err, wantErr) {
			t.Fatalf("first failure = (%v, %v)", replayed, err)
		}
		if _, replayed, err := Run(ctx, runner, failKey, func(context.Context) (book, error) {
			t.Fatal("should replay stored failure")
			return book{}, nil
		}); !replayed || aipstatus.CodeOf(err) != aipstatus.CodeAlreadyExists {
			t.Fatalf("replayed failure = (%v, %v)", replayed, err)
		}
	})

	t.Run("codec_marshal_and_unmarshal_errors", func(t *testing.T) {
		store := NewMemoryStore()
		marshalBoom := errors.New("encode failed")
		codec := &failingCodec{marshalErr: marshalBoom}
		runner := MustNewRunner(store, RunnerConfig{Codec: codec})
		key := Key{ID: NewRequestID().String(), Scope: "books.create"}

		_, replayed, err := Run(ctx, runner, key, func(context.Context) (book, error) {
			return book{Name: "b1"}, nil
		})
		if replayed || !errors.Is(err, ErrCodec) || !errors.Is(err, marshalBoom) {
			t.Fatalf("marshal err = (%v, %v), want ErrCodec wrapping %v", replayed, err, marshalBoom)
		}
		if store.Len() != 0 {
			t.Errorf("marshal failure must release lease without persisting, store.Len() = %d", store.Len())
		}

		codec.marshalErr = nil
		if _, _, err := Run(ctx, runner, key, func(context.Context) (book, error) {
			return book{Name: "b1"}, nil
		}); err != nil {
			t.Fatalf("retry after marshal failure err = %v", err)
		}

		unmarshalBoom := errors.New("decode failed")
		codec.unmarshalErr = unmarshalBoom
		_, replayed2, err2 := Run(ctx, runner, key, func(context.Context) (book, error) {
			t.Fatal("fn should not run on replay")
			return book{}, nil
		})
		if replayed2 || !errors.Is(err2, ErrCodec) || !errors.Is(err2, unmarshalBoom) {
			t.Fatalf("unmarshal err = (%v, %v), want (false, ErrCodec wrapping %v)", replayed2, err2, unmarshalBoom)
		}
	})
}

func TestRunnerSynctestInFlightReject(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := NewMemoryStore()
		runner := MustNewRunner(store)
		reqID := NewRequestID()
		fp := HashFingerprint([]byte("op"))

		entered := make(chan struct{})
		release := make(chan struct{})
		doneA := make(chan error, 1)

		go func() {
			_, _, err := runner.Execute(context.Background(), reqID, func(context.Context) ([]byte, error) {
				close(entered)
				<-release
				return []byte("ok"), nil
			}, RunOptions{Fingerprint: fp})
			doneA <- err
		}()

		<-entered
		synctest.Wait()

		_, replayed, errB := runner.Execute(context.Background(), reqID, func(context.Context) ([]byte, error) {
			t.Error("duplicate in-flight fn must not run")
			return nil, nil
		}, RunOptions{Fingerprint: fp})
		if replayed {
			t.Errorf("replayed = true, want false")
		}
		assertStatusError(t, errB, aipstatus.CodeAborted, ReasonRequestInFlight, ErrRequestInFlight, "", "")

		_, _, errMismatch := runner.Execute(context.Background(), reqID, func(context.Context) ([]byte, error) {
			return nil, nil
		}, RunOptions{Fingerprint: HashFingerprint([]byte("different"))})
		assertStatusError(t, errMismatch, aipstatus.CodeInvalidArgument, ReasonFingerprintMismatch, ErrFingerprintMismatch, "", "")

		close(release)
		if err := <-doneA; err != nil {
			t.Fatalf("worker A err = %v", err)
		}
	})
}

func TestRunnerSynctestInFlightWaitReplay(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := NewMemoryStore()
		runner := MustNewRunner(store, RunnerConfig{WaitForInFlight: 100 * time.Millisecond})
		reqID := NewRequestID()
		var execCount atomic.Int32

		entered := make(chan struct{})
		doneA := make(chan struct{})

		go func() {
			defer close(doneA)
			resp, replayed, err := runner.Execute(context.Background(), reqID, func(context.Context) ([]byte, error) {
				execCount.Add(1)
				close(entered)
				time.Sleep(250 * time.Millisecond)
				return []byte("created"), nil
			})
			if err != nil || replayed || string(resp) != "created" {
				t.Errorf("worker A = (%q, %v, %v), want (created, false, nil)", resp, replayed, err)
			}
		}()

		<-entered
		synctest.Wait()

		respB, replayedB, errB := runner.Execute(context.Background(), reqID, func(context.Context) ([]byte, error) {
			execCount.Add(1)
			return []byte("duplicate"), nil
		})
		if errB != nil || !replayedB || !bytes.Equal(respB, []byte("created")) {
			t.Fatalf("worker B = (%q, %v, %v), want (created, true, nil)", respB, replayedB, errB)
		}
		<-doneA
		if execCount.Load() != 1 {
			t.Errorf("execCount = %d, want 1", execCount.Load())
		}
	})
}

func TestRunnerSynctestInFlightWaitFailoverOnTransientError(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := NewMemoryStore()
		runner := MustNewRunner(store, RunnerConfig{WaitForInFlight: 100 * time.Millisecond})
		reqID := NewRequestID()
		transient := errors.New("backend unavailable")

		entered := make(chan struct{})
		doneA := make(chan error, 1)

		go func() {
			_, _, err := runner.Execute(context.Background(), reqID, func(context.Context) ([]byte, error) {
				close(entered)
				time.Sleep(150 * time.Millisecond)
				return nil, transient
			})
			doneA <- err
		}()

		<-entered
		synctest.Wait()

		respB, replayedB, errB := runner.Execute(context.Background(), reqID, func(context.Context) ([]byte, error) {
			return []byte("recovered"), nil
		})
		if errB != nil || replayedB || string(respB) != "recovered" {
			t.Fatalf("worker B failover = (%q, %v, %v), want (recovered, false, nil)", respB, replayedB, errB)
		}
		if errA := <-doneA; !errors.Is(errA, transient) {
			t.Fatalf("worker A err = %v, want %v", errA, transient)
		}
	})
}

func TestRunnerSynctestInFlightWaitContextTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := NewMemoryStore()
		runner := MustNewRunner(store, RunnerConfig{WaitForInFlight: 100 * time.Millisecond})
		reqID := NewRequestID()

		entered := make(chan struct{})
		doneA := make(chan error, 1)

		go func() {
			_, _, err := runner.Execute(context.Background(), reqID, func(context.Context) ([]byte, error) {
				close(entered)
				time.Sleep(time.Second)
				return []byte("slow"), nil
			})
			doneA <- err
		}()

		<-entered
		synctest.Wait()

		waitCtx, cancel := context.WithTimeout(context.Background(), 250*time.Millisecond)
		defer cancel()

		_, replayed, errB := runner.Execute(waitCtx, reqID, func(context.Context) ([]byte, error) {
			t.Error("worker B fn must not run")
			return nil, nil
		})
		if replayed || !errors.Is(errB, context.DeadlineExceeded) {
			t.Fatalf("worker B = (%v, %v), want (false, context.DeadlineExceeded)", replayed, errB)
		}

		if errA := <-doneA; errA != nil {
			t.Fatalf("worker A err = %v", errA)
		}
	})
}

func TestRunnerSynctestLeaseExpiryAndFencing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := NewMemoryStore()
		runner := MustNewRunner(store, RunnerConfig{LeaseTTL: 500 * time.Millisecond})
		reqID := NewRequestID()

		entered := make(chan struct{})
		type result struct {
			resp     []byte
			replayed bool
			err      error
		}
		doneA := make(chan result, 1)

		go func() {
			resp, replayed, err := runner.Execute(context.Background(), reqID, func(context.Context) ([]byte, error) {
				close(entered)
				time.Sleep(time.Second)
				return []byte("stale-a"), nil
			})
			doneA <- result{resp: resp, replayed: replayed, err: err}
		}()

		<-entered
		time.Sleep(600 * time.Millisecond)

		respB, replayedB, errB := runner.Execute(context.Background(), reqID, func(context.Context) ([]byte, error) {
			return []byte("winner-b"), nil
		})
		if errB != nil || replayedB || string(respB) != "winner-b" {
			t.Fatalf("worker B takeover = (%q, %v, %v), want (winner-b, false, nil)", respB, replayedB, errB)
		}

		resA := <-doneA
		if resA.resp != nil || resA.replayed || !errors.Is(resA.err, ErrLeaseLost) {
			t.Fatalf("worker A fenced result = (%q, %v, %v), want (nil, false, ErrLeaseLost)", resA.resp, resA.replayed, resA.err)
		}

		respC, replayedC, errC := runner.Execute(context.Background(), reqID, func(context.Context) ([]byte, error) {
			t.Error("worker C must replay winner-b")
			return nil, nil
		})
		if errC != nil || !replayedC || string(respC) != "winner-b" {
			t.Fatalf("worker C replay = (%q, %v, %v), want (winner-b, true, nil)", respC, replayedC, errC)
		}
	})
}

func TestRunnerSynctestTTLExpiry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := NewMemoryStore()
		runner := MustNewRunner(store, RunnerConfig{TTL: time.Hour})
		reqID := NewRequestID()
		calls := 0

		resp1, replayed1, err1 := runner.Execute(context.Background(), reqID, func(context.Context) ([]byte, error) {
			calls++
			return []byte("first"), nil
		})
		if err1 != nil || replayed1 || string(resp1) != "first" || calls != 1 {
			t.Fatalf("first = (%q, %v, %v, calls=%d)", resp1, replayed1, err1, calls)
		}

		time.Sleep(30 * time.Minute)
		resp2, replayed2, err2 := runner.Execute(context.Background(), reqID, func(context.Context) ([]byte, error) {
			calls++
			return []byte("should-not-run"), nil
		})
		if err2 != nil || !replayed2 || string(resp2) != "first" || calls != 1 {
			t.Fatalf("before expiry = (%q, %v, %v, calls=%d)", resp2, replayed2, err2, calls)
		}

		time.Sleep(31 * time.Minute)
		resp3, replayed3, err3 := runner.Execute(context.Background(), reqID, func(context.Context) ([]byte, error) {
			calls++
			return []byte("second"), nil
		})
		if err3 != nil || replayed3 || string(resp3) != "second" || calls != 2 {
			t.Fatalf("after expiry = (%q, %v, %v, calls=%d)", resp3, replayed3, err3, calls)
		}
	})
}

func BenchmarkRunnerExecuteReplay(b *testing.B) {
	store := NewMemoryStore()
	runner := MustNewRunner(store)
	ctx := context.Background()
	reqID := NewRequestID()
	fp := HashFingerprint([]byte("payload"))
	fn := func(context.Context) ([]byte, error) {
		return []byte(`{"name":"publishers/acme/books/1"}`), nil
	}

	if _, _, err := runner.Execute(ctx, reqID, fn, RunOptions{Scope: "books.create", Fingerprint: fp}); err != nil {
		b.Fatal(err)
	}

	b.ReportAllocs()
	for b.Loop() {
		_, replayed, err := runner.Execute(ctx, reqID, fn, RunOptions{Scope: "books.create", Fingerprint: fp})
		if err != nil || !replayed {
			b.Fatalf("replay = (%v, %v)", replayed, err)
		}
	}
}

func BenchmarkRun_EmptyPassthrough(b *testing.B) {
	type book struct {
		Name string `json:"name"`
	}
	runner := MustNewRunner(NewMemoryStore())
	ctx := context.Background()
	key := Key{Scope: "books.create"}
	fn := func(context.Context) (book, error) {
		return book{Name: "publishers/acme/books/1"}, nil
	}

	b.ReportAllocs()
	for b.Loop() {
		_, replayed, err := Run(ctx, runner, key, fn)
		if err != nil || replayed {
			b.Fatalf("passthrough = (%v, %v)", replayed, err)
		}
	}
}

func BenchmarkRun_Replay(b *testing.B) {
	type book struct {
		Name string `json:"name"`
	}
	runner := MustNewRunner(NewMemoryStore())
	ctx := context.Background()
	key := Key{
		ID:          NewRequestID().String(),
		Scope:       "books.create",
		Fingerprint: HashFingerprint([]byte("payload")),
	}
	fn := func(context.Context) (book, error) {
		return book{Name: "publishers/acme/books/1"}, nil
	}
	if _, _, err := Run(ctx, runner, key, fn); err != nil {
		b.Fatal(err)
	}

	b.ReportAllocs()
	for b.Loop() {
		_, replayed, err := Run(ctx, runner, key, fn)
		if err != nil || !replayed {
			b.Fatalf("replay = (%v, %v)", replayed, err)
		}
	}
}
