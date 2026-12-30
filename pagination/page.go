// Package pagination provides opaque, authenticated, URL-safe page tokens,
// page-size resolution, overflow-safe skip handling (including degraded skip
// continuation tokens), request parameter fingerprinting, and page-building
// helpers.
//
// [AESGCM], [HMACSHA256], [Codec], and [Pager] values are immutable after
// construction and safe for concurrent use. Configuration, key, and encoding
// failures return plain errors wrapping [ErrInvalidOption], [ErrInvalidKey],
// [ErrInvalidCursor], or [ErrTokenTooLarge]. Client request validation failures
// return structured [*aipstatus.Error] values with [aipstatus.CodeInvalidArgument]
// whose internal cause matches the exported Err* request sentinels via [errors.Is].
package pagination

import (
	"fmt"
	"math"
	"strconv"
)

// Request carries standard pagination input fields from a list request.
type Request struct {
	PageSize  int32
	PageToken string
	Skip      int32
}

// Resolved holds the validated page size, combined effective skip count, decoded
// [Cursor], token presence flag, and request [Fingerprint] captured by [Pager.Parse].
type Resolved struct {
	PageSize    int32
	Skip        int64
	Cursor      Cursor
	HasToken    bool
	Fingerprint Fingerprint
}

// Page holds a single page of items along with an optional next page token and total item count.
type Page[T any] struct {
	Items         []T
	NextPageToken string
	TotalSize     int64
}

type pageSizeConfig struct {
	defaultPageSize int32
	maxPageSize     int32
	clamp           bool
	errCfg          errorConfig
}

func defaultPageSizeConfig() pageSizeConfig {
	return pageSizeConfig{
		defaultPageSize: DefaultPageSize,
		maxPageSize:     DefaultMaxPageSize,
		clamp:           true,
	}
}

func (cfg pageSizeConfig) validate() error {
	if cfg.defaultPageSize <= 0 {
		return fmt.Errorf("%w: default page size must be positive", ErrInvalidOption)
	}
	if cfg.maxPageSize <= 0 {
		return fmt.Errorf("%w: max page size must be positive", ErrInvalidOption)
	}
	if cfg.defaultPageSize > cfg.maxPageSize {
		return fmt.Errorf("%w: default page size %d exceeds max page size %d", ErrInvalidOption, cfg.defaultPageSize, cfg.maxPageSize)
	}
	return nil
}

func (cfg pageSizeConfig) resolve(pageSize int32, errCfg errorConfig) (int32, error) {
	if pageSize < 0 {
		return 0, errCfg.newError(ReasonNegativePageSize, ErrNegativePageSize, "Page size must not be negative.", nil)
	}
	if pageSize == 0 {
		return cfg.defaultPageSize, nil
	}
	if pageSize > cfg.maxPageSize {
		if cfg.clamp {
			return cfg.maxPageSize, nil
		}
		return 0, errCfg.newError(
			ReasonPageSizeTooLarge,
			ErrPageSizeTooLarge,
			fmt.Sprintf("Page size %d exceeds maximum %d.", pageSize, cfg.maxPageSize),
			map[string]string{"max_page_size": strconv.FormatInt(int64(cfg.maxPageSize), 10)},
		)
	}
	return pageSize, nil
}

// ResolvePageSize resolves a requested pageSize against default and maximum bounds.
// Zero resolves to the configured default (50 by default), positive values above the
// maximum are clamped unless [PagerConfig.DisableClamp] is set, and negative values
// fail with an [*aipstatus.Error] wrapping [ErrNegativePageSize].
// Invalid configuration or more than one [PagerConfig] returns a plain error
// wrapping [ErrInvalidOption].
func ResolvePageSize(pageSize int32, cfg ...PagerConfig) (int32, error) {
	resolved, err := resolvePagerConfig(cfg)
	if err != nil {
		return 0, err
	}
	return resolved.pageSizeCfg.resolve(pageSize, resolved.errCfg)
}

