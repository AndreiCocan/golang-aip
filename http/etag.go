package aiphttp

import (
	"fmt"
	"net/http"
	"strings"

	"github.com/AndreiCocan/golang-aip/aipstatus"
	"github.com/AndreiCocan/golang-aip/etag"
)

// ETagHeaderOptions configures [ParseETagHeader].
// The zero value uses [DefaultErrorDomain] and default [etag.ParseOptions].
type ETagHeaderOptions struct {
	// ErrorDomain overrides [DefaultErrorDomain] on structured errors when non-empty.
	// Must consist of printable non-whitespace ASCII characters (0x21..0x7E).
	ErrorDomain string
	// ParseOptions forwards [etag.ParseOptions] to [etag.Parse].
	// Empty ErrorDomain and Field values default to the configured domain and [HeaderETag].
	ParseOptions etag.ParseOptions
}

// ConditionalOptions configures [ParseIfMatch] and [ParseIfNoneMatch].
// The zero value uses [DefaultErrorDomain] and default [etag.ListOptions].
type ConditionalOptions struct {
	// ErrorDomain overrides [DefaultErrorDomain] on structured errors when non-empty.
	// Must consist of printable non-whitespace ASCII characters (0x21..0x7E).
	ErrorDomain string
	// ListOptions forwards [etag.ListOptions] to [etag.ParseEntityTagList].
	// Empty ErrorDomain and Field values default to the configured domain and header name.
	ListOptions etag.ListOptions
}

// IfMatchOptions configures [CheckIfMatch].
// The zero value treats absent headers as matching, uses RFC 7232 strong comparison,
// and uses [DefaultErrorDomain] with default [etag.ListOptions].
type IfMatchOptions struct {
	// ErrorDomain overrides [DefaultErrorDomain] on structured errors when non-empty.
	// Must consist of printable non-whitespace ASCII characters (0x21..0x7E).
	ErrorDomain string
	// ListOptions forwards [etag.ListOptions] to [etag.ParseEntityTagList].
	// Empty ErrorDomain and Field values default to the configured domain and [HeaderIfMatch].
	ListOptions etag.ListOptions
	// Required causes an absent If-Match header to fail with [etag.ErrMissingETag].
	Required bool
	// WeakComparison switches comparison from RFC 7232 strong comparison to weak comparison.
	WeakComparison bool
}

// IfNoneMatchOptions configures [CheckIfNoneMatch].
// The zero value uses RFC 7232 weak comparison and [DefaultErrorDomain] with
// default [etag.ListOptions].
type IfNoneMatchOptions struct {
	// ErrorDomain overrides [DefaultErrorDomain] on structured errors when non-empty.
	// Must consist of printable non-whitespace ASCII characters (0x21..0x7E).
	ErrorDomain string
	// ListOptions forwards [etag.ListOptions] to [etag.ParseEntityTagList].
	// Empty ErrorDomain and Field values default to the configured domain and [HeaderIfNoneMatch].
	ListOptions etag.ListOptions
	// StrongComparison switches comparison from RFC 7232 weak comparison to strong comparison.
	StrongComparison bool
}

type conditionalConfig struct {
	errCfg           errorConfig
	listOpts         etag.ListOptions
	required         bool
	weakComparison   bool
	strongComparison bool
}

func validateETagParseOptions(opts etag.ParseOptions) error {
	if opts == (etag.ParseOptions{}) {
		return nil
	}
	if _, err := etag.ParseOptional("", opts); err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidOption, err)
	}
	return nil
}

func validateETagListOptions(opts etag.ListOptions) error {
	if opts == (etag.ListOptions{}) {
		return nil
	}
	if _, err := etag.ParseEntityTagList("*", opts); err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidOption, err)
	}
	return nil
}

func buildConditionalConfig(opts []ConditionalOptions) (conditionalConfig, error) {
	opt, err := singleOption(opts)
	if err != nil {
		return conditionalConfig{}, err
	}
	var cfg conditionalConfig
	if err := applyDomainOption(&cfg.errCfg, opt.ErrorDomain); err != nil {
		return conditionalConfig{}, err
	}
	if err := validateETagListOptions(opt.ListOptions); err != nil {
		return conditionalConfig{}, err
	}
	cfg.listOpts = opt.ListOptions
	return cfg, nil
}

func buildIfMatchConfig(opts []IfMatchOptions) (conditionalConfig, error) {
	opt, err := singleOption(opts)
	if err != nil {
		return conditionalConfig{}, err
	}
	var cfg conditionalConfig
	if err := applyDomainOption(&cfg.errCfg, opt.ErrorDomain); err != nil {
		return conditionalConfig{}, err
	}
	if err := validateETagListOptions(opt.ListOptions); err != nil {
		return conditionalConfig{}, err
	}
	cfg.listOpts = opt.ListOptions
	cfg.required = opt.Required
	cfg.weakComparison = opt.WeakComparison
	return cfg, nil
}

