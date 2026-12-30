package aiphttp

import (
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/AndreiCocan/golang-aip/aipstatus"
	"github.com/AndreiCocan/golang-aip/fields"
	"github.com/AndreiCocan/golang-aip/pagination"
)

// QueryOptions configures [ParseQuery], [ParseRawQuery], [ParseListQuery],
// [ParseGetQuery], [ParseCreateQuery], [ParseUpdateQuery], and [ParseDeleteQuery].
// The zero value enforces [DefaultMaxQueryLength], accepts both camelCase and
// snake_case aliases, ignores unknown parameters, leaves legacy read_mask and
// validate_only parsing disabled, and uses [DefaultErrorDomain].
type QueryOptions struct {
	// ErrorDomain overrides [DefaultErrorDomain] on structured errors when non-empty.
	// Must consist of printable non-whitespace ASCII characters (0x21..0x7E).
	ErrorDomain string
	// MaxLength overrides [DefaultMaxQueryLength] when positive.
	// Negative values fail with [ErrInvalidOption].
	MaxLength int
	// DisableSnakeCase disables snake_case fallback matching in [Query] lookups,
	// accepting only camelCase parameter names.
	DisableSnakeCase bool
	// AllowLegacyReadMask enables parsing readMask/read_mask query parameters in
	// [ParseListQuery] and [ParseGetQuery].
	AllowLegacyReadMask bool
	// RejectUnknownParams causes standard method query parsers to fail with
	// [ErrUnknownQueryParam] when any parameter is neither consumed nor in AllowedParams.
	RejectUnknownParams bool
	// AllowedParams registers additional query parameter names that [Query.Unknown]
	// and [Query.CheckUnknown] treat as known. Invalid names fail with [ErrInvalidOption].
	// Entries are copied during parsing so later caller mutations have no effect.
	AllowedParams []string
	// AllowValidateOnly enables parsing validateOnly/validate_only query parameters
	// in [ParseCreateQuery], [ParseUpdateQuery], and [ParseDeleteQuery].
	AllowValidateOnly bool
	// MaskParseOptions forwards [fields.ParseOptions] to [fields.Parse] when parsing
	// field mask query parameters. Empty ErrorDomain and Field values default to the
	// configured domain and parameter name.
	MaskParseOptions fields.ParseOptions
}

type queryConfig struct {
	errCfg           errorConfig
	maxLen           int
	withoutSnakeCase bool
	legacyReadMask   bool
	rejectUnknown    bool
	validateOnly     bool
	allowedParams    map[string]struct{}
	maskParseOpts    fields.ParseOptions
}

func buildQueryConfig(opts []QueryOptions) (queryConfig, error) {
	opt, err := singleOption(opts)
	if err != nil {
		return queryConfig{}, err
	}
	cfg := queryConfig{
		maxLen:           DefaultMaxQueryLength,
		withoutSnakeCase: opt.DisableSnakeCase,
		legacyReadMask:   opt.AllowLegacyReadMask,
		rejectUnknown:    opt.RejectUnknownParams,
		validateOnly:     opt.AllowValidateOnly,
	}
	if err := applyDomainOption(&cfg.errCfg, opt.ErrorDomain); err != nil {
		return queryConfig{}, err
	}
	if opt.MaxLength < 0 {
		return queryConfig{}, fmt.Errorf("%w: max query length must not be negative", ErrInvalidOption)
	}
	if opt.MaxLength > 0 {
		cfg.maxLen = opt.MaxLength
	}
	if len(opt.AllowedParams) > 0 {
		cfg.allowedParams = make(map[string]struct{}, len(opt.AllowedParams))
		for _, name := range opt.AllowedParams {
			if !isValidQueryParamName(name) {
				return queryConfig{}, fmt.Errorf("%w: invalid allowed query parameter name %q", ErrInvalidOption, name)
			}
			cfg.allowedParams[name] = struct{}{}
		}
	}
	if err := validateFieldMaskParseOptions(opt.MaskParseOptions); err != nil {
		return queryConfig{}, err
	}
	cfg.maskParseOpts = opt.MaskParseOptions
	return cfg, nil
}