// Pager coordinates page-size resolution, skip validation, and opaque page token
// encoding and decoding for paginated list operations.
// Pager values are immutable after construction and safe for concurrent use.
type Pager struct {
	codec       *Codec
	pageSizeCfg pageSizeConfig
	allowSkip   bool
	hasMaxSkip  bool
	maxSkip     int64
	errCfg      errorConfig
}

// NewPager constructs a [*Pager] backed by cipher and cfg.
// A nil cipher, invalid [PagerConfig], or more than one [PagerConfig] fails
// with an error wrapping [ErrInvalidOption].
func NewPager(cipher Cipher, cfg ...PagerConfig) (*Pager, error) {
	if cipher == nil {
		return nil, fmt.Errorf("%w: cipher must not be nil", ErrInvalidOption)
	}
	resolved, err := resolvePagerConfig(cfg)
	if err != nil {
		return nil, err
	}
	codec, err := newCodecFromResolved(cipher, resolved)
	if err != nil {
		return nil, err
	}
	return &Pager{
		codec:       codec,
		pageSizeCfg: resolved.pageSizeCfg,
		allowSkip:   resolved.allowSkip,
		hasMaxSkip:  resolved.hasMaxSkip,
		maxSkip:     resolved.maxSkip,
		errCfg:      resolved.errCfg,
	}, nil
}

// MustNewPager calls [NewPager] and panics on configuration errors.
func MustNewPager(cipher Cipher, cfg ...PagerConfig) *Pager {
	p, err := NewPager(cipher, cfg...)
	if err != nil {
		panic(err)
	}
	return p
}

// Codec returns the underlying [*Codec], or nil if p is nil.
func (p *Pager) Codec() *Codec {
	if p == nil {
		return nil
	}
	return p.codec
}

// DefaultPageSize returns the configured default page size, or 0 if p is nil.
func (p *Pager) DefaultPageSize() int32 {
	if p == nil {
		return 0
	}
	return p.pageSizeCfg.defaultPageSize
}

// MaxPageSize returns the configured maximum page size, or 0 if p is nil.
func (p *Pager) MaxPageSize() int32 {
	if p == nil {
		return 0
	}
	return p.pageSizeCfg.maxPageSize
}

