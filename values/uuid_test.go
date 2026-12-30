package values_test

import (
	"bytes"
	"errors"
	"io"
	"testing"

	"github.com/AndreiCocan/golang-aip/aipstatus"
	"github.com/AndreiCocan/golang-aip/values"
)

func TestParseUUIDv4(t *testing.T) {
	tests := []struct {
		name       string
		input      string
		opts       []values.UUIDOptions
		want       string
		wantErr    error
		wantReason string
	}{
		{
			name:  "valid lowercase v4",
			input: "550e8400-e29b-41d4-a716-446655440000",
			want:  "550e8400-e29b-41d4-a716-446655440000",
		},
		{
			name:  "valid uppercase v4 normalized to lowercase",
			input: "550E8400-E29B-41D4-A716-446655440000",
			want:  "550e8400-e29b-41d4-a716-446655440000",
		},
		{
			name:  "variant 8",
			input: "f47ac10b-58cc-4372-8567-0e02b2c3d479",
			want:  "f47ac10b-58cc-4372-8567-0e02b2c3d479",
		},
		{
			name:  "variant b",
			input: "f47ac10b-58cc-4372-b567-0e02b2c3d479",
			want:  "f47ac10b-58cc-4372-b567-0e02b2c3d479",
		},
		{
			name:       "reject uppercase with CaseSensitive",
			input:      "550E8400-E29B-41D4-A716-446655440000",
			opts:       []values.UUIDOptions{{CaseSensitive: true}},
			wantErr:    values.ErrInvalidUUID,
			wantReason: values.ReasonInvalidUUID,
		},
		{
			name:       "reject version 1",
			input:      "550e8400-e29b-11d4-a716-446655440000",
			wantErr:    values.ErrInvalidUUID,
			wantReason: values.ReasonInvalidUUID,
		},
		{
			name:       "reject version 0",
			input:      "f47ac10b-58cc-0372-8567-0e02b2c3d479",
			wantErr:    values.ErrInvalidUUID,
			wantReason: values.ReasonInvalidUUID,
		},
		{
			name:       "reject non-RFC4122 variant 0",
			input:      "550e8400-e29b-41d4-0716-446655440000",
			wantErr:    values.ErrInvalidUUID,
			wantReason: values.ReasonInvalidUUID,
		},
		{
			name:       "reject non-RFC4122 variant c",
			input:      "550e8400-e29b-41d4-c716-446655440000",
			wantErr:    values.ErrInvalidUUID,
			wantReason: values.ReasonInvalidUUID,
		},
		{
			name:       "reject unhyphenated 32-char hex",
			input:      "550e8400e29b41d4a716446655440000",
			wantErr:    values.ErrInvalidUUID,
			wantReason: values.ReasonInvalidUUID,
		},
		{
			name:       "reject braces",
			input:      "{550e8400-e29b-41d4-a716-446655440000}",
			wantErr:    values.ErrInvalidUUID,
			wantReason: values.ReasonInvalidUUID,
		},
		{
			name:       "reject urn prefix",
			input:      "urn:uuid:550e8400-e29b-41d4-a716-446655440000",
			wantErr:    values.ErrInvalidUUID,
			wantReason: values.ReasonInvalidUUID,
		},
		{
			name:       "reject non-hex character",
			input:      "550e8400-e29b-41d4-a716-44665544000g",
			wantErr:    values.ErrInvalidUUID,
			wantReason: values.ReasonInvalidUUID,
		},
		{
			name:       "reject nil UUID all zeros",
			input:      "00000000-0000-0000-0000-000000000000",
			wantErr:    values.ErrInvalidUUID,
			wantReason: values.ReasonInvalidUUID,
		},
		{
			name:       "reject empty",
			input:      "",
			wantErr:    values.ErrInvalidUUID,
			wantReason: values.ReasonInvalidUUID,
		},
		{
			name:       "reject invalid UTF-8",
			input:      "550e8400-e29b-41d4-a716-4466554400\xff\xfe",
			wantErr:    values.ErrInvalidUTF8,
			wantReason: values.ReasonInvalidUTF8,
		},
		{
			name:  "zero option struct",
			input: "550e8400-e29b-41d4-a716-446655440000",
			opts:  []values.UUIDOptions{{}},
			want:  "550e8400-e29b-41d4-a716-446655440000",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := values.ParseUUIDv4(tc.input, tc.opts...)
			if tc.wantErr != nil {
				assertStatusError(t, err, aipstatus.CodeInvalidArgument, tc.wantReason, tc.wantErr, "", "")
				return
			}
			if err != nil {
				t.Fatalf("ParseUUIDv4(%q) unexpected error: %v", tc.input, err)
			}
			if got.IsZero() {
				t.Error("IsZero() = true, want false")
			}
			if got.String() != tc.want {
				t.Errorf("String() = %q, want %q", got.String(), tc.want)
			}
		})
	}
}

