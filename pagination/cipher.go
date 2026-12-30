package pagination

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"slices"
)

const (
	cipherVersion  byte = 0x01
	aesKeySize          = 32
	hmacMinKeySize      = 32
	hmacNonceSize       = 16
	hmacTagSize         = sha256.Size
)

var (
	hmacMaskDomain = []byte("golang-aip/pagination/hmac-sha256/v1/mask")
	hmacMACDomain  = []byte("golang-aip/pagination/hmac-sha256/v1/mac")
)

// Cipher seals and opens opaque byte payloads for page token serialization.
// Implementations must authenticate ciphertexts and provide confidentiality or
// opaque masking so callers cannot inspect or forge token payloads.
type Cipher interface {
	Seal(plaintext []byte) ([]byte, error)
	Open(ciphertext []byte) ([]byte, error)
}

// AESGCM is an authenticated encryption [Cipher] using AES-256-GCM with random
// 12-byte nonces and support for key rotation via fallback decryption keys.
// AESGCM values are immutable after construction and safe for concurrent use.
type AESGCM struct {
	primary   cipher.AEAD
	fallbacks []cipher.AEAD
}

// NewAESGCM constructs an [AESGCM] cipher that seals with primaryKey and opens
// with primaryKey followed by any fallbackKeys in order.
// Primary and every fallback key must be exactly 32 bytes; invalid key lengths
// fail with an error wrapping [ErrInvalidKey]. Input slices are cloned on construction.
func NewAESGCM(primaryKey []byte, fallbackKeys ...[]byte) (*AESGCM, error) {
	primary, err := newAESGCMAEAD(primaryKey, "primary")
	if err != nil {
		return nil, err
	}
	var fallbacks []cipher.AEAD
	if len(fallbackKeys) > 0 {
		fallbacks = make([]cipher.AEAD, len(fallbackKeys))
		for i, k := range fallbackKeys {
			aead, err := newAESGCMAEAD(k, fmt.Sprintf("fallback[%d]", i))
			if err != nil {
				return nil, err
			}
			fallbacks[i] = aead
		}
	}
	return &AESGCM{
		primary:   primary,
		fallbacks: fallbacks,
	}, nil
}

// MustNewAESGCM calls [NewAESGCM] and panics if key validation fails.
func MustNewAESGCM(primaryKey []byte, fallbackKeys ...[]byte) *AESGCM {
	a, err := NewAESGCM(primaryKey, fallbackKeys...)
	if err != nil {
		panic(err)
	}
	return a
}

func newAESGCMAEAD(key []byte, label string) (cipher.AEAD, error) {
	if len(key) != aesKeySize {
		return nil, fmt.Errorf("%w: %s AES-GCM key must be %d bytes, got %d", ErrInvalidKey, label, aesKeySize, len(key))
	}
	cloned := slices.Clone(key)
	block, err := aes.NewCipher(cloned)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidKey, err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidKey, err)
	}
	return aead, nil
}

// Seal encrypts and authenticates plaintext using the primary AES-256-GCM key,
// prepending a version byte (bound as additional authenticated data) and a
// random 12-byte nonce. Calling Seal on a nil or zero-value receiver wraps [ErrInvalidKey].
func (a *AESGCM) Seal(plaintext []byte) ([]byte, error) {
	if a == nil || a.primary == nil {
		return nil, fmt.Errorf("%w: nil or uninitialized AES-GCM cipher", ErrInvalidKey)
	}
	nonceSize := a.primary.NonceSize()
	out := make([]byte, 1+nonceSize, 1+nonceSize+len(plaintext)+a.primary.Overhead())
	out[0] = cipherVersion
	nonce := out[1 : 1+nonceSize]
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	//nolint:gosec // G407 false positive: nonce slice out[1:1+nonceSize] is filled by crypto/rand.Read; only out[0] is constant.
	return a.primary.Seal(out, nonce, plaintext, out[:1]), nil
}

// Open authenticates and decrypts ciphertext produced by [AESGCM.Seal], trying
// the primary key first and then each configured fallback key.
// Malformed, truncated, version-mismatched, or tampered inputs fail with [ErrInvalidToken].
// Calling Open on a nil or zero-value receiver wraps [ErrInvalidKey].
func (a *AESGCM) Open(ciphertext []byte) ([]byte, error) {
	if a == nil || a.primary == nil {
		return nil, fmt.Errorf("%w: nil or uninitialized AES-GCM cipher", ErrInvalidKey)
	}
	nonceSize := a.primary.NonceSize()
	minLen := 1 + nonceSize + a.primary.Overhead()
	if len(ciphertext) < minLen || ciphertext[0] != cipherVersion {
		return nil, ErrInvalidToken
	}
	aad := ciphertext[:1]
	nonce := ciphertext[1 : 1+nonceSize]
	sealed := ciphertext[1+nonceSize:]

	if plaintext, err := a.primary.Open(nil, nonce, sealed, aad); err == nil {
		if plaintext == nil {
			return []byte{}, nil
		}
		return plaintext, nil
	}
	for _, fb := range a.fallbacks {
		if plaintext, err := fb.Open(nil, nonce, sealed, aad); err == nil {
			if plaintext == nil {
				return []byte{}, nil
			}
			return plaintext, nil
		}
	}
	return nil, ErrInvalidToken
}

type hmacKeyPair struct {
	maskKey [sha256.Size]byte
	macKey  [sha256.Size]byte
}

// HMACSHA256 is an Encrypt-then-MAC [Cipher] that derives distinct masking and
// authentication subkeys via domain-separated HMAC-SHA256, masks payloads with a
// CTR-mode HMAC-SHA256 keystream using random 16-byte nonces, and verifies tags
// in constant time. HMACSHA256 values are immutable and safe for concurrent use.
type HMACSHA256 struct {
	initialized bool
	primary     hmacKeyPair
	fallbacks   []hmacKeyPair
}