// Parse validates req, resolves page size, decodes any non-empty page token,
// computes the overflow-safe combined skip count (cursor.RemainingSkip + req.Skip),
// and records the request [Fingerprint] on the returned [Resolved] value.
//
// Client validation errors return [*aipstatus.Error] with [aipstatus.CodeInvalidArgument]
// and an [aipstatus.BadRequest] violation targeting "page_size", "page_token", or "skip"
// unless overridden via [PagerConfig.Field] or [TokenOptions.Field]. Invalid options,
// more than one [TokenOptions], or nil/zero receivers return an error wrapping
// [ErrInvalidOption].
func (p *Pager) Parse(req Request, opts ...TokenOptions) (Resolved, error) {
	if p == nil || p.codec == nil {
		return Resolved{}, fmt.Errorf("%w: nil or uninitialized pager", ErrInvalidOption)
	}
	callCfg, err := buildTokenCallConfig(opts)
	if err != nil {
		return Resolved{}, err
	}
	baseErr := p.errCfg.merge(callCfg.errCfg)

	resolvedSize, err := p.pageSizeCfg.resolve(req.PageSize, baseErr.withDefaultField("page_size"))
	if err != nil {
		return Resolved{}, err
	}

	skipErrCfg := baseErr.withDefaultField("skip")
	if req.Skip < 0 {
		return Resolved{}, skipErrCfg.newError(ReasonNegativeSkip, ErrNegativeSkip, "Skip must not be negative.", nil)
	}
	if req.Skip > 0 && !p.allowSkip {
		return Resolved{}, skipErrCfg.newError(ReasonSkipNotAllowed, ErrSkipNotAllowed, "Skip is not supported.", nil)
	}

	var cursor Cursor
	hasToken := req.PageToken != ""
	if hasToken {
		cursor, err = p.codec.decode(req.PageToken, callCfg, baseErr.withDefaultField("page_token"))
		if err != nil {
			return Resolved{}, err
		}
		if cursor.RemainingSkip > 0 && !p.allowSkip {
			return Resolved{}, skipErrCfg.newError(ReasonSkipNotAllowed, ErrSkipNotAllowed, "Skip is not supported.", nil)
		}
	}

	reqSkip := int64(req.Skip)
	if cursor.RemainingSkip > math.MaxInt64-reqSkip {
		return Resolved{}, skipErrCfg.newError(ReasonSkipTooLarge, ErrSkipTooLarge, "Skip exceeds maximum supported value.", nil)
	}
	totalSkip := cursor.RemainingSkip + reqSkip
	if p.hasMaxSkip && totalSkip > p.maxSkip {
		return Resolved{}, skipErrCfg.newError(
			ReasonSkipTooLarge,
			ErrSkipTooLarge,
			fmt.Sprintf("Skip %d exceeds maximum %d.", totalSkip, p.maxSkip),
			map[string]string{"max_skip": strconv.FormatInt(p.maxSkip, 10)},
		)
	}

	return Resolved{
		PageSize:    resolvedSize,
		Skip:        totalSkip,
		Cursor:      cursor,
		HasToken:    hasToken,
		Fingerprint: callCfg.fingerprint,
	}, nil
}

// Encode serializes cursor into an opaque page token using p's underlying [Codec].
func (p *Pager) Encode(cursor Cursor, opts ...TokenOptions) (string, error) {
	if p == nil || p.codec == nil {
		return "", fmt.Errorf("%w: nil or uninitialized pager", ErrInvalidOption)
	}
	return p.codec.Encode(cursor, opts...)
}

// EncodeNext serializes cursor into an opaque next-page token, automatically
// reusing res.Fingerprint when opts is omitted or specifies a zero [Fingerprint].
// Invalid options, more than one [TokenOptions], or nil/zero receivers return an
// error wrapping [ErrInvalidOption].
func (p *Pager) EncodeNext(res Resolved, cursor Cursor, opts ...TokenOptions) (string, error) {
	if p == nil || p.codec == nil {
		return "", fmt.Errorf("%w: nil or uninitialized pager", ErrInvalidOption)
	}
	callCfg, err := buildTokenCallConfig(opts)
	if err != nil {
		return "", err
	}
	if callCfg.fingerprint.IsZero() {
		callCfg.fingerprint = res.Fingerprint
	}
	return p.codec.encode(cursor, callCfg)
}

// EncodeDegradedSkip encodes a continuation token carrying remainingSkip for a
// degraded skip response when the full skip count could not be fulfilled in one RPC.
// It fails with [ErrInvalidOption] if [PagerConfig.AllowSkip] is not enabled, or
// [ErrInvalidCursor] if remainingSkip is non-positive or exceeds [PagerConfig.MaxSkip].
func (p *Pager) EncodeDegradedSkip(cursor Cursor, remainingSkip int64, opts ...TokenOptions) (string, error) {
	if p == nil || p.codec == nil {
		return "", fmt.Errorf("%w: nil or uninitialized pager", ErrInvalidOption)
	}
	if !p.allowSkip {
		return "", fmt.Errorf("%w: degraded skip encoding requires AllowSkip", ErrInvalidOption)
	}
	if remainingSkip <= 0 {
		return "", fmt.Errorf("%w: remaining skip must be positive", ErrInvalidCursor)
	}
	if p.hasMaxSkip && remainingSkip > p.maxSkip {
		return "", fmt.Errorf("%w: remaining skip %d exceeds max skip %d", ErrInvalidCursor, remainingSkip, p.maxSkip)
	}
	next := cursor.Clone()
	next.RemainingSkip = remainingSkip
	return p.codec.Encode(next, opts...)
}

