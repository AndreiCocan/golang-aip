package etag

import (
	"fmt"
	"iter"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/AndreiCocan/golang-aip/aipstatus"
)

type resolvedMatchOptions struct {
	required      bool
	weak          bool
	allowWildcard bool
	maxLen        int
	allowUnquoted bool
	errCfg        errorConfig
}

func resolveMatchOptions(opts []MatchOptions) (resolvedMatchOptions, error) {
	if len(opts) > 1 {
		return resolvedMatchOptions{}, fmt.Errorf("%w: at most one MatchOptions value may be provided", ErrInvalidOption)
	}
	cfg := resolvedMatchOptions{
		maxLen: DefaultMaxLength,
	}
	if len(opts) == 1 {
		o := opts[0]
		if o.MaxLength < 0 {
			return resolvedMatchOptions{}, fmt.Errorf("%w: max length must not be negative", ErrInvalidOption)
		}
		if o.MaxLength > 0 {
			cfg.maxLen = o.MaxLength
		}
		cfg.required = o.Required
		cfg.weak = o.Weak
		cfg.allowWildcard = o.AllowWildcard
		cfg.allowUnquoted = o.AllowUnquoted
		var err error
		cfg.errCfg, err = buildErrorConfig(o.ErrorDomain, o.Field)
		if err != nil {
			return resolvedMatchOptions{}, err
		}
	}
	return cfg, nil
}

// Match validates that provided matches current under RFC 7232 strong comparison
// (or weak comparison when [MatchOptions.Weak] is true).
//
// When provided is the zero [ETag], Match returns nil unless [MatchOptions.Required] is true,
// in which case it returns an [*aipstatus.Error] with [aipstatus.CodeInvalidArgument]
// wrapping [ErrMissingETag]. When provided is non-zero and does not match current
// (including when current is zero), Match returns an [*aipstatus.Error] with
// [aipstatus.CodeAborted] wrapping [ErrETagMismatch]. Invalid options or passing more than
// one [MatchOptions] return [ErrInvalidOption].
func Match(provided, current ETag, opts ...MatchOptions) error {
	cfg, err := resolveMatchOptions(opts)
	if err != nil {
		return err
	}
	return checkETagMatch(provided, current, cfg.required, cfg.weak, cfg.errCfg)
}

// MatchString parses provided and validates it against current.
//
// An empty provided string succeeds unless [MatchOptions.Required] is true (failing with
// [ErrMissingETag]). When [MatchOptions.AllowWildcard] is true, the literal string "*" is
// evaluated before [MatchOptions.AllowUnquoted] and matches any non-zero current [ETag].
// Syntax, UTF-8, and length errors return [aipstatus.CodeInvalidArgument]; mismatches return
// [aipstatus.CodeAborted] wrapping [ErrETagMismatch]. Invalid options or passing more than
// one [MatchOptions] return [ErrInvalidOption].
func MatchString(provided string, current ETag, opts ...MatchOptions) error {
	cfg, err := resolveMatchOptions(opts)
	if err != nil {
		return err
	}

	if provided == "" {
		if cfg.required {
			return cfg.errCfg.newError(ReasonMissingETag, ErrMissingETag, "ETag is required.", nil)
		}
		return nil
	}

	if cfg.allowWildcard && provided == "*" {
		if current.IsZero() {
			return cfg.errCfg.newCodeError(aipstatus.CodeAborted, ReasonETagMismatch, ErrETagMismatch, "ETag does not match current resource state.", nil)
		}
		return nil
	}

	parsed, err := parseETag(provided, cfg.maxLen, cfg.allowUnquoted, cfg.errCfg)
	if err != nil {
		return err
	}
	return checkETagMatch(parsed, current, cfg.required, cfg.weak, cfg.errCfg)
}

func checkETagMatch(provided, current ETag, required, weakComparison bool, errCfg errorConfig) error {
	if provided.IsZero() {
		if required {
			return errCfg.newError(ReasonMissingETag, ErrMissingETag, "ETag is required.", nil)
		}
		return nil
	}

	matched := provided.StrongEqual(current)
	if weakComparison {
		matched = provided.WeakEqual(current)
	}
	if !matched {
		return errCfg.newCodeError(aipstatus.CodeAborted, ReasonETagMismatch, ErrETagMismatch, "ETag does not match current resource state.", nil)
	}
	return nil
}

