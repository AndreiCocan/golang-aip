package pagination

import (
	"encoding/base64"
	"encoding/binary"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/AndreiCocan/golang-aip/aipstatus"
)

func TestNewCodecValidation(t *testing.T) {
	cipher := MustNewAESGCM(testKey(1, 32))
	tests := []struct {
		name    string
		cipher  Cipher
		cfg     []PagerConfig
		wantErr error
	}{
		{
			name:   "valid defaults",
			cipher: cipher,
		},
		{
			name:   "valid disable expiry",
			cipher: cipher,
			cfg:    []PagerConfig{{DisableExpiry: true}},
		},
		{
			name:    "multiple config structs",
			cipher:  cipher,
			cfg:     []PagerConfig{{}, {}},
			wantErr: ErrInvalidOption,
		},
		{
			name:    "nil cipher",
			cipher:  nil,
			wantErr: ErrInvalidOption,
		},
		{
			name:    "negative TTL",
			cipher:  cipher,
			cfg:     []PagerConfig{{TTL: -time.Second}},
			wantErr: ErrInvalidOption,
		},
		{
			name:    "DisableExpiry with positive TTL",
			cipher:  cipher,
			cfg:     []PagerConfig{{DisableExpiry: true, TTL: time.Minute}},
			wantErr: ErrInvalidOption,
		},
		{
			name:    "negative max token length",
			cipher:  cipher,
			cfg:     []PagerConfig{{MaxTokenLength: -1}},
			wantErr: ErrInvalidOption,
		},
		{
			name:    "negative max cursor keys",
			cipher:  cipher,
			cfg:     []PagerConfig{{MaxCursorKeys: -1}},
			wantErr: ErrInvalidOption,
		},
		{
			name:    "whitespace field",
			cipher:  cipher,
			cfg:     []PagerConfig{{Field: "   "}},
			wantErr: ErrInvalidOption,
		},
		{
			name:    "invalid error domain",
			cipher:  cipher,
			cfg:     []PagerConfig{{ErrorDomain: "bad domain"}},
			wantErr: ErrInvalidOption,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			c, err := NewCodec(tc.cipher, tc.cfg...)
			if tc.wantErr != nil {
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("NewCodec() error = %v, want %v", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("NewCodec() unexpected error: %v", err)
			}
			if c == nil {
				t.Fatal("NewCodec() returned nil")
			}
		})
	}
}

func TestMustNewCodecPanics(t *testing.T) {
	defer func() {
		if r := recover(); r == nil {
			t.Fatal("MustNewCodec(nil) did not panic")
		}
	}()
	_ = MustNewCodec(nil)
}

func TestCodecEncodeDecodeRoundTripAndLimits(t *testing.T) {
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	ciphers := []struct {
		name   string
		cipher Cipher
	}{
		{"AESGCM", MustNewAESGCM(testKey(1, 32))},
		{"HMACSHA256", MustNewHMACSHA256(testKey(2, 32))},
	}

	for _, ci := range ciphers {
		t.Run(ci.name, func(t *testing.T) {
			codec := MustNewCodec(ci.cipher, PagerConfig{
				Clock: func() time.Time { return now },
				TTL:   time.Hour,
			})
			cur := Cursor{
				Keys:          []KeyValue{TimeKey(now), StringKey("book-42")},
				Offset:        50,
				RemainingSkip: 10,
			}
			fp := NewFingerprint("publishers/1", "title")

			tok, err := codec.Encode(cur, TokenOptions{Fingerprint: fp})
			if err != nil {
				t.Fatalf("Encode() error = %v", err)
			}
			if strings.ContainsAny(tok, "+/=") {
				t.Fatalf("token %q is not raw URL-safe base64", tok)
			}

			got, err := codec.Decode(tok, TokenOptions{Fingerprint: fp})
			if err != nil {
				t.Fatalf("Decode() error = %v", err)
			}
			if !got.Equal(cur) {
				t.Fatalf("Decode() = %+v, want %+v", got, cur)
			}

			if _, err := codec.Encode(cur, TokenOptions{}, TokenOptions{}); !errors.Is(err, ErrInvalidOption) {
				t.Fatalf("Encode(>1 opts) error = %v, want ErrInvalidOption", err)
			}
			if _, err := codec.Decode(tok, TokenOptions{}, TokenOptions{}); !errors.Is(err, ErrInvalidOption) {
				t.Fatalf("Decode(>1 opts) error = %v, want ErrInvalidOption", err)
			}
		})
	}
}