// Query holds validated URL query parameters and tracks consumed names so callers
// can detect unrecognized parameters via [Query.Unknown] and [Query.CheckUnknown].
//
// All methods are safe to call on a nil or zero-value receiver, returning zero values.
// Query is not safe for concurrent mutation across goroutines.
type Query struct {
	params   map[string]string
	consumed map[string]struct{}
	cfg      queryConfig
}

// ParseQuery validates and parses the URL query string of r into a [*Query].
// It returns [ErrInvalidOption] if r is nil, any option is invalid, or more than
// one [QueryOptions] value is supplied, or an [*aipstatus.Error] wrapping
// [ErrInvalidQuery], [ErrInvalidUTF8], or [ErrDuplicateQueryParam] on malformed input.
func ParseQuery(r *http.Request, opts ...QueryOptions) (*Query, error) {
	if r == nil {
		return nil, fmt.Errorf("%w: request must not be nil", ErrInvalidOption)
	}
	raw := ""
	if r.URL != nil {
		raw = r.URL.RawQuery
	}
	return ParseRawQuery(raw, opts...)
}

// ParseRawQuery validates and parses a raw URL query string into a [*Query].
// It enforces length limits, valid UTF-8 before and after percent-decoding,
// rejects semicolons and empty parameter names, and rejects duplicate keys.
// Invalid options or passing more than one [QueryOptions] value return [ErrInvalidOption].
func ParseRawQuery(rawQuery string, opts ...QueryOptions) (*Query, error) {
	cfg, err := buildQueryConfig(opts)
	if err != nil {
		return nil, err
	}
	if rawQuery == "" {
		return &Query{cfg: cfg}, nil
	}
	if len(rawQuery) > cfg.maxLen {
		return nil, cfg.errCfg.newFieldError(
			"",
			ReasonQueryTooLong,
			ErrInvalidQuery,
			fmt.Sprintf("Query string exceeds maximum length of %d bytes.", cfg.maxLen),
			map[string]string{"max_length": strconv.Itoa(cfg.maxLen)},
		)
	}
	if !utf8.ValidString(rawQuery) {
		return nil, cfg.errCfg.newFieldError(
			"",
			ReasonInvalidUTF8,
			ErrInvalidUTF8,
			"Query string must be valid UTF-8.",
			nil,
		)
	}

	params := make(map[string]string)
	rem := rawQuery
	for rem != "" {
		var part string
		part, rem, _ = strings.Cut(rem, "&")
		if part == "" {
			continue
		}
		if strings.ContainsRune(part, ';') {
			return nil, cfg.errCfg.newFieldError(
				"",
				ReasonInvalidQuery,
				ErrInvalidQuery,
				"Query string must not contain semicolons.",
				nil,
			)
		}
		rawKey, rawVal, _ := strings.Cut(part, "=")
		key, err := fastQueryUnescape(rawKey)
		if err != nil {
			return nil, cfg.errCfg.newFieldError(
				"",
				ReasonInvalidQuery,
				ErrInvalidQuery,
				"Query string contains invalid percent-encoding.",
				nil,
			)
		}
		if key == "" {
			return nil, cfg.errCfg.newFieldError(
				"",
				ReasonInvalidQuery,
				ErrInvalidQuery,
				"Query string contains an empty parameter name.",
				nil,
			)
		}
		if !utf8.ValidString(key) {
			return nil, cfg.errCfg.newFieldError(
				"",
				ReasonInvalidUTF8,
				ErrInvalidUTF8,
				"Query parameter name must be valid UTF-8.",
				nil,
			)
		}
		if _, dup := params[key]; dup {
			return nil, cfg.errCfg.newFieldError(
				key,
				ReasonDuplicateQueryParam,
				ErrDuplicateQueryParam,
				fmt.Sprintf("Duplicate query parameter %q.", key),
				map[string]string{"param": key},
			)
		}
		val, err := fastQueryUnescape(rawVal)
		if err != nil {
			return nil, cfg.errCfg.newFieldError(
				key,
				ReasonInvalidQuery,
				ErrInvalidQuery,
				fmt.Sprintf("Query parameter %q contains invalid percent-encoding.", key),
				map[string]string{"param": key},
			)
		}
		if !utf8.ValidString(val) {
			return nil, cfg.errCfg.newFieldError(
				key,
				ReasonInvalidUTF8,
				ErrInvalidUTF8,
				fmt.Sprintf("Query parameter %q must be valid UTF-8.", key),
				map[string]string{"param": key},
			)
		}
		params[key] = val
	}

	if len(params) == 0 {
		return &Query{cfg: cfg}, nil
	}
	return &Query{
		params:   params,
		consumed: make(map[string]struct{}),
		cfg:      cfg,
	}, nil
}

