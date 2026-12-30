package fields

import "context"

type maskContextKey struct{}

// WithMask returns a derived context carrying mask.
// If ctx is nil, [context.Background] is used as the parent.
func WithMask(ctx context.Context, mask Mask) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, maskContextKey{}, mask)
}

// MaskFromContext returns the [Mask] stored in ctx and true, or ([Omitted], false)
// when ctx is nil or carries no mask.
func MaskFromContext(ctx context.Context) (Mask, bool) {
	if ctx == nil {
		return Omitted(), false
	}
	mask, ok := ctx.Value(maskContextKey{}).(Mask)
	if !ok {
		return Omitted(), false
	}
	return mask, true
}
