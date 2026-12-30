package aipstatus

import (
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// DefaultLocale is the default BCP-47 language tag used for localized messages when no user locale is specified.
const DefaultLocale = "en-US"

// Detail is a sealed marker interface implemented by the standard structured error detail types.
// Callers must use concrete detail value struct types (not pointers) with [Options] and [DetailAs].
type Detail interface {
	isDetail()
}

// ErrorInfo identifies the machine-readable cause of an error across a service domain.
// Reason must be 3 to 63 uppercase ASCII characters matching [A-Z][A-Z0-9_]+[A-Z0-9].
// Domain must be non-empty printable non-whitespace ASCII.
// Metadata keys must be 2 to 64 ASCII characters matching [a-z][a-zA-Z0-9-_]+, and values must be valid UTF-8.
type ErrorInfo struct {
	Reason   string
	Domain   string
	Metadata map[string]string
}

func (ErrorInfo) isDetail() {}

// BadRequest describes one or more violations in a client request.
// FieldViolations must be non-empty.
type BadRequest struct {
	FieldViolations []FieldViolation
}

func (BadRequest) isDetail() {}

// FieldViolation describes a single invalid field in a [BadRequest].
// Field and Description must be non-empty valid UTF-8.
// When non-empty, Reason must match [ErrorInfo.Reason] rules unless [Options.SkipFieldViolationReasonValidation] is set.
// When non-nil, LocalizedMessage must satisfy [LocalizedMessage] validation rules.
type FieldViolation struct {
	Field            string
	Description      string
	Reason           string
	LocalizedMessage *LocalizedMessage
}

// PreconditionFailure describes why an operation failed a system state precondition.
// Violations must be non-empty.
type PreconditionFailure struct {
	Violations []PreconditionViolation
}

func (PreconditionFailure) isDetail() {}

// PreconditionViolation describes a single failed precondition in a [PreconditionFailure].
// Description must be non-empty valid UTF-8, and at least one of Type or Subject must be non-empty.
type PreconditionViolation struct {
	Type        string
	Subject     string
	Description string
}

// QuotaFailure describes how a request exceeded one or more quota checks.
// Violations must be non-empty.
type QuotaFailure struct {
	Violations []QuotaViolation
}

func (QuotaFailure) isDetail() {}

// QuotaViolation describes a single quota check failure in a [QuotaFailure].
// At least one of Subject, Description, APIService, QuotaMetric, or QuotaID must be non-empty.
// QuotaValue and any non-nil FutureQuotaValue must be non-negative, and QuotaDimensions keys must be non-empty valid UTF-8.
type QuotaViolation struct {
	Subject          string
	Description      string
	APIService       string
	QuotaMetric      string
	QuotaID          string
	QuotaDimensions  map[string]string
	QuotaValue       int64
	FutureQuotaValue *int64
}

// ResourceInfo identifies a resource associated with an error.
// At least one field must be non-empty, and all fields must be valid UTF-8.
type ResourceInfo struct {
	ResourceType string
	ResourceName string
	Owner        string
	Description  string
}

func (ResourceInfo) isDetail() {}

// RetryInfo indicates the minimum duration a client should wait before retrying a failed request.
// RetryDelay must be non-negative.
type RetryInfo struct {
	RetryDelay time.Duration
}

func (RetryInfo) isDetail() {}

// LocalizedMessage provides an error message in a specific BCP-47 locale.
// Locale must conform to RFC 5646 syntax, and Message must be non-empty valid UTF-8.
type LocalizedMessage struct {
	Locale  string
	Message string
}

func (LocalizedMessage) isDetail() {}

// Help provides links to documentation for troubleshooting an error.
// Links must be non-empty.
type Help struct {
	Links []HelpLink
}

func (Help) isDetail() {}

// HelpLink describes a single troubleshooting URL in a [Help] detail.
// Description must be non-empty plain text valid UTF-8, and URL must be a valid absolute URL without ASCII whitespace or control characters.
type HelpLink struct {
	Description string
	URL         string
}

// DebugInfo carries internal diagnostic data such as stack frames and debug prose.
// At least one non-empty stack entry or non-empty Detail must be provided, and all strings must be valid UTF-8.
type DebugInfo struct {
	StackEntries []string
	Detail       string
}

func (DebugInfo) isDetail() {}

// RequestInfo carries opaque request metadata used by service operators for debugging.
// At least one of RequestID or ServingData must be non-empty, and all strings must be valid UTF-8.
type RequestInfo struct {
	RequestID   string
	ServingData string
}

func (RequestInfo) isDetail() {}

const (
	detailBitErrorInfo uint16 = 1 << iota
	detailBitBadRequest
	detailBitPreconditionFailure
	detailBitQuotaFailure
	detailBitResourceInfo
	detailBitRetryInfo
	detailBitLocalizedMessage
	detailBitHelp
	detailBitDebugInfo
	detailBitRequestInfo
)

func detailBit(d Detail) (uint16, bool) {
	switch d.(type) {
	case ErrorInfo:
		return detailBitErrorInfo, true
	case BadRequest:
		return detailBitBadRequest, true
	case PreconditionFailure:
		return detailBitPreconditionFailure, true
	case QuotaFailure:
		return detailBitQuotaFailure, true
	case ResourceInfo:
		return detailBitResourceInfo, true
	case RetryInfo:
		return detailBitRetryInfo, true
	case LocalizedMessage:
		return detailBitLocalizedMessage, true
	case Help:
		return detailBitHelp, true
	case DebugInfo:
		return detailBitDebugInfo, true
	case RequestInfo:
		return detailBitRequestInfo, true
	default:
		return 0, false
	}
}

func validateMetadataEntry(k, v string) error {
	if !isValidMetadataKey(k) {
		return fmt.Errorf("%w: metadata key %q must be 2..64 ASCII characters starting with a lowercase letter", ErrInvalidErrorInfo, k)
	}
	if !utf8.ValidString(v) {
		return fmt.Errorf("%w: metadata value for key %q must be valid UTF-8", ErrInvalidErrorInfo, k)
	}
	return nil
}

func validateErrorInfo(info ErrorInfo) error {
	if !isValidReason(info.Reason) {
		return fmt.Errorf("%w: reason %q must be 3..63 uppercase alphanumeric/underscore characters starting with a letter and ending with a letter or digit", ErrInvalidErrorInfo, info.Reason)
	}
	if !isValidDomain(info.Domain) {
		return fmt.Errorf("%w: domain %q must be non-empty printable non-whitespace ASCII", ErrInvalidErrorInfo, info.Domain)
	}
	for k, v := range info.Metadata {
		if err := validateMetadataEntry(k, v); err != nil {
			return err
		}
	}
	return nil
}

func validateDetail(d Detail, skipFieldViolationReasonValidation bool) error {
	switch v := d.(type) {
	case BadRequest:
		return validateBadRequest(v, skipFieldViolationReasonValidation)
	case PreconditionFailure:
		return validatePreconditionFailure(v)
	case QuotaFailure:
		return validateQuotaFailure(v)
	case ResourceInfo:
		return validateResourceInfo(v)
	case RetryInfo:
		return validateRetryInfo(v)
	case LocalizedMessage:
		return validateLocalizedMessage(v)
	case Help:
		return validateHelp(v)
	case DebugInfo:
		return validateDebugInfo(v)
	case RequestInfo:
		return validateRequestInfo(v)
	default:
		return fmt.Errorf("%w: unsupported detail type %T", ErrInvalidDetail, d)
	}
}

func validateBadRequest(br BadRequest, skipFieldViolationReasonValidation bool) error {
	if len(br.FieldViolations) == 0 {
		return fmt.Errorf("%w: bad request must have at least one field violation", ErrInvalidDetail)
	}
	for i, fv := range br.FieldViolations {
		if err := validateFieldViolation(i, fv, skipFieldViolationReasonValidation); err != nil {
			return err
		}
	}
	return nil
}

func validateFieldViolation(index int, fv FieldViolation, skipFieldViolationReasonValidation bool) error {
	if !isNonEmptyValidUTF8(fv.Field) {
		return fmt.Errorf("%w: field violation %d field must be non-empty valid UTF-8", ErrInvalidDetail, index)
	}
	if !isNonEmptyValidUTF8(fv.Description) {
		return fmt.Errorf("%w: field violation %d description must be non-empty valid UTF-8", ErrInvalidDetail, index)
	}
	if fv.Reason != "" {
		if !utf8.ValidString(fv.Reason) {
			return fmt.Errorf("%w: field violation %d reason must be valid UTF-8", ErrInvalidDetail, index)
		}
		if !skipFieldViolationReasonValidation && !isValidReason(fv.Reason) {
			return fmt.Errorf("%w: field violation %d reason %q must be 3..63 uppercase alphanumeric/underscore characters starting with a letter and ending with a letter or digit", ErrInvalidDetail, index, fv.Reason)
		}
	}
	if fv.LocalizedMessage != nil {
		if err := validateLocalizedMessage(*fv.LocalizedMessage); err != nil {
			return fmt.Errorf("field violation %d localized message: %w", index, err)
		}
	}
	return nil
}

func validatePreconditionFailure(pf PreconditionFailure) error {
	if len(pf.Violations) == 0 {
		return fmt.Errorf("%w: precondition failure must have at least one violation", ErrInvalidDetail)
	}
	for i, v := range pf.Violations {
		if !utf8.ValidString(v.Type) || !utf8.ValidString(v.Subject) || !utf8.ValidString(v.Description) {
			return fmt.Errorf("%w: precondition violation %d strings must be valid UTF-8", ErrInvalidDetail, i)
		}
		if strings.TrimSpace(v.Description) == "" {
			return fmt.Errorf("%w: precondition violation %d description must not be empty", ErrInvalidDetail, i)
		}
		if strings.TrimSpace(v.Type) == "" && strings.TrimSpace(v.Subject) == "" {
			return fmt.Errorf("%w: precondition violation %d must specify type or subject", ErrInvalidDetail, i)
		}
	}
	return nil
}

func validateQuotaFailure(qf QuotaFailure) error {
	if len(qf.Violations) == 0 {
		return fmt.Errorf("%w: quota failure must have at least one violation", ErrInvalidDetail)
	}
	for i, v := range qf.Violations {
		if err := validateQuotaViolation(i, v); err != nil {
			return err
		}
	}
	return nil
}

func validateQuotaViolation(index int, v QuotaViolation) error {
	if !utf8.ValidString(v.Subject) || !utf8.ValidString(v.Description) ||
		!utf8.ValidString(v.APIService) || !utf8.ValidString(v.QuotaMetric) ||
		!utf8.ValidString(v.QuotaID) {
		return fmt.Errorf("%w: quota violation %d strings must be valid UTF-8", ErrInvalidDetail, index)
	}
	if strings.TrimSpace(v.Subject) == "" && strings.TrimSpace(v.Description) == "" &&
		strings.TrimSpace(v.QuotaMetric) == "" && strings.TrimSpace(v.QuotaID) == "" &&
		strings.TrimSpace(v.APIService) == "" {
		return fmt.Errorf("%w: quota violation %d must specify at least one identifying or descriptive field", ErrInvalidDetail, index)
	}
	if v.QuotaValue < 0 {
		return fmt.Errorf("%w: quota violation %d quota value must not be negative", ErrInvalidDetail, index)
	}
	if v.FutureQuotaValue != nil && *v.FutureQuotaValue < 0 {
		return fmt.Errorf("%w: quota violation %d future quota value must not be negative", ErrInvalidDetail, index)
	}
	for k, val := range v.QuotaDimensions {
		if !isNonEmptyValidUTF8(k) {
			return fmt.Errorf("%w: quota violation %d dimension key must be non-empty valid UTF-8", ErrInvalidDetail, index)
		}
		if !utf8.ValidString(val) {
			return fmt.Errorf("%w: quota violation %d dimension value for %q must be valid UTF-8", ErrInvalidDetail, index, k)
		}
	}
	return nil
}

func validateResourceInfo(ri ResourceInfo) error {
	if !utf8.ValidString(ri.ResourceType) || !utf8.ValidString(ri.ResourceName) ||
		!utf8.ValidString(ri.Owner) || !utf8.ValidString(ri.Description) {
		return fmt.Errorf("%w: resource info strings must be valid UTF-8", ErrInvalidDetail)
	}
	if strings.TrimSpace(ri.ResourceType) == "" && strings.TrimSpace(ri.ResourceName) == "" &&
		strings.TrimSpace(ri.Owner) == "" && strings.TrimSpace(ri.Description) == "" {
		return fmt.Errorf("%w: resource info must not be empty", ErrInvalidDetail)
	}
	return nil
}

func validateRetryInfo(ri RetryInfo) error {
	if ri.RetryDelay < 0 {
		return fmt.Errorf("%w: retry delay must not be negative", ErrInvalidDetail)
	}
	return nil
}

func validateLocalizedMessage(lm LocalizedMessage) error {
	if !isValidLocale(lm.Locale) {
		return fmt.Errorf("%w: locale %q must be a valid BCP-47 language tag", ErrInvalidDetail, lm.Locale)
	}
	if !isNonEmptyValidUTF8(lm.Message) {
		return fmt.Errorf("%w: localized message must be non-empty valid UTF-8", ErrInvalidDetail)
	}
	return nil
}

func validateHelp(h Help) error {
	if len(h.Links) == 0 {
		return fmt.Errorf("%w: help must have at least one link", ErrInvalidDetail)
	}
	for i, link := range h.Links {
		if !isNonEmptyValidUTF8(link.Description) {
			return fmt.Errorf("%w: help link %d description must be non-empty valid UTF-8", ErrInvalidDetail, i)
		}
		if !isValidAbsoluteURL(link.URL) {
			return fmt.Errorf("%w: help link %d URL %q must be a valid absolute URL", ErrInvalidDetail, i, link.URL)
		}
	}
	return nil
}

func validateDebugInfo(di DebugInfo) error {
	if !utf8.ValidString(di.Detail) {
		return fmt.Errorf("%w: debug info detail must be valid UTF-8", ErrInvalidDetail)
	}
	hasContent := strings.TrimSpace(di.Detail) != ""
	for i, entry := range di.StackEntries {
		if !utf8.ValidString(entry) {
			return fmt.Errorf("%w: debug info stack entry %d must be valid UTF-8", ErrInvalidDetail, i)
		}
		if strings.TrimSpace(entry) != "" {
			hasContent = true
		}
	}
	if !hasContent {
		return fmt.Errorf("%w: debug info must not be empty", ErrInvalidDetail)
	}
	return nil
}

func validateRequestInfo(ri RequestInfo) error {
	if !utf8.ValidString(ri.RequestID) || !utf8.ValidString(ri.ServingData) {
		return fmt.Errorf("%w: request info strings must be valid UTF-8", ErrInvalidDetail)
	}
	if strings.TrimSpace(ri.RequestID) == "" && strings.TrimSpace(ri.ServingData) == "" {
		return fmt.Errorf("%w: request info must not be empty", ErrInvalidDetail)
	}
	return nil
}

func cloneErrorInfo(info ErrorInfo) ErrorInfo {
	return ErrorInfo{
		Reason:   info.Reason,
		Domain:   info.Domain,
		Metadata: maps.Clone(info.Metadata),
	}
}

func cloneDetail(d Detail) Detail {
	switch v := d.(type) {
	case ErrorInfo:
		return cloneErrorInfo(v)
	case BadRequest:
		cloned := make([]FieldViolation, len(v.FieldViolations))
		for i, fv := range v.FieldViolations {
			cloned[i] = fv
			if fv.LocalizedMessage != nil {
				lm := *fv.LocalizedMessage
				cloned[i].LocalizedMessage = &lm
			}
		}
		return BadRequest{FieldViolations: cloned}
	case PreconditionFailure:
		return PreconditionFailure{Violations: slices.Clone(v.Violations)}
	case QuotaFailure:
		cloned := make([]QuotaViolation, len(v.Violations))
		for i, qv := range v.Violations {
			cloned[i] = qv
			cloned[i].QuotaDimensions = maps.Clone(qv.QuotaDimensions)
			if qv.FutureQuotaValue != nil {
				val := *qv.FutureQuotaValue
				cloned[i].FutureQuotaValue = &val
			}
		}
		return QuotaFailure{Violations: cloned}
	case Help:
		return Help{Links: slices.Clone(v.Links)}
	case DebugInfo:
		return DebugInfo{
			StackEntries: slices.Clone(v.StackEntries),
			Detail:       v.Detail,
		}
	default:
		return d
	}
}

func isNonEmptyValidUTF8(s string) bool {
	return utf8.ValidString(s) && strings.TrimSpace(s) != ""
}

func isValidReason(s string) bool {
	if len(s) < 3 || len(s) > 63 {
		return false
	}
	if !isUpperASCII(s[0]) {
		return false
	}
	last := s[len(s)-1]
	if !isUpperASCII(last) && !isDigitASCII(last) {
		return false
	}
	for i := 1; i < len(s)-1; i++ {
		b := s[i]
		if !isUpperASCII(b) && !isDigitASCII(b) && b != '_' {
			return false
		}
	}
	return true
}

func isValidDomain(s string) bool {
	if len(s) == 0 {
		return false
	}
	for i := range len(s) {
		if s[i] < 0x21 || s[i] > 0x7E {
			return false
		}
	}
	return true
}

func isValidMetadataKey(s string) bool {
	if len(s) < 2 || len(s) > 64 {
		return false
	}
	if !isLowerASCII(s[0]) {
		return false
	}
	for i := 1; i < len(s); i++ {
		b := s[i]
		if !isLowerASCII(b) && !isUpperASCII(b) && !isDigitASCII(b) && b != '-' && b != '_' {
			return false
		}
	}
	return true
}

func isValidAbsoluteURL(raw string) bool {
	if raw == "" || !utf8.ValidString(raw) {
		return false
	}
	for i := range len(raw) {
		if raw[i] <= 0x20 || raw[i] == 0x7F {
			return false
		}
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" {
		return false
	}
	if u.Scheme == "http" || u.Scheme == "https" {
		return u.Opaque == "" && u.Hostname() != ""
	}
	if u.Host != "" {
		return u.Hostname() != ""
	}
	return u.Opaque != ""
}

func isValidLocale(s string) bool {
	if !hasValidLocaleChars(s) {
		return false
	}
	if isGrandfatheredLocale(s) {
		return true
	}
	sc := subtagScanner{s: s}
	first, ok := sc.peek()
	if !ok {
		return false
	}
	if isPrivateUsePrefix(first) {
		sc.advance(first)
		return consumePrivateUse(&sc)
	}
	return parseLangTag(&sc, first)
}

func hasValidLocaleChars(s string) bool {
	if len(s) == 0 || s[0] == '-' || s[len(s)-1] == '-' {
		return false
	}
	prevDash := false
	for i := range len(s) {
		b := s[i]
		if b == '-' {
			if prevDash {
				return false
			}
			prevDash = true
			continue
		}
		prevDash = false
		if !isAlphaASCII(b) && !isDigitASCII(b) {
			return false
		}
	}
	return true
}

func parseLangTag(sc *subtagScanner, lang string) bool {
	if len(lang) < 2 || len(lang) > 8 || !isAllAlpha(lang) {
		return false
	}
	sc.advance(lang)
	if len(lang) <= 3 {
		for range 3 {
			sub, ok := sc.peek()
			if !ok || len(sub) != 3 || !isAllAlpha(sub) {
				break
			}
			sc.advance(sub)
		}
	}
	if sub, ok := sc.peek(); ok && len(sub) == 4 && isAllAlpha(sub) {
		sc.advance(sub)
	}
	if sub, ok := sc.peek(); ok && isRegionSubtag(sub) {
		sc.advance(sub)
	}
	if !consumeVariants(sc) {
		return false
	}
	if !consumeExtensions(sc) {
		return false
	}
	if sub, ok := sc.peek(); ok && isPrivateUsePrefix(sub) {
		sc.advance(sub)
		if !consumePrivateUse(sc) {
			return false
		}
	}
	_, more := sc.peek()
	return !more
}

func consumeVariants(sc *subtagScanner) bool {
	var seen variantSet
	for {
		sub, ok := sc.peek()
		if !ok || !isVariantSubtag(sub) {
			return true
		}
		if !seen.add(sub) {
			return false
		}
		sc.advance(sub)
	}
}

type variantSet struct {
	small    [8]string
	smallLen int
	large    map[string]struct{}
}

func (vs *variantSet) add(sub string) bool {
	if vs.large != nil {
		key := strings.ToLower(sub)
		if _, dup := vs.large[key]; dup {
			return false
		}
		vs.large[key] = struct{}{}
		return true
	}
	for i := range vs.smallLen {
		if strings.EqualFold(vs.small[i], sub) {
			return false
		}
	}
	if vs.smallLen < len(vs.small) {
		vs.small[vs.smallLen] = sub
		vs.smallLen++
		return true
	}
	vs.large = make(map[string]struct{}, vs.smallLen+1)
	for i := range vs.smallLen {
		vs.large[strings.ToLower(vs.small[i])] = struct{}{}
	}
	vs.large[strings.ToLower(sub)] = struct{}{}
	return true
}

func consumeExtensions(sc *subtagScanner) bool {
	var seen uint64
	for {
		sub, ok := sc.peek()
		if !ok || !isExtensionSingleton(sub) {
			return true
		}
		bit := singletonBit(sub[0])
		if seen&bit != 0 {
			return false
		}
		seen |= bit
		sc.advance(sub)

		count := 0
		for {
			esub, ok := sc.peek()
			if !ok || len(esub) < 2 || len(esub) > 8 || !isAllAlphanum(esub) {
				break
			}
			count++
			sc.advance(esub)
		}
		if count == 0 {
			return false
		}
	}
}

func consumePrivateUse(sc *subtagScanner) bool {
	count := 0
	for {
		sub, ok := sc.peek()
		if !ok {
			return count > 0
		}
		if len(sub) < 1 || len(sub) > 8 || !isAllAlphanum(sub) {
			return false
		}
		count++
		sc.advance(sub)
	}
}

type subtagScanner struct {
	s   string
	pos int
}

func (sc *subtagScanner) peek() (string, bool) {
	if sc.pos >= len(sc.s) {
		return "", false
	}
	before, _, _ := strings.Cut(sc.s[sc.pos:], "-")
	return before, true
}

func (sc *subtagScanner) advance(tag string) {
	sc.pos += len(tag)
	if sc.pos < len(sc.s) && sc.s[sc.pos] == '-' {
		sc.pos++
	}
}

func isGrandfatheredLocale(s string) bool {
	if len(s) < 5 || len(s) > 11 {
		return false
	}
	switch s[0] | 0x20 {
	case 'a':
		return strings.EqualFold(s, "art-lojban")
	case 'c':
		return strings.EqualFold(s, "cel-gaulish")
	case 'e':
		return strings.EqualFold(s, "en-GB-oed")
	case 'i':
		return strings.EqualFold(s, "i-ami") ||
			strings.EqualFold(s, "i-bnn") ||
			strings.EqualFold(s, "i-default") ||
			strings.EqualFold(s, "i-enochian") ||
			strings.EqualFold(s, "i-hak") ||
			strings.EqualFold(s, "i-klingon") ||
			strings.EqualFold(s, "i-lux") ||
			strings.EqualFold(s, "i-mingo") ||
			strings.EqualFold(s, "i-navajo") ||
			strings.EqualFold(s, "i-pwn") ||
			strings.EqualFold(s, "i-tao") ||
			strings.EqualFold(s, "i-tay") ||
			strings.EqualFold(s, "i-tsu")
	case 'n':
		return strings.EqualFold(s, "no-bok") || strings.EqualFold(s, "no-nyn")
	case 's':
		return strings.EqualFold(s, "sgn-BE-FR") ||
			strings.EqualFold(s, "sgn-BE-NL") ||
			strings.EqualFold(s, "sgn-CH-DE")
	case 'z':
		return strings.EqualFold(s, "zh-guoyu") ||
			strings.EqualFold(s, "zh-hakka") ||
			strings.EqualFold(s, "zh-min") ||
			strings.EqualFold(s, "zh-min-nan") ||
			strings.EqualFold(s, "zh-xiang")
	default:
		return false
	}
}

func isRegionSubtag(s string) bool {
	if len(s) == 2 {
		return isAllAlpha(s)
	}
	if len(s) == 3 {
		return isAllDigits(s)
	}
	return false
}

func isVariantSubtag(s string) bool {
	if len(s) >= 5 && len(s) <= 8 {
		return isAllAlphanum(s)
	}
	return len(s) == 4 && isDigitASCII(s[0]) && isAllAlphanum(s[1:])
}

func isPrivateUsePrefix(s string) bool {
	return len(s) == 1 && (s[0] == 'x' || s[0] == 'X')
}

func isExtensionSingleton(s string) bool {
	if len(s) != 1 {
		return false
	}
	b := s[0]
	return (isAlphaASCII(b) && b != 'x' && b != 'X') || isDigitASCII(b)
}

func singletonBit(b byte) uint64 {
	if isDigitASCII(b) {
		return uint64(1) << (b - '0')
	}
	return uint64(1) << (10 + (b | 0x20) - 'a')
}

func isLowerASCII(b byte) bool {
	return b >= 'a' && b <= 'z'
}

func isUpperASCII(b byte) bool {
	return b >= 'A' && b <= 'Z'
}

func isAlphaASCII(b byte) bool {
	return isLowerASCII(b) || isUpperASCII(b)
}

func isDigitASCII(b byte) bool {
	return b >= '0' && b <= '9'
}

func isAllAlpha(s string) bool {
	for i := range len(s) {
		if !isAlphaASCII(s[i]) {
			return false
		}
	}
	return true
}

func isAllDigits(s string) bool {
	for i := range len(s) {
		if !isDigitASCII(s[i]) {
			return false
		}
	}
	return true
}

func isAllAlphanum(s string) bool {
	for i := range len(s) {
		if !isAlphaASCII(s[i]) && !isDigitASCII(s[i]) {
			return false
		}
	}
	return true
}