func (q *Query) lookup(camel, snake string) (val, key string, ok bool, err error) {
	if q == nil || len(q.params) == 0 {
		return "", "", false, nil
	}
	if camel != "" {
		q.consumed[camel] = struct{}{}
	}
	allowSnake := !q.cfg.withoutSnakeCase && snake != "" && snake != camel
	if allowSnake {
		q.consumed[snake] = struct{}{}
	}

	vCamel, hasCamel := q.params[camel]
	var vSnake string
	var hasSnake bool
	if allowSnake {
		vSnake, hasSnake = q.params[snake]
	}

	if hasCamel && hasSnake {
		return "", "", false, q.cfg.errCfg.newFieldError(
			camel,
			ReasonDuplicateQueryParam,
			ErrDuplicateQueryParam,
			fmt.Sprintf("Query parameter %q was provided using both camelCase and snake_case aliases.", camel),
			map[string]string{"param": camel},
		)
	}
	if hasCamel {
		return vCamel, camel, true, nil
	}
	if hasSnake {
		return vSnake, snake, true, nil
	}
	return "", "", false, nil
}

// String reads a string query parameter by its camelCase name (and optional snake_case
// alias unless [QueryOptions.DisableSnakeCase] is true), marking both names as consumed.
// Supplying both aliases returns an [*aipstatus.Error] wrapping [ErrDuplicateQueryParam].
func (q *Query) String(camel, snake string) (string, bool, error) {
	val, _, ok, err := q.lookup(camel, snake)
	if err != nil || !ok {
		return "", false, err
	}
	return val, true, nil
}

// Int32 reads and parses a base-10 32-bit signed integer query parameter, marking
// its name(s) as consumed. Malformed or out-of-range values return an [*aipstatus.Error]
// wrapping [ErrInvalidQueryParam].
func (q *Query) Int32(camel, snake string) (int32, bool, error) {
	val, key, ok, err := q.lookup(camel, snake)
	if err != nil || !ok {
		return 0, false, err
	}
	n, parseErr := strconv.ParseInt(val, 10, 32)
	if parseErr != nil {
		return 0, false, q.cfg.errCfg.newFieldError(
			key,
			ReasonInvalidQueryParam,
			ErrInvalidQueryParam,
			fmt.Sprintf("Query parameter %q must be a valid 32-bit integer.", key),
			map[string]string{"param": key},
		)
	}
	return int32(n), true, nil
}

// Int64 reads and parses a base-10 64-bit signed integer query parameter, marking
// its name(s) as consumed. Malformed or out-of-range values return an [*aipstatus.Error]
// wrapping [ErrInvalidQueryParam].
func (q *Query) Int64(camel, snake string) (int64, bool, error) {
	val, key, ok, err := q.lookup(camel, snake)
	if err != nil || !ok {
		return 0, false, err
	}
	n, parseErr := strconv.ParseInt(val, 10, 64)
	if parseErr != nil {
		return 0, false, q.cfg.errCfg.newFieldError(
			key,
			ReasonInvalidQueryParam,
			ErrInvalidQueryParam,
			fmt.Sprintf("Query parameter %q must be a valid 64-bit integer.", key),
			map[string]string{"param": key},
		)
	}
	return n, true, nil
}

// Bool reads and parses a canonical boolean query parameter ("true" or "false"),
// marking its name(s) as consumed. Any other value returns an [*aipstatus.Error]
// wrapping [ErrInvalidQueryParam].
func (q *Query) Bool(camel, snake string) (bool, bool, error) {
	val, key, ok, err := q.lookup(camel, snake)
	if err != nil || !ok {
		return false, false, err
	}
	switch val {
	case "true":
		return true, true, nil
	case "false":
		return false, true, nil
	default:
		return false, false, q.cfg.errCfg.newFieldError(
			key,
			ReasonInvalidQueryParam,
			ErrInvalidQueryParam,
			fmt.Sprintf("Query parameter %q must be \"true\" or \"false\".", key),
			map[string]string{"param": key},
		)
	}
}

