package idempotency

import (
	"context"
	"errors"
	"fmt"
	"testing"
)

func TestValidateOnlyContext(t *testing.T) {
	var nilCtx context.Context
	if IsValidateOnly(nilCtx) {
		t.Errorf("IsValidateOnly(nil) = true, want false")
	}

	base := context.Background()
	if IsValidateOnly(base) {
		t.Errorf("IsValidateOnly(Background) = true, want false")
	}

	enabled := WithValidateOnly(base, true)
	if !IsValidateOnly(enabled) {
		t.Errorf("IsValidateOnly(enabled) = false, want true")
	}

	disabled := WithValidateOnly(enabled, false)
	if IsValidateOnly(disabled) {
		t.Errorf("IsValidateOnly(disabled) = true, want false")
	}

	fromNil := WithValidateOnly(nilCtx, true)
	if !IsValidateOnly(fromNil) {
		t.Errorf("IsValidateOnly(WithValidateOnly(nil, true)) = false, want true")
	}
}

func TestDryRun(t *testing.T) {
	t.Run("live_execution", func(t *testing.T) {
		got, err := DryRun(
			context.Background(),
			func(context.Context) (string, error) {
				t.Fatal("validate should not run on live context")
				return "", nil
			},
			func(context.Context) (string, error) {
				return "executed", nil
			},
		)
		if err != nil || got != "executed" {
			t.Fatalf("DryRun(live) = (%q, %v), want (executed, nil)", got, err)
		}
	})

	t.Run("validate_only_success", func(t *testing.T) {
		ctx := WithValidateOnly(context.Background(), true)
		got, err := DryRun(
			ctx,
			func(context.Context) (string, error) {
				return "preview", nil
			},
			func(context.Context) (string, error) {
				t.Fatal("execute should not run on validate_only context")
				return "", nil
			},
		)
		if err != nil || got != "preview" {
			t.Fatalf("DryRun(validate_only) = (%q, %v), want (preview, nil)", got, err)
		}
	})

	t.Run("validate_only_rollback_sentinel", func(t *testing.T) {
		ctx := WithValidateOnly(context.Background(), true)
		got, err := DryRun(
			ctx,
			func(context.Context) (string, error) {
				return "rolled-back-preview", fmt.Errorf("tx rolled back: %w", ErrDryRunRollback)
			},
			func(context.Context) (string, error) {
				t.Fatal("execute should not run")
				return "", nil
			},
		)
		if err != nil || got != "rolled-back-preview" {
			t.Fatalf("DryRun(rollback) = (%q, %v), want (rolled-back-preview, nil)", got, err)
		}
	})

	t.Run("validate_only_error_propagated", func(t *testing.T) {
		wantErr := errors.New("permission denied")
		ctx := WithValidateOnly(context.Background(), true)
		_, err := DryRun(
			ctx,
			func(context.Context) (string, error) {
				return "", wantErr
			},
			func(context.Context) (string, error) {
				return "executed", nil
			},
		)
		if !errors.Is(err, wantErr) {
			t.Fatalf("DryRun(error) err = %v, want %v", err, wantErr)
		}
	})

	t.Run("invalid_arguments", func(t *testing.T) {
		noop := func(context.Context) (int, error) { return 0, nil }
		var nilCtx context.Context
		if _, err := DryRun(nilCtx, noop, noop); !errors.Is(err, ErrInvalidOption) {
			t.Errorf("nil ctx err = %v, want ErrInvalidOption", err)
		}
		if _, err := DryRun(context.Background(), nil, noop); !errors.Is(err, ErrInvalidOption) {
			t.Errorf("nil validate err = %v, want ErrInvalidOption", err)
		}
		if _, err := DryRun(context.Background(), noop, nil); !errors.Is(err, ErrInvalidOption) {
			t.Errorf("nil execute err = %v, want ErrInvalidOption", err)
		}
	})
}