func buildIfNoneMatchConfig(opts []IfNoneMatchOptions) (conditionalConfig, error) {
	opt, err := singleOption(opts)
	if err != nil {
		return conditionalConfig{}, err
	}
	var cfg conditionalConfig
	if err := applyDomainOption(&cfg.errCfg, opt.ErrorDomain); err != nil {
		return conditionalConfig{}, err
	}
	if err := validateETagListOptions(opt.ListOptions); err != nil {
		return conditionalConfig{}, err
	}
	cfg.listOpts = opt.ListOptions
	cfg.strongComparison = opt.StrongComparison
	return cfg, nil
}

// WriteETag sets the HTTP ETag header on w to tag's canonical wire representation.
// It is a no-op if w is nil or tag is the zero [etag.ETag].
func WriteETag(w http.ResponseWriter, tag etag.ETag) {
	if w == nil || tag.IsZero() {
		return
	}
	w.Header().Set(HeaderETag, tag.String())
}

// WriteNotModified sets the HTTP ETag header on w (when tag is non-zero) and writes
// HTTP 304 Not Modified without a response body. It is a no-op if w is nil.
func WriteNotModified(w http.ResponseWriter, tag etag.ETag) {
	if w == nil {
		return
	}
	if !tag.IsZero() {
		w.Header().Set(HeaderETag, tag.String())
	}
	w.WriteHeader(http.StatusNotModified)
}

// ParseETagHeader parses the single HTTP ETag header from h into a validated [etag.ETag].
// It returns the zero [etag.ETag] and nil when h is nil or contains no ETag header.
//
// Invalid options or passing more than one [ETagHeaderOptions] value fail eagerly
// with [ErrInvalidOption]. Multiple ETag header lines return an [*aipstatus.Error]
// wrapping [ErrMultipleETagHeaders], and malformed tags return the validation error
// from [etag.Parse].
func ParseETagHeader(h http.Header, opts ...ETagHeaderOptions) (etag.ETag, error) {
	opt, err := singleOption(opts)
	if err != nil {
		return etag.ETag{}, err
	}
	var errCfg errorConfig
	if err := applyDomainOption(&errCfg, opt.ErrorDomain); err != nil {
		return etag.ETag{}, err
	}
	if err := validateETagParseOptions(opt.ParseOptions); err != nil {
		return etag.ETag{}, err
	}
	if h == nil {
		return etag.ETag{}, nil
	}
	vals := h.Values(HeaderETag)
	if len(vals) == 0 {
		return etag.ETag{}, nil
	}
	if len(vals) > 1 {
		return etag.ETag{}, errCfg.newFieldError(
			HeaderETag,
			ReasonMultipleETagHeaders,
			ErrMultipleETagHeaders,
			"Multiple ETag headers are not allowed.",
			nil,
		)
	}
	parseOpts := opt.ParseOptions
	if parseOpts.ErrorDomain == "" {
		parseOpts.ErrorDomain = errCfg.effectiveDomain()
	}
	if parseOpts.Field == "" {
		parseOpts.Field = HeaderETag
	}
	return etag.Parse(trimOWS(vals[0]), parseOpts)
}

// ParseIfMatch parses the HTTP If-Match header(s) from r into an [etag.EntityTagList].
// Multiple If-Match header fields are joined with commas per RFC 9110.
// It returns the zero [etag.EntityTagList] and nil when no If-Match header is present,
// or [ErrInvalidOption] if r is nil, any option is invalid, or more than one
// [ConditionalOptions] value is supplied.
func ParseIfMatch(r *http.Request, opts ...ConditionalOptions) (etag.EntityTagList, error) {
	if r == nil {
		return etag.EntityTagList{}, fmt.Errorf("%w: request must not be nil", ErrInvalidOption)
	}
	cfg, err := buildConditionalConfig(opts)
	if err != nil {
		return etag.EntityTagList{}, err
	}
	return parseConditionalHeader(r, HeaderIfMatch, cfg)
}

// ParseIfNoneMatch parses the HTTP If-None-Match header(s) from r into an [etag.EntityTagList].
// Multiple If-None-Match header fields are joined with commas per RFC 9110.
// It returns the zero [etag.EntityTagList] and nil when no If-None-Match header is present,
// or [ErrInvalidOption] if r is nil, any option is invalid, or more than one
// [ConditionalOptions] value is supplied.
func ParseIfNoneMatch(r *http.Request, opts ...ConditionalOptions) (etag.EntityTagList, error) {
	if r == nil {
		return etag.EntityTagList{}, fmt.Errorf("%w: request must not be nil", ErrInvalidOption)
	}
	cfg, err := buildConditionalConfig(opts)
	if err != nil {
		return etag.EntityTagList{}, err
	}
	return parseConditionalHeader(r, HeaderIfNoneMatch, cfg)
}