// Mask reads and parses a [fields.Mask] query parameter, distinguishing an absent
// parameter ([fields.Omitted], false) from an explicitly empty parameter ([fields.Empty], true).
func (q *Query) Mask(camel, snake string) (fields.Mask, bool, error) {
	val, key, ok, err := q.lookup(camel, snake)
	if err != nil || !ok {
		return fields.Omitted(), false, err
	}
	parseOpts := q.cfg.maskParseOpts
	if parseOpts.ErrorDomain == "" {
		parseOpts.ErrorDomain = q.cfg.errCfg.effectiveDomain()
	}
	if parseOpts.Field == "" {
		parseOpts.Field = key
	}
	mask, err := fields.Parse(val, parseOpts)
	if err != nil {
		return fields.Omitted(), false, err
	}
	return mask, true, nil
}

// Unknown returns a sorted slice of query parameter names that have neither been
// consumed by a typed accessor nor registered in [QueryOptions.AllowedParams],
// or nil if none remain.
func (q *Query) Unknown() []string {
	if q == nil || len(q.params) == 0 {
		return nil
	}
	var unknown []string
	for k := range q.params {
		if _, ok := q.consumed[k]; ok {
			continue
		}
		if _, ok := q.cfg.allowedParams[k]; ok {
			continue
		}
		unknown = append(unknown, k)
	}
	slices.Sort(unknown)
	return unknown
}

// CheckUnknown returns nil if no unknown query parameters remain, or an [*aipstatus.Error]
// with [aipstatus.CodeInvalidArgument] wrapping [ErrUnknownQueryParam] and an
// [aipstatus.BadRequest] detail listing every unknown parameter name.
func (q *Query) CheckUnknown() error {
	unknown := q.Unknown()
	if len(unknown) == 0 {
		return nil
	}
	violations := make([]aipstatus.FieldViolation, len(unknown))
	for i, name := range unknown {
		violations[i] = aipstatus.FieldViolation{
			Field:       name,
			Description: fmt.Sprintf("Unknown query parameter %q.", name),
			Reason:      ReasonUnknownQueryParam,
		}
	}
	return aipstatus.MustNew(
		aipstatus.CodeInvalidArgument,
		fmt.Sprintf("Unknown query parameter %q.", unknown[0]),
		aipstatus.ErrorInfo{
			Reason:   ReasonUnknownQueryParam,
			Domain:   q.cfg.errCfg.effectiveDomain(),
			Metadata: map[string]string{"param": unknown[0]},
		},
		aipstatus.Options{
			Cause:   ErrUnknownQueryParam,
			Details: []aipstatus.Detail{aipstatus.BadRequest{FieldViolations: violations}},
		},
	)
}

// ListQuery holds standard query parameters parsed from an HTTP list request.
type ListQuery struct {
	PageSize    int32
	PageToken   string
	Skip        int32
	Filter      string
	OrderBy     string
	ShowDeleted bool
	View        string
	ReadMask    fields.Mask
}

// PaginationRequest converts q's pagination fields into a [pagination.Request].
func (q ListQuery) PaginationRequest() pagination.Request {
	return pagination.Request{
		PageSize:  q.PageSize,
		PageToken: q.PageToken,
		Skip:      q.Skip,
	}
}

// GetQuery holds standard query parameters parsed from an HTTP get request.
type GetQuery struct {
	View     string
	ReadMask fields.Mask
}

// CreateQuery holds standard query parameters parsed from an HTTP create request.
type CreateQuery struct {
	ResourceID   string
	RequestID    string
	ValidateOnly bool
}

// UpdateQuery holds standard query parameters parsed from an HTTP update request.
type UpdateQuery struct {
	UpdateMask   fields.Mask
	AllowMissing bool
	RequestID    string
	ValidateOnly bool
}

// DeleteQuery holds standard query parameters parsed from an HTTP delete request.
type DeleteQuery struct {
	ETag         string
	Force        bool
	AllowMissing bool
	RequestID    string
	ValidateOnly bool
}

