package pagination

import (
	"bytes"
	"crypto/rand"
	"errors"
	"testing"

	"github.com/google/go-cmp/cmp"
)

func testKey(seed byte, n int) []byte {
	k := make([]byte, n)
	for i := range k {
		k[i] = seed + byte(i)
	}
	return k
}

func TestAESGCMConstruction(t *testing.T) {
	validKey := testKey(1, 32)
	tests := []struct {
		name      string
		primary   []byte
		fallbacks [][]byte
		wantErr   error
	}{
		{
			name:    "valid primary only",
			primary: validKey,
		},
		{
			name:      "valid primary and fallbacks",
			primary:   validKey,
			fallbacks: [][]byte{testKey(2, 32), testKey(3, 32)},
		},
		{
			name:    "nil primary",
			primary: nil,
			wantErr: ErrInvalidKey,
		},
		{
			name:    "short primary 16 bytes",
			primary: testKey(1, 16),
			wantErr: ErrInvalidKey,
		},
		{
			name:    "long primary 48 bytes",
			primary: testKey(1, 48),
			wantErr: ErrInvalidKey,
		},
		{
			name:      "invalid fallback length",
			primary:   validKey,
			fallbacks: [][]byte{testKey(2, 32), testKey(3, 31)},
			wantErr:   ErrInvalidKey,
		},
		{
			name:      "nil fallback",
			primary:   validKey,
			fallbacks: [][]byte{nil},
			wantErr:   ErrInvalidKey,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			c, err := NewAESGCM(tc.primary, tc.fallbacks...)
			if tc.wantErr != nil {
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("NewAESGCM() error = %v, want %v", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("NewAESGCM() unexpected error: %v", err)
			}
			if c == nil {
				t.Fatal("NewAESGCM() returned nil cipher")
			}
		})
	}
}

func TestMustNewAESGCMPanics(t *testing.T) {
	defer func() {
		if r := recover(); r == nil {
			t.Fatal("MustNewAESGCM() did not panic on invalid key")
		}
	}()
	_ = MustNewAESGCM(testKey(1, 16))
}

func TestAESGCMSealOpenAndRotation(t *testing.T) {
	k1 := testKey(10, 32)
	k2 := testKey(20, 32)
	k3 := testKey(30, 32)

	k1Mut := append([]byte(nil), k1...)
	c1 := MustNewAESGCM(k1Mut)
	clear(k1Mut)

	plaintexts := [][]byte{
		{},
		[]byte("a"),
		[]byte("cursor-payload-with-multiple-blocks-0123456789abcdef0123456789abcdef"),
	}

	for _, pt := range plaintexts {
		ct1, err := c1.Seal(pt)
		if err != nil {
			t.Fatalf("Seal(%q) error = %v", pt, err)
		}
		ct2, err := c1.Seal(pt)
		if err != nil {
			t.Fatalf("Seal(%q) second call error = %v", pt, err)
		}
		if bytes.Equal(ct1, ct2) {
			t.Fatalf("Seal(%q) produced identical ciphertexts; expected random nonces", pt)
		}
		if ct1[0] != cipherVersion {
			t.Fatalf("wire version = %#x, want %#x", ct1[0], cipherVersion)
		}
		if wantLen := 1 + 12 + len(pt) + 16; len(ct1) != wantLen {
			t.Fatalf("len(ciphertext) = %d, want %d", len(ct1), wantLen)
		}

		got, err := c1.Open(ct1)
		if err != nil {
			t.Fatalf("Open() error = %v", err)
		}
		if diff := cmp.Diff(pt, got); diff != "" {
			t.Fatalf("Open() mismatch (-want +got):\n%s", diff)
		}

		rotated := MustNewAESGCM(k2, k1)
		gotRotated, err := rotated.Open(ct1)
		if err != nil {
			t.Fatalf("rotated Open() error = %v", err)
		}
		if diff := cmp.Diff(pt, gotRotated); diff != "" {
			t.Fatalf("rotated Open() mismatch (-want +got):\n%s", diff)
		}

		other := MustNewAESGCM(k3)
		if _, err := other.Open(ct1); !errors.Is(err, ErrInvalidToken) {
			t.Fatalf("other.Open() error = %v, want %v", err, ErrInvalidToken)
		}
	}
}