func parseConditionalHeader(r *http.Request, headerName string, cfg conditionalConfig) (etag.EntityTagList, error) {
	vals := r.Header.Values(headerName)
	if len(vals) == 0 {
		return etag.EntityTagList{}, nil
	}
	raw := strings.Join(vals, ", ")
	listOpts := cfg.listOpts
	if listOpts.ErrorDomain == "" {
		listOpts.ErrorDomain = cfg.errCfg.effectiveDomain()
	}
	if listOpts.Field == "" {
		listOpts.Field = headerName
	}
	return etag.ParseEntityTagList(raw, listOpts)
}

// CheckIfMatch evaluates the HTTP If-Match header on r against current using RFC 7232
// strong comparison (or weak comparison when [IfMatchOptions.WeakComparison] is true).
//
// When If-Match is absent, CheckIfMatch succeeds unless [IfMatchOptions.Required] is true,
// in which case it returns an [*aipstatus.Error] with [aipstatus.CodeInvalidArgument]
// wrapping [etag.ErrMissingETag]. When If-Match is present and does not match current,
// it returns an [*aipstatus.Error] with [aipstatus.CodeAborted] wrapping
// [etag.ErrETagMismatch]. Passing a nil r, invalid options, or more than one
// [IfMatchOptions] value returns [ErrInvalidOption].
func CheckIfMatch(r *http.Request, current etag.ETag, opts ...IfMatchOptions) error {
	if r == nil {
		return fmt.Errorf("%w: request must not be nil", ErrInvalidOption)
	}
	cfg, err := buildIfMatchConfig(opts)
	if err != nil {
		return err
	}
	list, err := parseConditionalHeader(r, HeaderIfMatch, cfg)
	if err != nil {
		return err
	}
	if list.IsZero() {
		if cfg.required {
			return cfg.errCfg.newFieldError(
				HeaderIfMatch,
				etag.ReasonMissingETag,
				etag.ErrMissingETag,
				"If-Match header is required.",
				nil,
			)
		}
		return nil
	}

	matched := list.MatchesStrong(current)
	if cfg.weakComparison {
		matched = list.MatchesWeak(current)
	}
	if !matched {
		return aipstatus.MustNew(
			aipstatus.CodeAborted,
			"If-Match header does not match current resource ETag.",
			aipstatus.ErrorInfo{
				Reason: etag.ReasonETagMismatch,
				Domain: cfg.errCfg.effectiveDomain(),
			},
			aipstatus.Options{
				Cause: etag.ErrETagMismatch,
				Details: []aipstatus.Detail{
					aipstatus.BadRequest{
						FieldViolations: []aipstatus.FieldViolation{
							{
								Field:       HeaderIfMatch,
								Description: "If-Match header does not match current resource ETag.",
								Reason:      etag.ReasonETagMismatch,
							},
						},
					},
				},
			},
		)
	}
	return nil
}

// CheckIfNoneMatch evaluates the HTTP If-None-Match header on r against current using
// RFC 7232 weak comparison (or strong comparison when [IfNoneMatchOptions.StrongComparison]
// is true).
//
// It returns (true, nil) when the header matches current (for example, signaling HTTP 304
// Not Modified on GET/HEAD or an existing-resource conflict on mutations), (false, nil)
// when the header is absent or does not match, [ErrInvalidOption] if r is nil, any option
// is invalid, or more than one [IfNoneMatchOptions] value is supplied, or a structured
// error if the header syntax is malformed.
func CheckIfNoneMatch(r *http.Request, current etag.ETag, opts ...IfNoneMatchOptions) (bool, error) {
	if r == nil {
		return false, fmt.Errorf("%w: request must not be nil", ErrInvalidOption)
	}
	cfg, err := buildIfNoneMatchConfig(opts)
	if err != nil {
		return false, err
	}
	list, err := parseConditionalHeader(r, HeaderIfNoneMatch, cfg)
	if err != nil {
		return false, err
	}
	if list.IsZero() {
		return false, nil
	}
	if cfg.strongComparison {
		return list.MatchesStrong(current), nil
	}
	return list.MatchesWeak(current), nil
}

func trimOWS(s string) string {
	start := 0
	for start < len(s) && (s[start] == ' ' || s[start] == '\t') {
		start++
	}
	end := len(s)
	for end > start && (s[end-1] == ' ' || s[end-1] == '\t') {
		end--
	}
	return s[start:end]
}
