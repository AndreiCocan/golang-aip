package values

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"unicode/utf8"
)

// Secret wraps a sensitive value of type T to prevent accidental disclosure through
// formatting, structured logging, text marshaling, or JSON marshaling.
//
// All formatting, logging, and text-marshaling methods emit [Redacted], and [Secret.MarshalJSON]
// always emits JSON null. Callers must call [Secret.Expose] explicitly to access the wrapped value.
// The zero value represents an unset secret ([Secret.IsSet] returns false).
type Secret[T any] struct {
	value T
	set   bool
}

// NewSecret constructs a set [Secret] wrapping v.
func NewSecret[T any](v T) Secret[T] {
	return Secret[T]{
		value: v,
		set:   true,
	}
}

// IsSet reports whether s holds a secret value.
func (s Secret[T]) IsSet() bool {
	return s.set
}

// IsZero reports whether s is unset.
func (s Secret[T]) IsZero() bool {
	return !s.set
}

// Expose returns the underlying secret value and true when s is set,
// or the zero value of T and false when s is unset.
func (s Secret[T]) Expose() (T, bool) {
	if !s.set {
		var zero T
		return zero, false
	}
	return s.value, true
}

// Clear resets s to the unset zero state and zeros the underlying slice bytes when T is []byte.
// Clear is a no-op on a nil receiver.
func (s *Secret[T]) Clear() {
	if s == nil {
		return
	}
	if b, ok := any(s.value).([]byte); ok {
		clear(b)
	}
	var zero T
	s.value = zero
	s.set = false
}

// String implements [fmt.Stringer], always returning [Redacted].
func (s Secret[T]) String() string {
	return Redacted
}

// GoString implements [fmt.GoStringer], always returning [Redacted].
func (s Secret[T]) GoString() string {
	return Redacted
}

// Format implements [fmt.Formatter], always writing [Redacted] for every format verb.
func (s Secret[T]) Format(st fmt.State, _ rune) {
	_, _ = io.WriteString(st, Redacted)
}

// LogValue implements [slog.LogValuer], always returning a string value containing [Redacted].
func (s Secret[T]) LogValue() slog.Value {
	return slog.StringValue(Redacted)
}

// MarshalText implements [encoding.TextMarshaler], always returning [Redacted].
func (s Secret[T]) MarshalText() ([]byte, error) {
	return []byte(Redacted), nil
}

// MarshalJSON implements [json.Marshaler], always returning JSON null so sensitive
// values are never serialized into outbound JSON payloads.
func (s Secret[T]) MarshalJSON() ([]byte, error) {
	return []byte("null"), nil
}

// UnmarshalJSON implements [json.Unmarshaler], decoding a JSON value into s and marking it set.
// JSON null clears s via [Secret.Clear]. Invalid JSON leaves s unmodified.
func (s *Secret[T]) UnmarshalJSON(data []byte) error {
	if s == nil {
		return errors.New("values: cannot unmarshal JSON into nil Secret")
	}
	if bytes.Equal(bytes.TrimSpace(data), []byte("null")) {
		s.Clear()
		return nil
	}
	var v T
	if err := json.Unmarshal(data, &v); err != nil {
		return err
	}
	s.value = v
	s.set = true
	return nil
}

// ObfuscateOptions configures [Obfuscate] and [ObfuscateEmail].
//
// The zero value masks all code points in [Obfuscate] (or preserves 1 leading
// code point of the local part in [ObfuscateEmail]) using '*'.
// Multiple structs merge left to right: positive KeepPrefix and KeepSuffix values
// overwrite earlier values (non-positive values are ignored), and valid non-zero
// MaskRune values overwrite earlier runes.
type ObfuscateOptions struct {
	// KeepPrefix sets the number of leading Unicode code points left unmasked.
	KeepPrefix int
	// KeepSuffix sets the number of trailing Unicode code points left unmasked.
	KeepSuffix int
	// MaskRune sets the replacement rune used for masked positions (0 uses '*').
	MaskRune rune
}

type obfuscateConfig struct {
	keepPrefix int
	keepSuffix int
	maskRune   rune
}