func TestCodecTTLAndFailClosed(t *testing.T) {
	cipher := MustNewAESGCM(testKey(1, 32))
	base := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	current := base
	clock := func() time.Time { return current }

	codecWithTTL := MustNewCodec(cipher, PagerConfig{Clock: clock, TTL: time.Hour, Field: "page_token"})
	codecNoTTL := MustNewCodec(cipher, PagerConfig{Clock: clock, DisableExpiry: true, Field: "page_token"})

	tokWithExpiry, err := codecWithTTL.Encode(Cursor{Offset: 1})
	if err != nil {
		t.Fatalf("Encode() error = %v", err)
	}
	tokNoExpiry, err := codecNoTTL.Encode(Cursor{Offset: 2})
	if err != nil {
		t.Fatalf("Encode(no TTL) error = %v", err)
	}

	if _, err := codecWithTTL.Decode(tokNoExpiry); !errors.Is(err, ErrTokenExpired) {
		t.Fatalf("Decode(missing expiry on TTL codec) error = %v, want %v", err, ErrTokenExpired)
	}

	current = base.Add(59 * time.Minute)
	if _, err := codecWithTTL.Decode(tokWithExpiry); err != nil {
		t.Fatalf("Decode(before expiry) unexpected error: %v", err)
	}

	current = base.Add(time.Hour)
	for _, tc := range []struct {
		name  string
		codec *Codec
	}{
		{"codec with TTL", codecWithTTL},
		{"codec without TTL still enforces embedded expiry", codecNoTTL},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := tc.codec.Decode(tokWithExpiry)
			assertInvalidArgError(t, err, ReasonTokenExpired, ErrTokenExpired, "page_token")
		})
	}
}

func TestCodecFingerprintFailClosed(t *testing.T) {
	cipher := MustNewAESGCM(testKey(1, 32))
	fpA := NewFingerprint("parent/a", "filter=1")
	fpB := NewFingerprint("parent/a", "filter=2")

	strict := MustNewCodec(cipher, PagerConfig{DisableExpiry: true, Field: "page_token"})
	relaxed := MustNewCodec(cipher, PagerConfig{DisableExpiry: true, DisableFingerprintCheck: true})

	tokBound, err := strict.Encode(Cursor{Offset: 10}, TokenOptions{Fingerprint: fpA})
	if err != nil {
		t.Fatalf("Encode(bound) error = %v", err)
	}
	tokUnbound, err := strict.Encode(Cursor{Offset: 10})
	if err != nil {
		t.Fatalf("Encode(unbound) error = %v", err)
	}

	if _, err := strict.Decode(tokBound, TokenOptions{Fingerprint: fpA}); err != nil {
		t.Fatalf("Decode(matching fp) error = %v", err)
	}
	if _, err := strict.Decode(tokUnbound); err != nil {
		t.Fatalf("Decode(both unbound) error = %v", err)
	}

	failCases := []struct {
		name  string
		token string
		opts  []TokenOptions
	}{
		{"mismatched fingerprint", tokBound, []TokenOptions{{Fingerprint: fpB}}},
		{"bound token decoded without fingerprint", tokBound, nil},
		{"unbound token decoded with fingerprint", tokUnbound, []TokenOptions{{Fingerprint: fpA}}},
	}
	for _, tc := range failCases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := strict.Decode(tc.token, tc.opts...)
			assertInvalidArgError(t, err, ReasonFingerprintMismatch, ErrFingerprintMismatch, "page_token")
		})
	}

	if _, err := relaxed.Decode(tokBound, TokenOptions{Fingerprint: fpB}); err != nil {
		t.Fatalf("DisableFingerprintCheck mismatch error = %v", err)
	}
	if _, err := relaxed.Decode(tokBound); err != nil {
		t.Fatalf("DisableFingerprintCheck omitted fp error = %v", err)
	}
	if _, err := relaxed.Decode(tokUnbound, TokenOptions{Fingerprint: fpA}); err != nil {
		t.Fatalf("DisableFingerprintCheck unbound token error = %v", err)
	}
}

