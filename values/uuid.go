package values

import (
	"crypto/rand"
	"fmt"
	"io"
	"unicode/utf8"
)

// UUIDOptions configures [ParseUUIDv4] and [MustParseUUIDv4].
//
// The zero value parses hexadecimal digits case-insensitively, attaches no field
// violation, and uses [DefaultErrorDomain].
// Multiple structs merge left to right: boolean flags combine with logical OR,
// and non-empty Field and ErrorDomain strings validate and overwrite earlier values.
// Blank/invalid Field values or invalid ASCII ErrorDomain values fail with
// [ErrInvalidOption].
type UUIDOptions struct {
	// CaseSensitive rejects uppercase hexadecimal digits in UUID input.
	CaseSensitive bool
	// Field attaches an [aipstatus.BadRequest] violation targeting Field on validation errors when non-empty.
	Field string
	// ErrorDomain overrides [DefaultErrorDomain] on validation errors when non-empty.
	ErrorDomain string
}

type uuidConfig struct {
	errCfg        errorConfig
	caseSensitive bool
}

func applyUUIDOptions(cfg *uuidConfig, o UUIDOptions) error {
	if o.CaseSensitive {
		cfg.caseSensitive = true
	}
	if o.Field != "" {
		if err := applyFieldOption(&cfg.errCfg, o.Field); err != nil {
			return err
		}
	}
	if o.ErrorDomain != "" {
		if err := applyDomainOption(&cfg.errCfg, o.ErrorDomain); err != nil {
			return err
		}
	}
	return nil
}

func buildUUIDConfig(opts []UUIDOptions) (uuidConfig, error) {
	var cfg uuidConfig
	if len(opts) == 1 {
		if err := applyUUIDOptions(&cfg, opts[0]); err != nil {
			return uuidConfig{}, err
		}
		return cfg, nil
	}
	for _, o := range opts {
		if err := applyUUIDOptions(&cfg, o); err != nil {
			return uuidConfig{}, err
		}
	}
	return cfg, nil
}

// UUID is a 16-byte RFC 4122 version 4 universally unique identifier.
//
// UUID values are comparable and safe for concurrent read access.
// The zero value represents an unset UUID ([UUID.IsZero] returns true).
type UUID [16]byte

// ParseUUIDv4 validates and parses a 36-character hyphenated RFC 4122 version 4 UUID string.
//
// By default, hexadecimal digits are parsed case-insensitively and formatted canonically
// in lowercase. Setting [UUIDOptions.CaseSensitive] rejects uppercase hexadecimal digits.
// Unhyphenated strings, braces, URN prefixes, non-v4 versions, and non-RFC-4122 variants
// are rejected.
//
// It returns a plain error wrapping [ErrInvalidOption] for invalid options, or an
// [*aipstatus.Error] wrapping [ErrInvalidUTF8] or [ErrInvalidUUID] on validation failure.
func ParseUUIDv4(s string, opts ...UUIDOptions) (UUID, error) {
	cfg, err := buildUUIDConfig(opts)
	if err != nil {
		return UUID{}, err
	}

	if !utf8.ValidString(s) {
		return UUID{}, cfg.errCfg.invalidUTF8Error()
	}
	if len(s) != 36 || s[8] != '-' || s[13] != '-' || s[18] != '-' || s[23] != '-' {
		return UUID{}, cfg.errCfg.newError(ReasonInvalidUUID, ErrInvalidUUID, "UUID must be a 36-character hyphenated RFC 4122 string.", nil)
	}

	var u UUID
	offsets := [16]int{0, 2, 4, 6, 9, 11, 14, 16, 19, 21, 24, 26, 28, 30, 32, 34}
	for i, off := range offsets {
		hi, okHi := decodeHexNibble(s[off], cfg.caseSensitive)
		lo, okLo := decodeHexNibble(s[off+1], cfg.caseSensitive)
		if !okHi || !okLo {
			return UUID{}, cfg.errCfg.newError(ReasonInvalidUUID, ErrInvalidUUID, "UUID contains invalid hexadecimal characters.", nil)
		}
		u[i] = (hi << 4) | lo
	}

	if (u[6] >> 4) != 4 {
		return UUID{}, cfg.errCfg.newError(ReasonInvalidUUID, ErrInvalidUUID, "UUID must be version 4.", nil)
	}
	if (u[8] & 0xc0) != 0x80 {
		return UUID{}, cfg.errCfg.newError(ReasonInvalidUUID, ErrInvalidUUID, "UUID must use the RFC 4122 variant.", nil)
	}

	return u, nil
}