// EntityTagList is an immutable, validated RFC 7232 entity-tag list or wildcard ("*")
// as used in conditional request headers such as If-Match and If-None-Match.
//
// EntityTagList values are safe for concurrent read access. The zero value matches nothing.
type EntityTagList struct {
	wildcard bool
	tags     []ETag
}

type resolvedListOptions struct {
	maxListLen    int
	tagMaxLen     int
	maxTags       int
	allowUnquoted bool
	errCfg        errorConfig
}

func resolveListOptions(opts []ListOptions) (resolvedListOptions, error) {
	if len(opts) > 1 {
		return resolvedListOptions{}, fmt.Errorf("%w: at most one ListOptions value may be provided", ErrInvalidOption)
	}
	cfg := resolvedListOptions{
		maxListLen: DefaultMaxListLength,
		tagMaxLen:  DefaultMaxLength,
		maxTags:    DefaultMaxListTags,
	}
	if len(opts) == 0 {
		return cfg, nil
	}
	o := opts[0]
	if o.MaxLength < 0 {
		return resolvedListOptions{}, fmt.Errorf("%w: max length must not be negative", ErrInvalidOption)
	}
	if o.MaxLength > 0 {
		cfg.maxListLen = o.MaxLength
		cfg.tagMaxLen = o.MaxLength
	}
	if o.MaxTags < 0 {
		return resolvedListOptions{}, fmt.Errorf("%w: max list tags must not be negative", ErrInvalidOption)
	}
	if o.MaxTags > 0 {
		cfg.maxTags = o.MaxTags
	}
	cfg.allowUnquoted = o.AllowUnquoted
	var err error
	cfg.errCfg, err = buildErrorConfig(o.ErrorDomain, o.Field)
	if err != nil {
		return resolvedListOptions{}, err
	}
	return cfg, nil
}

// ParseEntityTagList parses a wildcard ("*") or comma-separated list of RFC 7232 entity
// tags while preserving commas inside quoted opaque tags and ignoring empty comma elements.
//
// Mixing "*" with entity tags or providing empty or comma-only input fails with
// [ErrInvalidETag]. Exceeding the byte limit or tag count limit fails with [ErrTooLong]
// or [ErrTooManyTags]. Invalid options or passing more than one [ListOptions] return
// [ErrInvalidOption].
func ParseEntityTagList(raw string, opts ...ListOptions) (EntityTagList, error) {
	cfg, err := resolveListOptions(opts)
	if err != nil {
		return EntityTagList{}, err
	}

	if len(raw) > cfg.maxListLen {
		return EntityTagList{}, cfg.errCfg.tooLongError(cfg.maxListLen)
	}
	if !utf8.ValidString(raw) {
		return EntityTagList{}, cfg.errCfg.invalidUTF8Error()
	}

	if trimOWS(raw) == "*" {
		return EntityTagList{wildcard: true}, nil
	}

	tags, err := scanEntityTagList(raw, cfg.tagMaxLen, cfg.maxTags, cfg.allowUnquoted, cfg.errCfg)
	if err != nil {
		return EntityTagList{}, err
	}
	if len(tags) == 0 {
		return EntityTagList{}, cfg.errCfg.newError(ReasonInvalidETag, ErrInvalidETag, "ETag list must contain at least one entity tag.", nil)
	}
	return EntityTagList{tags: tags}, nil
}

// MustParseEntityTagList calls [ParseEntityTagList] and panics with the returned error on failure.
func MustParseEntityTagList(raw string, opts ...ListOptions) EntityTagList {
	list, err := ParseEntityTagList(raw, opts...)
	if err != nil {
		panic(err)
	}
	return list
}

func scanEntityTagList(raw string, tagMaxLen, maxTags int, allowUnquoted bool, errCfg errorConfig) ([]ETag, error) {
	var tags []ETag
	i := 0
	for i < len(raw) {
		i = skipOWS(raw, i)
		if i >= len(raw) {
			break
		}
		if raw[i] == ',' {
			i++
			continue
		}

		elem, nextIdx, err := nextListElement(raw, i, errCfg)
		if err != nil {
			return nil, err
		}
		i = nextIdx

		if elem == "*" {
			return nil, errCfg.newError(ReasonInvalidETag, ErrInvalidETag, "Wildcard cannot be combined with entity tags.", nil)
		}
		if len(tags) >= maxTags {
			return nil, errCfg.newError(
				ReasonTooManyTags,
				ErrTooManyTags,
				fmt.Sprintf("ETag list exceeds maximum of %d tags.", maxTags),
				map[string]string{"max_tags": strconv.Itoa(maxTags)},
			)
		}

		tag, err := parseETag(elem, tagMaxLen, allowUnquoted, errCfg)
		if err != nil {
			return nil, err
		}
		tags = append(tags, tag)
	}
	return tags, nil
}