// NewHMACSHA256 constructs an [HMACSHA256] cipher that seals with primaryKey
// and opens with primaryKey followed by any fallbackKeys in order.
// Primary and every fallback key must be at least 32 bytes; shorter keys fail
// with an error wrapping [ErrInvalidKey].
func NewHMACSHA256(primaryKey []byte, fallbackKeys ...[]byte) (*HMACSHA256, error) {
	primary, err := deriveHMACKeyPair(primaryKey, "primary")
	if err != nil {
		return nil, err
	}
	var fallbacks []hmacKeyPair
	if len(fallbackKeys) > 0 {
		fallbacks = make([]hmacKeyPair, len(fallbackKeys))
		for i, k := range fallbackKeys {
			pair, err := deriveHMACKeyPair(k, fmt.Sprintf("fallback[%d]", i))
			if err != nil {
				return nil, err
			}
			fallbacks[i] = pair
		}
	}
	return &HMACSHA256{
		initialized: true,
		primary:     primary,
		fallbacks:   fallbacks,
	}, nil
}

// MustNewHMACSHA256 calls [NewHMACSHA256] and panics if key validation fails.
func MustNewHMACSHA256(primaryKey []byte, fallbackKeys ...[]byte) *HMACSHA256 {
	h, err := NewHMACSHA256(primaryKey, fallbackKeys...)
	if err != nil {
		panic(err)
	}
	return h
}

func deriveHMACKeyPair(key []byte, label string) (hmacKeyPair, error) {
	if len(key) < hmacMinKeySize {
		return hmacKeyPair{}, fmt.Errorf("%w: %s HMAC-SHA256 key must be at least %d bytes, got %d", ErrInvalidKey, label, hmacMinKeySize, len(key))
	}
	var pair hmacKeyPair
	m := hmac.New(sha256.New, key)
	m.Write(hmacMaskDomain)
	m.Sum(pair.maskKey[:0])

	m.Reset()
	m.Write(hmacMACDomain)
	m.Sum(pair.macKey[:0])
	return pair, nil
}

// Seal masks plaintext with a random 16-byte nonce and appends an HMAC-SHA256
// tag over the version byte, nonce, and masked payload.
// Calling Seal on a nil or zero-value receiver wraps [ErrInvalidKey].
func (h *HMACSHA256) Seal(plaintext []byte) ([]byte, error) {
	if h == nil || !h.initialized {
		return nil, fmt.Errorf("%w: nil or uninitialized HMAC-SHA256 cipher", ErrInvalidKey)
	}
	payloadEnd := 1 + hmacNonceSize + len(plaintext)
	out := make([]byte, payloadEnd+hmacTagSize)
	out[0] = cipherVersion
	nonce := out[1 : 1+hmacNonceSize]
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	xorCTRKeystream(out[1+hmacNonceSize:payloadEnd], plaintext, h.primary.maskKey[:], nonce)

	mac := hmac.New(sha256.New, h.primary.macKey[:])
	mac.Write(out[:payloadEnd])
	mac.Sum(out[payloadEnd:payloadEnd])
	return out, nil
}

// Open verifies the HMAC-SHA256 tag in constant time against the primary key
// and then any fallback keys, unmasking and returning the plaintext on match.
// Malformed, truncated, version-mismatched, or tampered inputs fail with [ErrInvalidToken].
// Calling Open on a nil or zero-value receiver wraps [ErrInvalidKey].
func (h *HMACSHA256) Open(ciphertext []byte) ([]byte, error) {
	if h == nil || !h.initialized {
		return nil, fmt.Errorf("%w: nil or uninitialized HMAC-SHA256 cipher", ErrInvalidKey)
	}
	if len(ciphertext) < 1+hmacNonceSize+hmacTagSize || ciphertext[0] != cipherVersion {
		return nil, ErrInvalidToken
	}
	payloadEnd := len(ciphertext) - hmacTagSize
	authenticated := ciphertext[:payloadEnd]
	tag := ciphertext[payloadEnd:]
	nonce := ciphertext[1 : 1+hmacNonceSize]
	masked := ciphertext[1+hmacNonceSize : payloadEnd]

	if verifyHMACTag(h.primary.macKey[:], authenticated, tag) {
		out := make([]byte, len(masked))
		xorCTRKeystream(out, masked, h.primary.maskKey[:], nonce)
		return out, nil
	}
	for i := range h.fallbacks {
		fb := &h.fallbacks[i]
		if verifyHMACTag(fb.macKey[:], authenticated, tag) {
			out := make([]byte, len(masked))
			xorCTRKeystream(out, masked, fb.maskKey[:], nonce)
			return out, nil
		}
	}
	return nil, ErrInvalidToken
}

func verifyHMACTag(macKey, data, tag []byte) bool {
	var expected [hmacTagSize]byte
	mac := hmac.New(sha256.New, macKey)
	mac.Write(data)
	mac.Sum(expected[:0])
	return hmac.Equal(expected[:], tag)
}

func xorCTRKeystream(dst, src, maskKey, nonce []byte) {
	if len(src) == 0 {
		return
	}
	mac := hmac.New(sha256.New, maskKey)
	var block [sha256.Size]byte
	var ctr [8]byte
	var counter uint64

	for offset := 0; offset < len(src); offset += sha256.Size {
		binary.BigEndian.PutUint64(ctr[:], counter)
		mac.Reset()
		mac.Write(nonce)
		mac.Write(ctr[:])
		mac.Sum(block[:0])

		n := min(sha256.Size, len(src)-offset)
		for i := range n {
			dst[offset+i] = src[offset+i] ^ block[i]
		}
		counter++
	}
}
