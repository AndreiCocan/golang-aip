// Package resourcename provides Unicode Normalization Form C (NFC) primitives,
// code-point counting, resource ID validation and generation, and resource name
// parsing, matching, formatting, and validation.
//
// Core types include [ResourceType] for service-qualified resource types,
// [Reference] for resource reference constraints, [Pattern] for compiled
// resource name templates, [Descriptor] for multi-pattern resource schemas,
// and [Name] for parsed resource name values. Standalone helpers [Validate],
// [SplitFullName], and [JoinFullName] operate on raw relative and full
// resource names without a compiled pattern.
package resourcename

import (
	"errors"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"

	"github.com/AndreiCocan/golang-aip/aipstatus"
)

const (
	// UnicodeVersion is the Unicode standard version used for NFC normalization checks and transforms.
	UnicodeVersion = norm.Version

	// DefaultErrorDomain is the default [aipstatus.ErrorInfo] domain used by errors returned from this package.
	DefaultErrorDomain = "github.com/AndreiCocan/golang-aip/resourcename"

	// ReasonInvalidUTF8 is the [aipstatus.ErrorInfo] reason used when an input string is not valid UTF-8.
	ReasonInvalidUTF8 = "INVALID_UTF8"
)

// ErrInvalidUTF8 reports that an input string is not valid UTF-8.
var ErrInvalidUTF8 = errors.New("resourcename: invalid UTF-8")

// IsNFC reports whether s is valid UTF-8 in Unicode Normalization Form C.
// It returns false if s contains invalid UTF-8 bytes.
func IsNFC(s string) bool {
	i := firstNonASCII(s)
	if i == len(s) {
		return true
	}
	if !utf8.ValidString(s[i:]) {
		return false
	}
	return isNormalizedNFC(s[max(0, i-1):])
}

// NormalizeNFC returns s in Unicode Normalization Form C.
// Strings already in NFC are returned unchanged; pure ASCII strings and strings
// passing the NFC quick check do not allocate.
//
// If s contains invalid UTF-8 bytes, NormalizeNFC returns an [*aipstatus.Error]
// with code [aipstatus.CodeInvalidArgument], reason [ReasonInvalidUTF8], and
// cause [ErrInvalidUTF8].
func NormalizeNFC(s string) (string, error) {
	i := firstNonASCII(s)
	if i == len(s) {
		return s, nil
	}
	if !utf8.ValidString(s[i:]) {
		return "", newUnicodeInvalidUTF8Error()
	}
	return norm.NFC.String(s), nil
}

// CodePointCount returns the number of Unicode code points in s.
//
// If s contains invalid UTF-8 bytes, CodePointCount returns an [*aipstatus.Error]
// with code [aipstatus.CodeInvalidArgument], reason [ReasonInvalidUTF8], and
// cause [ErrInvalidUTF8].
func CodePointCount(s string) (int, error) {
	i := firstNonASCII(s)
	if i == len(s) {
		return len(s), nil
	}
	suffixCount, ok := validUTF8AndCount(s[i:])
	if !ok {
		return 0, newUnicodeInvalidUTF8Error()
	}
	return i + suffixCount, nil
}

func firstNonASCII(s string) int {
	for i := range len(s) {
		if s[i] >= utf8.RuneSelf {
			return i
		}
	}
	return len(s)
}

func validUTF8AndCount(s string) (int, bool) {
	count := 0
	for i := 0; i < len(s); {
		if s[i] < utf8.RuneSelf {
			i++
			count++
			continue
		}
		r, size := utf8.DecodeRuneInString(s[i:])
		if r == utf8.RuneError && size == 1 {
			return 0, false
		}
		i += size
		count++
	}
	return count, true
}

func isNormalizedNFC(s string) bool {
	n := norm.NFC.QuickSpanString(s)
	if n == len(s) {
		return true
	}
	return norm.NFC.IsNormalString(s[n:])
}

func newUnicodeInvalidUTF8Error() error {
	return aipstatus.MustNew(
		aipstatus.CodeInvalidArgument,
		"Input string must be valid UTF-8.",
		aipstatus.ErrorInfo{
			Reason: ReasonInvalidUTF8,
			Domain: DefaultErrorDomain,
		},
		aipstatus.Options{Cause: ErrInvalidUTF8},
	)
}