// MustParseUUIDv4 calls [ParseUUIDv4] and panics if validation fails.
func MustParseUUIDv4(s string, opts ...UUIDOptions) UUID {
	u, err := ParseUUIDv4(s, opts...)
	if err != nil {
		panic(err)
	}
	return u
}

// NewUUIDv4 generates a random RFC 4122 version 4 [UUID] using [crypto/rand].
func NewUUIDv4() UUID {
	var u UUID
	_, _ = rand.Read(u[:])
	u[6] = (u[6] & 0x0f) | 0x40
	u[8] = (u[8] & 0x3f) | 0x80
	return u
}

// NewUUIDv4From reads 16 bytes from r and stamps RFC 4122 version 4 and variant bits.
// Passing a nil reader returns an error wrapping [ErrInvalidOption]; short or failing
// reads return the wrapped reader error.
func NewUUIDv4From(r io.Reader) (UUID, error) {
	if r == nil {
		return UUID{}, fmt.Errorf("%w: entropy reader must not be nil", ErrInvalidOption)
	}
	var u UUID
	if _, err := io.ReadFull(r, u[:]); err != nil {
		return UUID{}, fmt.Errorf("values: read UUID entropy: %w", err)
	}
	u[6] = (u[6] & 0x0f) | 0x40
	u[8] = (u[8] & 0x3f) | 0x80
	return u, nil
}

func decodeHexNibble(b byte, caseSensitive bool) (byte, bool) {
	switch {
	case b >= '0' && b <= '9':
		return b - '0', true
	case b >= 'a' && b <= 'f':
		return b - 'a' + 10, true
	case b >= 'A' && b <= 'F':
		if caseSensitive {
			return 0, false
		}
		return b - 'A' + 10, true
	default:
		return 0, false
	}
}

const lowerHexDigits = "0123456789abcdef"

// IsZero reports whether u is the zero [UUID].
func (u UUID) IsZero() bool {
	return u == UUID{}
}

// String returns the canonical lowercase hyphenated 36-character RFC 4122 form of u,
// or "" for the zero [UUID].
func (u UUID) String() string {
	if u.IsZero() {
		return ""
	}
	var buf [36]byte
	buf[8] = '-'
	buf[13] = '-'
	buf[18] = '-'
	buf[23] = '-'
	offsets := [16]int{0, 2, 4, 6, 9, 11, 14, 16, 19, 21, 24, 26, 28, 30, 32, 34}
	for i, off := range offsets {
		buf[off] = lowerHexDigits[u[i]>>4]
		buf[off+1] = lowerHexDigits[u[i]&0x0f]
	}
	return string(buf[:])
}

// Bytes returns a newly allocated 16-byte copy of u.
func (u UUID) Bytes() []byte {
	out := make([]byte, 16)
	copy(out, u[:])
	return out
}

// MarshalText implements [encoding.TextMarshaler], encoding u in canonical lowercase form
// or empty bytes for the zero value.
func (u UUID) MarshalText() ([]byte, error) {
	if u.IsZero() {
		return []byte(""), nil
	}
	return []byte(u.String()), nil
}

// UnmarshalText implements [encoding.TextUnmarshaler], decoding an RFC 4122 version 4 UUID
// with default [ParseUUIDv4] rules or empty text into the zero value.
func (u *UUID) UnmarshalText(text []byte) error {
	if u == nil {
		return errorConfig{}.newError(ReasonInvalidUUID, ErrInvalidUUID, "Cannot unmarshal into nil UUID.", nil)
	}
	if len(text) == 0 {
		*u = UUID{}
		return nil
	}
	parsed, err := ParseUUIDv4(string(text))
	if err != nil {
		return err
	}
	*u = parsed
	return nil
}