func applyObfuscateOptions(cfg *obfuscateConfig, o ObfuscateOptions) {
	if o.KeepPrefix > 0 {
		cfg.keepPrefix = o.KeepPrefix
	}
	if o.KeepSuffix > 0 {
		cfg.keepSuffix = o.KeepSuffix
	}
	if o.MaskRune != 0 && utf8.ValidRune(o.MaskRune) {
		cfg.maskRune = o.MaskRune
	}
}

func buildObfuscateConfig(opts []ObfuscateOptions) obfuscateConfig {
	cfg := obfuscateConfig{
		maskRune: '*',
	}
	if len(opts) == 1 {
		applyObfuscateOptions(&cfg, opts[0])
		return cfg
	}
	for _, o := range opts {
		applyObfuscateOptions(&cfg, o)
	}
	return cfg
}

// Obfuscate masks Unicode code points of s with '*' (or [ObfuscateOptions.MaskRune]).
//
// By default all code points are masked. When [ObfuscateOptions.KeepPrefix] or
// [ObfuscateOptions.KeepSuffix] is positive, if the requested unmasked prefix and
// suffix would cover the entire string, all code points are masked so short inputs
// are never returned verbatim.
func Obfuscate(s string, opts ...ObfuscateOptions) string {
	if s == "" {
		return ""
	}
	cfg := buildObfuscateConfig(opts)
	return maskRunes(s, cfg.keepPrefix, cfg.keepSuffix, cfg.maskRune)
}

// ObfuscateEmail masks an email address while preserving contextual cues
// (for example, "ada@example.com" becomes "a**@e*****e.com").
//
// Inputs lacking a valid local and domain part around "@" have all code points masked.
// When [ObfuscateOptions.KeepPrefix] or [ObfuscateOptions.KeepSuffix] is positive,
// it controls the local part.
func ObfuscateEmail(email string, opts ...ObfuscateOptions) string {
	if email == "" {
		return ""
	}
	cfg := buildObfuscateConfig(opts)
	at := strings.LastIndexByte(email, '@')
	if at <= 0 || at == len(email)-1 {
		return maskRunes(email, 0, 0, cfg.maskRune)
	}

	local := email[:at]
	domain := email[at+1:]

	localPrefix := 1
	localSuffix := 0
	if cfg.keepPrefix > 0 || cfg.keepSuffix > 0 {
		localPrefix = cfg.keepPrefix
		localSuffix = cfg.keepSuffix
	}
	obfLocal := maskRunes(local, localPrefix, localSuffix, cfg.maskRune)

	var obfDomain string
	dot := strings.LastIndexByte(domain, '.')
	if dot > 0 && dot < len(domain)-1 {
		host := domain[:dot]
		tld := domain[dot:]
		obfDomain = maskRunes(host, 1, 1, cfg.maskRune) + tld
	} else {
		obfDomain = maskRunes(domain, 1, 1, cfg.maskRune)
	}

	return obfLocal + "@" + obfDomain
}

func maskRunes(s string, keepPrefix, keepSuffix int, maskRune rune) string {
	n := utf8.RuneCountInString(s)
	if n == 0 {
		return ""
	}
	if keepPrefix < 0 {
		keepPrefix = 0
	}
	if keepSuffix < 0 {
		keepSuffix = 0
	}
	if keepPrefix >= n || keepSuffix >= n || keepPrefix >= n-keepSuffix {
		keepPrefix = 0
		keepSuffix = 0
	}

	maskLen := utf8.RuneLen(maskRune)
	if maskLen < 0 {
		maskLen = 1
	}
	maskedCount := n - keepPrefix - keepSuffix
	var grow int
	if keepPrefix == 0 && keepSuffix == 0 {
		grow = n * maskLen
	} else {
		grow = len(s) + maskedCount*(maskLen-1)
	}

	var sb strings.Builder
	sb.Grow(grow)
	i := 0
	for _, r := range s {
		if i < keepPrefix || i >= n-keepSuffix {
			sb.WriteRune(r)
		} else {
			sb.WriteRune(maskRune)
		}
		i++
	}
	return sb.String()
}