func TestCodecDecodeErrorsAndStrictBase64(t *testing.T) {
	cipher := MustNewAESGCM(testKey(1, 32))
	codec := MustNewCodec(cipher, PagerConfig{DisableExpiry: true, MaxTokenLength: 64, Field: "page_token"})

	if _, err := codec.Encode(Cursor{Keys: []KeyValue{StringKey(strings.Repeat("a", 80))}}); !errors.Is(err, ErrTokenTooLarge) {
		t.Fatalf("Encode(oversize) error = %v, want %v", err, ErrTokenTooLarge)
	}

	_, err := codec.Decode("")
	assertInvalidArgError(t, err, ReasonInvalidToken, ErrInvalidToken, "page_token")

	tooLong := strings.Repeat("!", 65)
	_, err = codec.Decode(tooLong)
	assertInvalidArgError(t, err, ReasonTokenTooLong, ErrTokenTooLong, "page_token")

	validTok, err := codec.Encode(Cursor{Offset: 1})
	if err != nil {
		t.Fatalf("Encode() error = %v", err)
	}
	raw, err := base64.RawURLEncoding.DecodeString(validTok)
	if err != nil {
		t.Fatalf("base64 decode error = %v", err)
	}
	padded := base64.URLEncoding.EncodeToString(raw)
	if padded != validTok {
		_, err = codec.Decode(padded)
		assertInvalidArgError(t, err, ReasonInvalidToken, ErrInvalidToken, "page_token")
	}

	nonCanonical := "AB"
	if _, err := codec.Decode(nonCanonical); !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("Decode(non-canonical base64) error = %v, want %v", err, ErrInvalidToken)
	}

	var nilCodec *Codec
	if _, err := nilCodec.Encode(Cursor{}); !errors.Is(err, ErrInvalidOption) {
		t.Fatalf("nil.Encode() error = %v, want %v", err, ErrInvalidOption)
	}
	if _, err := nilCodec.Decode("abc"); !errors.Is(err, ErrInvalidOption) {
		t.Fatalf("nil.Decode() error = %v, want %v", err, ErrInvalidOption)
	}
}

func TestCodecDecodeKeyCountExceedsRemainingPayload(t *testing.T) {
	cipher := MustNewAESGCM(testKey(3, 32))
	codec := MustNewCodec(cipher, PagerConfig{
		DisableExpiry: true,
		MaxCursorKeys: 1 << 20,
		Field:         "page_token",
	})

	raw := binary.AppendUvarint([]byte{payloadVersion, 0, 0, 0}, 1<<19)
	sealed, err := cipher.Seal(raw)
	if err != nil {
		t.Fatalf("cipher.Seal() error = %v", err)
	}
	tok := base64.RawURLEncoding.EncodeToString(sealed)

	_, err = codec.Decode(tok)
	assertInvalidArgError(t, err, ReasonInvalidToken, ErrInvalidToken, "page_token")
}

func FuzzCodecDecode(f *testing.F) {
	cipher := MustNewAESGCM(testKey(7, 32))
	codec := MustNewCodec(cipher, PagerConfig{DisableExpiry: true})
	tok, err := codec.Encode(Cursor{
		Keys:          []KeyValue{Int64Key(10), StringKey("abc"), BytesKey([]byte{1, 2})},
		Offset:        5,
		RemainingSkip: 2,
	})
	if err != nil {
		f.Fatal(err)
	}
	f.Add(tok)
	f.Add("")
	f.Add("not-valid-base64!!!")
	f.Add(strings.Repeat("A", DefaultMaxTokenLength+1))

	f.Fuzz(func(_ *testing.T, token string) {
		_, _ = codec.Decode(token)
	})
}

func BenchmarkCodecEncodeDecode(b *testing.B) {
	codec := MustNewCodec(MustNewAESGCM(testKey(1, 32)))
	cur := Cursor{
		Keys:   []KeyValue{TimeKey(time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)), StringKey("resource-12345")},
		Offset: 50,
	}
	fp := NewFingerprint("projects/p/locations/us-east1", "create_time desc")
	tokOpts := TokenOptions{Fingerprint: fp}

	b.ReportAllocs()
	for b.Loop() {
		tok, err := codec.Encode(cur, tokOpts)
		if err != nil {
			b.Fatal(err)
		}
		if _, err := codec.Decode(tok, tokOpts); err != nil {
			b.Fatal(err)
		}
	}
}

func assertInvalidArgError(t *testing.T, err error, wantReason string, wantCause error, wantField string) {
	t.Helper()
	if err == nil {
		t.Fatalf("got nil error, want %v", wantCause)
	}
	if !errors.Is(err, wantCause) {
		t.Fatalf("errors.Is(%v, %v) = false", err, wantCause)
	}
	st, ok := aipstatus.FromError(err)
	if !ok {
		t.Fatalf("expected *aipstatus.Error, got %T: %v", err, err)
	}
	if st.Code() != aipstatus.CodeInvalidArgument {
		t.Fatalf("status code = %v, want %v", st.Code(), aipstatus.CodeInvalidArgument)
	}
	if st.ErrorInfo().Reason != wantReason {
		t.Fatalf("status reason = %q, want %q", st.ErrorInfo().Reason, wantReason)
	}
	if wantField != "" {
		br, ok := aipstatus.DetailAs[aipstatus.BadRequest](err)
		if !ok {
			t.Fatalf("expected BadRequest detail on field %q, got none", wantField)
		}
		if len(br.FieldViolations) != 1 || br.FieldViolations[0].Field != wantField {
			t.Fatalf("FieldViolations = %+v, want single violation on %q", br.FieldViolations, wantField)
		}
	}
}