func nextListElement(raw string, start int, errCfg errorConfig) (string, int, error) {
	quoteIdx := -1
	if raw[start] == '"' {
		quoteIdx = start
	} else if start+2 < len(raw) && raw[start] == 'W' && raw[start+1] == '/' && raw[start+2] == '"' {
		quoteIdx = start + 2
	}

	if quoteIdx >= 0 {
		closeOffset := strings.IndexByte(raw[quoteIdx+1:], '"')
		if closeOffset < 0 {
			return "", 0, errCfg.newError(ReasonInvalidETag, ErrInvalidETag, "ETag is missing closing quote.", nil)
		}
		end := quoteIdx + 1 + closeOffset + 1
		next := skipOWS(raw, end)
		if next < len(raw) {
			if raw[next] != ',' {
				return "", 0, errCfg.newError(ReasonInvalidETag, ErrInvalidETag, "Unexpected character after entity tag.", nil)
			}
			next++
		}
		return raw[start:end], next, nil
	}

	end := start
	for end < len(raw) && raw[end] != ',' {
		end++
	}
	next := end
	if next < len(raw) {
		next++
	}
	return trimTrailingOWS(raw[start:end]), next, nil
}

func skipOWS(s string, i int) int {
	for i < len(s) && (s[i] == ' ' || s[i] == '\t') {
		i++
	}
	return i
}

func trimTrailingOWS(s string) string {
	end := len(s)
	for end > 0 && (s[end-1] == ' ' || s[end-1] == '\t') {
		end--
	}
	return s[:end]
}

func trimOWS(s string) string {
	return trimTrailingOWS(s[skipOWS(s, 0):])
}

// IsZero reports whether l is the zero (empty, non-wildcard) [EntityTagList].
func (l EntityTagList) IsZero() bool {
	return !l.wildcard && len(l.tags) == 0
}

// IsWildcard reports whether l represents the "*" wildcard.
func (l EntityTagList) IsWildcard() bool {
	return l.wildcard
}

// Len returns the number of explicit [ETag] entries in l (0 for a zero or wildcard list).
func (l EntityTagList) Len() int {
	return len(l.tags)
}

// Tag returns the [ETag] at index and true, or the zero [ETag] and false if index is out of range.
func (l EntityTagList) Tag(index int) (ETag, bool) {
	if index < 0 || index >= len(l.tags) {
		return ETag{}, false
	}
	return l.tags[index], true
}

// Tags returns an iterator yielding each explicit [ETag] in l in order.
func (l EntityTagList) Tags() iter.Seq[ETag] {
	return func(yield func(ETag) bool) {
		for _, tag := range l.tags {
			if !yield(tag) {
				return
			}
		}
	}
}

// MatchesStrong reports whether l matches current under RFC 7232 strong comparison.
// A zero current [ETag] never matches, even when l is a wildcard.
func (l EntityTagList) MatchesStrong(current ETag) bool {
	if current.IsZero() {
		return false
	}
	if l.wildcard {
		return true
	}
	for _, tag := range l.tags {
		if tag.StrongEqual(current) {
			return true
		}
	}
	return false
}

// MatchesWeak reports whether l matches current under RFC 7232 weak comparison.
// A zero current [ETag] never matches, even when l is a wildcard.
func (l EntityTagList) MatchesWeak(current ETag) bool {
	if current.IsZero() {
		return false
	}
	if l.wildcard {
		return true
	}
	for _, tag := range l.tags {
		if tag.WeakEqual(current) {
			return true
		}
	}
	return false
}

// String returns the canonical wire representation of l ("*" for wildcard, comma-separated
// canonical entity tags for non-empty lists, or "" for the zero value).
func (l EntityTagList) String() string {
	if l.wildcard {
		return "*"
	}
	if len(l.tags) == 0 {
		return ""
	}
	if len(l.tags) == 1 {
		return l.tags[0].String()
	}
	var b strings.Builder
	for i, tag := range l.tags {
		if i > 0 {
			b.WriteString(", ")
		}
		b.WriteString(tag.String())
	}
	return b.String()
}

// Equal reports whether l and other have the same wildcard state and identical [ETag] elements.
func (l EntityTagList) Equal(other EntityTagList) bool {
	return l.wildcard == other.wildcard && slices.Equal(l.tags, other.tags)
}