// TrimLookahead trims a lookahead slice (typically fetched with limit pageSize+1)
// to at most pageSize elements and reports whether more items remain.
// When trimmed, the returned slice's capacity is capped to pageSize.
func TrimLookahead[T any](items []T, pageSize int32) ([]T, bool) {
	if pageSize <= 0 {
		return nil, false
	}
	limit := int(pageSize)
	if len(items) > limit {
		return items[:limit:limit], true
	}
	return items, false
}

// BuildPage trims a lookahead row slice using res.PageSize and, when more rows
// remain, derives the next cursor from the last returned item via cursorOf and
// encodes the next page token (reusing res.Fingerprint unless overridden in opts).
//
// A nil/uninitialized pager, non-positive res.PageSize, nil cursorOf, invalid
// options, or more than one [TokenOptions] fail upfront with [ErrInvalidOption],
// even when len(rows) <= res.PageSize. Errors returned by cursorOf or token
// encoding are returned directly.
func BuildPage[T any](
	p *Pager,
	res Resolved,
	rows []T,
	cursorOf func(T) (Cursor, error),
	opts ...TokenOptions,
) (Page[T], error) {
	if p == nil || p.codec == nil {
		return Page[T]{}, fmt.Errorf("%w: nil or uninitialized pager", ErrInvalidOption)
	}
	callCfg, err := buildTokenCallConfig(opts)
	if err != nil {
		return Page[T]{}, err
	}
	if res.PageSize <= 0 {
		return Page[T]{}, fmt.Errorf("%w: resolved page size must be positive", ErrInvalidOption)
	}
	if cursorOf == nil {
		return Page[T]{}, fmt.Errorf("%w: cursorOf function must not be nil", ErrInvalidOption)
	}
	items, hasMore := TrimLookahead(rows, res.PageSize)
	if !hasMore {
		return Page[T]{Items: items}, nil
	}
	cursor, err := cursorOf(items[len(items)-1])
	if err != nil {
		return Page[T]{}, err
	}
	if callCfg.fingerprint.IsZero() {
		callCfg.fingerprint = res.Fingerprint
	}
	token, err := p.codec.encode(cursor, callCfg)
	if err != nil {
		return Page[T]{}, err
	}
	return Page[T]{
		Items:         items,
		NextPageToken: token,
	}, nil
}

// SlicePage paginates an in-memory slice items using offset cursors managed by p.
// When the resolved start position reaches or exceeds len(items), SlicePage returns
// an empty slice with an empty NextPageToken and TotalSize set to len(items).
func SlicePage[T any](p *Pager, items []T, req Request, opts ...TokenOptions) (Page[T], error) {
	if p == nil || p.codec == nil {
		return Page[T]{}, fmt.Errorf("%w: nil or uninitialized pager", ErrInvalidOption)
	}
	res, err := p.Parse(req, opts...)
	if err != nil {
		return Page[T]{}, err
	}

	total := int64(len(items))
	if res.Cursor.Offset > math.MaxInt64-res.Skip {
		return Page[T]{TotalSize: total}, nil
	}
	start := res.Cursor.Offset + res.Skip
	if start >= total {
		return Page[T]{TotalSize: total}, nil
	}

	pageSize := int64(res.PageSize)
	end := total
	if pageSize < total-start {
		end = start + pageSize
	}
	pageItems := items[start:end:end]

	var nextToken string
	if end < total {
		nextToken, err = p.EncodeNext(res, Cursor{Offset: end}, opts...)
		if err != nil {
			return Page[T]{}, err
		}
	}

	return Page[T]{
		Items:         pageItems,
		NextPageToken: nextToken,
		TotalSize:     total,
	}, nil
}