func TestAESGCMTamperingAndNilReceiver(t *testing.T) {
	c := MustNewAESGCM(testKey(1, 32))
	ct, err := c.Seal([]byte("secret cursor"))
	if err != nil {
		t.Fatalf("Seal() error = %v", err)
	}

	for i := range ct {
		tampered := append([]byte(nil), ct...)
		tampered[i] ^= 0x01
		if _, err := c.Open(tampered); !errors.Is(err, ErrInvalidToken) {
			t.Fatalf("Open(tampered[%d]) error = %v, want %v", i, err, ErrInvalidToken)
		}
	}

	for _, short := range [][]byte{nil, {}, {cipherVersion}, ct[:len(ct)-1]} {
		if _, err := c.Open(short); !errors.Is(err, ErrInvalidToken) {
			t.Fatalf("Open(len=%d) error = %v, want %v", len(short), err, ErrInvalidToken)
		}
	}

	var nilCipher *AESGCM
	if _, err := nilCipher.Seal([]byte("x")); !errors.Is(err, ErrInvalidKey) {
		t.Fatalf("nil.Seal() error = %v, want %v", err, ErrInvalidKey)
	}
	if _, err := nilCipher.Open(ct); !errors.Is(err, ErrInvalidKey) {
		t.Fatalf("nil.Open() error = %v, want %v", err, ErrInvalidKey)
	}
	var zeroCipher AESGCM
	if _, err := zeroCipher.Seal([]byte("x")); !errors.Is(err, ErrInvalidKey) {
		t.Fatalf("zero.Seal() error = %v, want %v", err, ErrInvalidKey)
	}
	if _, err := zeroCipher.Open(ct); !errors.Is(err, ErrInvalidKey) {
		t.Fatalf("zero.Open() error = %v, want %v", err, ErrInvalidKey)
	}
}

func TestHMACSHA256Construction(t *testing.T) {
	valid32 := testKey(1, 32)
	valid64 := testKey(2, 64)
	tests := []struct {
		name      string
		primary   []byte
		fallbacks [][]byte
		wantErr   error
	}{
		{
			name:    "valid 32-byte primary",
			primary: valid32,
		},
		{
			name:      "valid 64-byte primary and fallbacks",
			primary:   valid64,
			fallbacks: [][]byte{valid32, testKey(3, 40)},
		},
		{
			name:    "nil primary",
			primary: nil,
			wantErr: ErrInvalidKey,
		},
		{
			name:    "short primary 31 bytes",
			primary: testKey(1, 31),
			wantErr: ErrInvalidKey,
		},
		{
			name:      "short fallback",
			primary:   valid32,
			fallbacks: [][]byte{testKey(2, 16)},
			wantErr:   ErrInvalidKey,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			c, err := NewHMACSHA256(tc.primary, tc.fallbacks...)
			if tc.wantErr != nil {
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("NewHMACSHA256() error = %v, want %v", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("NewHMACSHA256() unexpected error: %v", err)
			}
			if c.primary.maskKey == c.primary.macKey {
				t.Fatal("derived maskKey and macKey must be distinct")
			}
		})
	}
}

func TestMustNewHMACSHA256Panics(t *testing.T) {
	defer func() {
		if r := recover(); r == nil {
			t.Fatal("MustNewHMACSHA256() did not panic on invalid key")
		}
	}()
	_ = MustNewHMACSHA256(testKey(1, 16))
}