// ParseListQuery parses standard list query parameters from r.
// ReadMask is populated only when [QueryOptions.AllowLegacyReadMask] is true.
func ParseListQuery(r *http.Request, opts ...QueryOptions) (ListQuery, error) {
	q, err := ParseQuery(r, opts...)
	if err != nil {
		return ListQuery{}, err
	}
	var out ListQuery
	if out.PageSize, _, err = q.Int32("pageSize", "page_size"); err != nil {
		return ListQuery{}, err
	}
	if out.PageToken, _, err = q.String("pageToken", "page_token"); err != nil {
		return ListQuery{}, err
	}
	if out.Skip, _, err = q.Int32("skip", "skip"); err != nil {
		return ListQuery{}, err
	}
	if out.Filter, _, err = q.String("filter", "filter"); err != nil {
		return ListQuery{}, err
	}
	if out.OrderBy, _, err = q.String("orderBy", "order_by"); err != nil {
		return ListQuery{}, err
	}
	if out.ShowDeleted, _, err = q.Bool("showDeleted", "show_deleted"); err != nil {
		return ListQuery{}, err
	}
	if out.View, _, err = q.String("view", "view"); err != nil {
		return ListQuery{}, err
	}
	if q.cfg.legacyReadMask {
		if out.ReadMask, _, err = q.Mask("readMask", "read_mask"); err != nil {
			return ListQuery{}, err
		}
	}
	if q.cfg.rejectUnknown {
		if err := q.CheckUnknown(); err != nil {
			return ListQuery{}, err
		}
	}
	return out, nil
}

// ParseGetQuery parses standard get query parameters from r.
// ReadMask is populated only when [QueryOptions.AllowLegacyReadMask] is true.
func ParseGetQuery(r *http.Request, opts ...QueryOptions) (GetQuery, error) {
	q, err := ParseQuery(r, opts...)
	if err != nil {
		return GetQuery{}, err
	}
	var out GetQuery
	if out.View, _, err = q.String("view", "view"); err != nil {
		return GetQuery{}, err
	}
	if q.cfg.legacyReadMask {
		if out.ReadMask, _, err = q.Mask("readMask", "read_mask"); err != nil {
			return GetQuery{}, err
		}
	}
	if q.cfg.rejectUnknown {
		if err := q.CheckUnknown(); err != nil {
			return GetQuery{}, err
		}
	}
	return out, nil
}

// ParseCreateQuery parses standard create query parameters from r.
// When idParam is non-empty (in either camelCase or snake_case, such as "book_id"
// or "bookId"), the matching resource ID query parameter is populated into ResourceID.
// ValidateOnly is populated only when [QueryOptions.AllowValidateOnly] is true.
func ParseCreateQuery(r *http.Request, idParam string, opts ...QueryOptions) (CreateQuery, error) {
	var camelID, snakeID string
	if idParam != "" {
		var ok bool
		camelID, snakeID, ok = normalizeParamPair(idParam)
		if !ok {
			return CreateQuery{}, fmt.Errorf("%w: invalid resource ID parameter name %q", ErrInvalidOption, idParam)
		}
	}
	q, err := ParseQuery(r, opts...)
	if err != nil {
		return CreateQuery{}, err
	}
	var out CreateQuery
	if idParam != "" {
		if out.ResourceID, _, err = q.String(camelID, snakeID); err != nil {
			return CreateQuery{}, err
		}
	}
	if out.RequestID, _, err = q.String("requestId", "request_id"); err != nil {
		return CreateQuery{}, err
	}
	if q.cfg.validateOnly {
		if out.ValidateOnly, _, err = q.Bool("validateOnly", "validate_only"); err != nil {
			return CreateQuery{}, err
		}
	}
	if q.cfg.rejectUnknown {
		if err := q.CheckUnknown(); err != nil {
			return CreateQuery{}, err
		}
	}
	return out, nil
}

