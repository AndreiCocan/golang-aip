package idempotency

import (
	"context"
	"errors"
	"fmt"
)

type validateOnlyKey struct{}

// WithValidateOnly returns a derived context carrying the validate-only flag.
// If ctx is nil, [context.Background] is used as the parent context.
func WithValidateOnly(ctx context.Context, validateOnly bool) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, validateOnlyKey{}, validateOnly)
}

// IsValidateOnly reports whether ctx has validate-only mode enabled via [WithValidateOnly].
// It returns false for a nil context or a context without the flag set.
func IsValidateOnly(ctx context.Context) bool {
	if ctx == nil {
		return false
	}
	v, _ := ctx.Value(validateOnlyKey{}).(bool)
	return v
}

// DryRun dispatches to validate when [IsValidateOnly] is true and to execute otherwise.
//
// When validate returns an error matching [ErrDryRunRollback], DryRun suppresses that
// sentinel error and returns the preview value with a nil error so transactional
// dry-run helpers can roll back cleanly while returning the computed preview.
// Passing a nil ctx, validate, or execute callback fails with [ErrInvalidOption].
func DryRun[T any](
	ctx context.Context,
	validate func(context.Context) (T, error),
	execute func(context.Context) (T, error),
) (T, error) {
	var zero T
	if ctx == nil {
		return zero, fmt.Errorf("%w: context must not be nil", ErrInvalidOption)
	}
	if validate == nil {
		return zero, fmt.Errorf("%w: validate function must not be nil", ErrInvalidOption)
	}
	if execute == nil {
		return zero, fmt.Errorf("%w: execute function must not be nil", ErrInvalidOption)
	}
	if IsValidateOnly(ctx) {
		res, err := validate(ctx)
		if errors.Is(err, ErrDryRunRollback) {
			return res, nil
		}
		return res, err
	}
	return execute(ctx)
}