func TestHMACSHA256SealOpenAndRotation(t *testing.T) {
	k1 := testKey(40, 32)
	k2 := testKey(50, 48)
	k3 := testKey(60, 32)

	k1Mut := append([]byte(nil), k1...)
	c1 := MustNewHMACSHA256(k1Mut)
	clear(k1Mut)

	large := make([]byte, 100)
	if _, err := rand.Read(large); err != nil {
		t.Fatalf("rand.Read() error = %v", err)
	}

	plaintexts := [][]byte{
		{},
		[]byte("x"),
		bytes.Repeat([]byte("A"), 32),
		large,
	}

	for _, pt := range plaintexts {
		ct1, err := c1.Seal(pt)
		if err != nil {
			t.Fatalf("Seal(len=%d) error = %v", len(pt), err)
		}
		ct2, err := c1.Seal(pt)
		if err != nil {
			t.Fatalf("Seal(len=%d) second call error = %v", len(pt), err)
		}
		if bytes.Equal(ct1, ct2) {
			t.Fatalf("Seal(len=%d) produced identical outputs; expected random nonces", len(pt))
		}
		if ct1[0] != cipherVersion {
			t.Fatalf("wire version = %#x, want %#x", ct1[0], cipherVersion)
		}
		if wantLen := 1 + hmacNonceSize + len(pt) + hmacTagSize; len(ct1) != wantLen {
			t.Fatalf("len(ciphertext) = %d, want %d", len(ct1), wantLen)
		}
		if len(pt) > 8 && bytes.Contains(ct1, pt) {
			t.Fatalf("masked ciphertext leaked plaintext")
		}

		got, err := c1.Open(ct1)
		if err != nil {
			t.Fatalf("Open() error = %v", err)
		}
		if diff := cmp.Diff(pt, got); diff != "" {
			t.Fatalf("Open() mismatch (-want +got):\n%s", diff)
		}

		rotated := MustNewHMACSHA256(k2, k1)
		gotRotated, err := rotated.Open(ct1)
		if err != nil {
			t.Fatalf("rotated Open() error = %v", err)
		}
		if diff := cmp.Diff(pt, gotRotated); diff != "" {
			t.Fatalf("rotated Open() mismatch (-want +got):\n%s", diff)
		}

		other := MustNewHMACSHA256(k3)
		if _, err := other.Open(ct1); !errors.Is(err, ErrInvalidToken) {
			t.Fatalf("other.Open() error = %v, want %v", err, ErrInvalidToken)
		}
	}
}

func TestHMACSHA256TamperingAndNilReceiver(t *testing.T) {
	c := MustNewHMACSHA256(testKey(1, 32))
	ct, err := c.Seal([]byte("secret cursor payload"))
	if err != nil {
		t.Fatalf("Seal() error = %v", err)
	}

	for i := range ct {
		tampered := append([]byte(nil), ct...)
		tampered[i] ^= 0x80
		if _, err := c.Open(tampered); !errors.Is(err, ErrInvalidToken) {
			t.Fatalf("Open(tampered[%d]) error = %v, want %v", i, err, ErrInvalidToken)
		}
	}

	for _, short := range [][]byte{nil, {}, {cipherVersion}, ct[:1+hmacNonceSize+hmacTagSize-1]} {
		if _, err := c.Open(short); !errors.Is(err, ErrInvalidToken) {
			t.Fatalf("Open(len=%d) error = %v, want %v", len(short), err, ErrInvalidToken)
		}
	}

	var nilCipher *HMACSHA256
	if _, err := nilCipher.Seal([]byte("x")); !errors.Is(err, ErrInvalidKey) {
		t.Fatalf("nil.Seal() error = %v, want %v", err, ErrInvalidKey)
	}
	if _, err := nilCipher.Open(ct); !errors.Is(err, ErrInvalidKey) {
		t.Fatalf("nil.Open() error = %v, want %v", err, ErrInvalidKey)
	}
	var zeroCipher HMACSHA256
	if _, err := zeroCipher.Seal([]byte("x")); !errors.Is(err, ErrInvalidKey) {
		t.Fatalf("zero.Seal() error = %v, want %v", err, ErrInvalidKey)
	}
	if _, err := zeroCipher.Open(ct); !errors.Is(err, ErrInvalidKey) {
		t.Fatalf("zero.Open() error = %v, want %v", err, ErrInvalidKey)
	}
}

func BenchmarkAESGCMSealOpen(b *testing.B) {
	c := MustNewAESGCM(testKey(1, 32))
	pt := []byte("0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef")

	b.ReportAllocs()
	for b.Loop() {
		ct, err := c.Seal(pt)
		if err != nil {
			b.Fatal(err)
		}
		if _, err := c.Open(ct); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkHMACSHA256SealOpen(b *testing.B) {
	c := MustNewHMACSHA256(testKey(1, 32))
	pt := []byte("0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef")

	b.ReportAllocs()
	for b.Loop() {
		ct, err := c.Seal(pt)
		if err != nil {
			b.Fatal(err)
		}
		if _, err := c.Open(ct); err != nil {
			b.Fatal(err)
		}
	}
}
