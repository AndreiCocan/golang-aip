package fields_test

import (
	"context"
	"testing"

	"github.com/AndreiCocan/golang-aip/fields"
)

func TestMaskContext(t *testing.T) {
	var nilCtx context.Context
	parsed := fields.MustParse("title,author.name")

	tests := []struct {
		name     string
		buildCtx func(context.Context) context.Context
		wantMask fields.Mask
		wantOK   bool
	}{
		{
			name:     "nil context",
			buildCtx: func(context.Context) context.Context { return nilCtx },
			wantMask: fields.Omitted(),
			wantOK:   false,
		},
		{
			name:     "unset context",
			buildCtx: func(base context.Context) context.Context { return base },
			wantMask: fields.Omitted(),
			wantOK:   false,
		},
		{
			name:     "with mask on nil parent",
			buildCtx: func(context.Context) context.Context { return fields.WithMask(nilCtx, parsed) },
			wantMask: parsed,
			wantOK:   true,
		},
		{
			name:     "with empty mask",
			buildCtx: func(base context.Context) context.Context { return fields.WithMask(base, fields.Empty()) },
			wantMask: fields.Empty(),
			wantOK:   true,
		},
		{
			name:     "with omitted mask explicitly attached",
			buildCtx: func(base context.Context) context.Context { return fields.WithMask(base, fields.Omitted()) },
			wantMask: fields.Omitted(),
			wantOK:   true,
		},
		{
			name:     "with wildcard mask",
			buildCtx: func(base context.Context) context.Context { return fields.WithMask(base, fields.Wildcard()) },
			wantMask: fields.Wildcard(),
			wantOK:   true,
		},
		{
			name:     "with parsed mask",
			buildCtx: func(base context.Context) context.Context { return fields.WithMask(base, parsed) },
			wantMask: parsed,
			wantOK:   true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := fields.MaskFromContext(tt.buildCtx(t.Context()))
			if ok != tt.wantOK || !got.Equal(tt.wantMask) {
				t.Fatalf("MaskFromContext() = (%v, %v), want (%v, %v)", got, ok, tt.wantMask, tt.wantOK)
			}
		})
	}

	t.Run("child shadows parent without mutating parent", func(t *testing.T) {
		parent := fields.WithMask(t.Context(), parsed)
		childMask := fields.MustParse("name")
		child := fields.WithMask(parent, childMask)

		gotParent, ok := fields.MaskFromContext(parent)
		if !ok || !gotParent.Equal(parsed) {
			t.Fatalf("parent MaskFromContext() = (%v, %v), want (%v, true)", gotParent, ok, parsed)
		}
		gotChild, ok := fields.MaskFromContext(child)
		if !ok || !gotChild.Equal(childMask) {
			t.Fatalf("child MaskFromContext() = (%v, %v), want (%v, true)", gotChild, ok, childMask)
		}
	})
}