func TestUUIDGenerationZeroAndMarshaling(t *testing.T) {
	u1 := values.NewUUIDv4()
	u2 := values.NewUUIDv4()
	if u1.IsZero() || u2.IsZero() || u1 == u2 {
		t.Fatalf("NewUUIDv4 produced invalid or duplicate UUIDs: %v, %v", u1, u2)
	}
	if _, err := values.ParseUUIDv4(u1.String(), values.UUIDOptions{CaseSensitive: true}); err != nil {
		t.Fatalf("generated UUID failed strict ParseUUIDv4: %v", err)
	}

	raw := make([]byte, 16)
	for i := range raw {
		raw[i] = byte(i)
	}
	det, err := values.NewUUIDv4From(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("NewUUIDv4From failed: %v", err)
	}
	if _, err := values.ParseUUIDv4(det.String(), values.UUIDOptions{CaseSensitive: true}); err != nil {
		t.Fatalf("deterministic UUID failed strict ParseUUIDv4: %v", err)
	}

	if _, err := values.NewUUIDv4From(nil); err == nil {
		t.Fatal("NewUUIDv4From(nil) succeeded")
	} else {
		assertInvalidOption(t, err)
	}
	if _, err := values.NewUUIDv4From(bytes.NewReader([]byte{1, 2, 3})); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Errorf("NewUUIDv4From(short) = %v, want ErrUnexpectedEOF", err)
	}

	bCopy := det.Bytes()
	if len(bCopy) != 16 {
		t.Fatalf("len(Bytes()) = %d, want 16", len(bCopy))
	}
	bCopy[0] ^= 0xff
	if det.Bytes()[0] == bCopy[0] {
		t.Error("Bytes() mutation leaked into UUID")
	}

	var zero values.UUID
	if !zero.IsZero() || zero.String() != "" {
		t.Fatalf("unexpected zero UUID: %v", zero)
	}
	tb, err := zero.MarshalText()
	if err != nil || len(tb) != 0 {
		t.Fatalf("zero.MarshalText() = (%q, %v), want empty nil", tb, err)
	}

	tb, err = det.MarshalText()
	if err != nil || string(tb) != det.String() {
		t.Fatalf("MarshalText() = (%q, %v)", tb, err)
	}
	var decoded values.UUID
	if err := decoded.UnmarshalText(tb); err != nil || decoded != det {
		t.Fatalf("UnmarshalText(%q) = (%v, %v), want %v", tb, decoded, err, det)
	}
	if err := decoded.UnmarshalText(nil); err != nil || !decoded.IsZero() {
		t.Fatalf("UnmarshalText(nil) = (%v, %v), want zero", decoded, err)
	}
	if err := decoded.UnmarshalText([]byte("not-a-uuid")); !errors.Is(err, values.ErrInvalidUUID) {
		t.Errorf("UnmarshalText(invalid) = %v, want ErrInvalidUUID", err)
	}

	var nilUUID *values.UUID
	if err := nilUUID.UnmarshalText(tb); !errors.Is(err, values.ErrInvalidUUID) {
		t.Errorf("nil.UnmarshalText() = %v, want ErrInvalidUUID", err)
	}

	defer func() {
		if recover() == nil {
			t.Fatal("MustParseUUIDv4(invalid) did not panic")
		}
	}()
	values.MustParseUUIDv4("not-a-uuid")
}

func BenchmarkParseUUIDv4(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		u, err := values.ParseUUIDv4("550e8400-e29b-41d4-a716-446655440000")
		if err != nil || u.IsZero() {
			b.Fatal(err)
		}
	}
}