// ParseUpdateQuery parses standard update query parameters from r, preserving the
// distinction between an omitted update mask ([fields.Omitted]) and an explicitly
// empty update mask ([fields.Empty]).
// ValidateOnly is populated only when [QueryOptions.AllowValidateOnly] is true.
func ParseUpdateQuery(r *http.Request, opts ...QueryOptions) (UpdateQuery, error) {
	q, err := ParseQuery(r, opts...)
	if err != nil {
		return UpdateQuery{}, err
	}
	var out UpdateQuery
	if out.UpdateMask, _, err = q.Mask("updateMask", "update_mask"); err != nil {
		return UpdateQuery{}, err
	}
	if out.AllowMissing, _, err = q.Bool("allowMissing", "allow_missing"); err != nil {
		return UpdateQuery{}, err
	}
	if out.RequestID, _, err = q.String("requestId", "request_id"); err != nil {
		return UpdateQuery{}, err
	}
	if q.cfg.validateOnly {
		if out.ValidateOnly, _, err = q.Bool("validateOnly", "validate_only"); err != nil {
			return UpdateQuery{}, err
		}
	}
	if q.cfg.rejectUnknown {
		if err := q.CheckUnknown(); err != nil {
			return UpdateQuery{}, err
		}
	}
	return out, nil
}

// ParseDeleteQuery parses standard delete query parameters from r.
// ValidateOnly is populated only when [QueryOptions.AllowValidateOnly] is true.
func ParseDeleteQuery(r *http.Request, opts ...QueryOptions) (DeleteQuery, error) {
	q, err := ParseQuery(r, opts...)
	if err != nil {
		return DeleteQuery{}, err
	}
	var out DeleteQuery
	if out.ETag, _, err = q.String("etag", "etag"); err != nil {
		return DeleteQuery{}, err
	}
	if out.Force, _, err = q.Bool("force", "force"); err != nil {
		return DeleteQuery{}, err
	}
	if out.AllowMissing, _, err = q.Bool("allowMissing", "allow_missing"); err != nil {
		return DeleteQuery{}, err
	}
	if out.RequestID, _, err = q.String("requestId", "request_id"); err != nil {
		return DeleteQuery{}, err
	}
	if q.cfg.validateOnly {
		if out.ValidateOnly, _, err = q.Bool("validateOnly", "validate_only"); err != nil {
			return DeleteQuery{}, err
		}
	}
	if q.cfg.rejectUnknown {
		if err := q.CheckUnknown(); err != nil {
			return DeleteQuery{}, err
		}
	}
	return out, nil
}

func normalizeParamPair(name string) (camel, snake string, ok bool) {
	if name == "" || name[0] == '_' || name[len(name)-1] == '_' {
		return "", "", false
	}
	hasUnderscore := false
	hasUpper := false
	prevUnderscore := false
	for i := range len(name) {
		b := name[i]
		switch {
		case b == '_':
			if prevUnderscore {
				return "", "", false
			}
			hasUnderscore = true
			prevUnderscore = true
		case b >= 'a' && b <= 'z':
			prevUnderscore = false
		case b >= 'A' && b <= 'Z':
			if i == 0 {
				return "", "", false
			}
			hasUpper = true
			prevUnderscore = false
		case b >= '0' && b <= '9':
			if i == 0 {
				return "", "", false
			}
			prevUnderscore = false
		default:
			return "", "", false
		}
	}
	if hasUnderscore && hasUpper {
		return "", "", false
	}
	if hasUnderscore {
		return snakeToCamel(name), name, true
	}
	if hasUpper {
		return name, camelToSnake(name), true
	}
	return name, name, true
}

func snakeToCamel(s string) string {
	var sb strings.Builder
	sb.Grow(len(s))
	upperNext := false
	for i := range len(s) {
		b := s[i]
		if b == '_' {
			upperNext = true
			continue
		}
		if upperNext && b >= 'a' && b <= 'z' {
			sb.WriteByte(b - ('a' - 'A'))
		} else {
			sb.WriteByte(b)
		}
		upperNext = false
	}
	return sb.String()
}

func camelToSnake(s string) string {
	var sb strings.Builder
	sb.Grow(len(s) + 4)
	for i := range len(s) {
		b := s[i]
		if b >= 'A' && b <= 'Z' {
			sb.WriteByte('_')
			sb.WriteByte(b + ('a' - 'A'))
		} else {
			sb.WriteByte(b)
		}
	}
	return sb.String()
}
