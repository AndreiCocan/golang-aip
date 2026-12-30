package values

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"

	"github.com/AndreiCocan/golang-aip/aipstatus"
)

// DisplayNameOptions configures [ParseDisplayName], [MustParseDisplayName], and [ValidateDisplayName].
//
// The zero value enforces [DefaultMaxDisplayNameLength] (63 Unicode code points),
// normalizes non-NFC text to NFC before measuring length, permits empty strings,
// attaches no field violation, and uses [DefaultErrorDomain].
// Multiple structs merge left to right: boolean flags combine with logical OR,
// positive MaxLength overwrites earlier values, and non-empty Field and ErrorDomain
// strings validate and overwrite earlier values.
// Negative MaxLength, combining positive MaxLength with DisableMaxLength, combining
// StrictNFC with DisableNFC, blank/invalid Field values, or invalid ASCII ErrorDomain
// values fail with [ErrInvalidOption].
type DisplayNameOptions struct {
	// MaxLength overrides the maximum Unicode code-point count (0 uses [DefaultMaxDisplayNameLength]).
	MaxLength int
	// DisableMaxLength disables the maximum Unicode code-point length check.
	DisableMaxLength bool
	// StrictNFC rejects inputs that are not already in Unicode Normalization Form C with [ErrDisplayNameNotNFC].
	StrictNFC bool
	// DisableNFC disables Unicode NFC normalization and NFC checks.
	DisableNFC bool
	// NonEmpty rejects empty or whitespace-only display names with [ErrInvalidDisplayName].
	NonEmpty bool
	// Field attaches an [aipstatus.BadRequest] violation targeting Field on validation errors when non-empty.
	Field string
	// ErrorDomain overrides [DefaultErrorDomain] on validation errors when non-empty.
	ErrorDomain string
}

// DisplayName is an immutable, validated human-readable display name string.
//
// DisplayName values are comparable and safe for concurrent read access.
// The zero value represents an empty display name ([DisplayName.IsZero] returns true).
type DisplayName struct {
	value string
}

type displayNameConfig struct {
	errCfg           errorConfig
	maxLen           int
	hasMaxLen        bool
	disableMaxLength bool
	strictNFC        bool
	disableNFC       bool
	nonEmpty         bool
}

func applyDisplayNameOptions(cfg *displayNameConfig, o DisplayNameOptions) error {
	if o.MaxLength < 0 {
		return fmt.Errorf("%w: maximum display name length must not be negative", ErrInvalidOption)
	}
	if o.MaxLength > 0 {
		cfg.hasMaxLen = true
		cfg.maxLen = o.MaxLength
	}
	if o.DisableMaxLength {
		cfg.disableMaxLength = true
	}
	if o.StrictNFC {
		cfg.strictNFC = true
	}
	if o.DisableNFC {
		cfg.disableNFC = true
	}
	if o.NonEmpty {
		cfg.nonEmpty = true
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

func buildDisplayNameConfig(opts []DisplayNameOptions) (displayNameConfig, error) {
	cfg := displayNameConfig{
		maxLen: DefaultMaxDisplayNameLength,
	}
	if len(opts) == 1 {
		if err := applyDisplayNameOptions(&cfg, opts[0]); err != nil {
			return displayNameConfig{}, err
		}
	} else if len(opts) > 1 {
		for _, o := range opts {
			if err := applyDisplayNameOptions(&cfg, o); err != nil {
				return displayNameConfig{}, err
			}
		}
	}
	if cfg.hasMaxLen && cfg.disableMaxLength {
		return displayNameConfig{}, fmt.Errorf("%w: MaxLength and DisableMaxLength cannot be combined", ErrInvalidOption)
	}
	if cfg.strictNFC && cfg.disableNFC {
		return displayNameConfig{}, fmt.Errorf("%w: StrictNFC and DisableNFC cannot be combined", ErrInvalidOption)
	}
	return cfg, nil
}

// ParseDisplayName validates and normalizes a display name string.
//
// By default, ParseDisplayName validates UTF-8, normalizes non-NFC Unicode text to NFC
// before counting Unicode code points against [DefaultMaxDisplayNameLength] (63), and
// permits an empty string unless [DisplayNameOptions.NonEmpty] is true.
//
// It returns a plain error wrapping [ErrInvalidOption] for invalid or conflicting options,
// or an [*aipstatus.Error] wrapping [ErrInvalidUTF8], [ErrDisplayNameNotNFC],
// [ErrInvalidDisplayName], or [ErrDisplayNameTooLong] on validation failure.
func ParseDisplayName(s string, opts ...DisplayNameOptions) (DisplayName, error) {
	cfg, err := buildDisplayNameConfig(opts)
	if err != nil {
		return DisplayName{}, err
	}

	i := firstNonASCIIByte(s)
	normalized := s
	var codePoints int

	if i == len(s) {
		codePoints = len(s)
	} else {
		if !utf8.ValidString(s[i:]) {
			return DisplayName{}, cfg.errCfg.invalidUTF8Error()
		}
		switch {
		case cfg.strictNFC:
			if !isNormalizedNFC(s[max(0, i-1):]) {
				return DisplayName{}, cfg.errCfg.newError(ReasonDisplayNameNotNFC, ErrDisplayNameNotNFC, "Display name must be in Unicode Normalization Form C.", nil)
			}
		case !cfg.disableNFC:
			if !isNormalizedNFC(s[max(0, i-1):]) {
				normalized = norm.NFC.String(s)
			}
		}
		codePoints = utf8.RuneCountInString(normalized)
	}

	if cfg.nonEmpty && strings.TrimSpace(normalized) == "" {
		return DisplayName{}, cfg.errCfg.newError(ReasonInvalidDisplayName, ErrInvalidDisplayName, "Display name must not be empty.", nil)
	}
	if !cfg.disableMaxLength && codePoints > cfg.maxLen {
		return DisplayName{}, cfg.errCfg.newError(
			ReasonDisplayNameTooLong,
			ErrDisplayNameTooLong,
			fmt.Sprintf("Display name length %d exceeds maximum %d Unicode code points.", codePoints, cfg.maxLen),
			nil,
		)
	}

	return DisplayName{value: normalized}, nil
}

// MustParseDisplayName calls [ParseDisplayName] and panics if validation fails.
func MustParseDisplayName(s string, opts ...DisplayNameOptions) DisplayName {
	dn, err := ParseDisplayName(s, opts...)
	if err != nil {
		panic(err)
	}
	return dn
}

// ValidateDisplayName validates s according to [ParseDisplayName] rules and discards the parsed value.
func ValidateDisplayName(s string, opts ...DisplayNameOptions) error {
	_, err := ParseDisplayName(s, opts...)
	return err
}

// IsZero reports whether d is empty.
func (d DisplayName) IsZero() bool {
	return d.value == ""
}

// String returns the validated display name string.
func (d DisplayName) String() string {
	return d.value
}

// CodePointLen returns the number of Unicode code points in d.
func (d DisplayName) CodePointLen() int {
	return utf8.RuneCountInString(d.value)
}

// MarshalText implements [encoding.TextMarshaler], encoding d as UTF-8 bytes
// or empty bytes for the zero value.
func (d DisplayName) MarshalText() ([]byte, error) {
	if d.IsZero() {
		return []byte(""), nil
	}
	return []byte(d.value), nil
}

// UnmarshalText implements [encoding.TextUnmarshaler], decoding a display name with
// default [ParseDisplayName] rules or empty text into the zero value.
func (d *DisplayName) UnmarshalText(text []byte) error {
	if d == nil {
		return errorConfig{}.newError(ReasonInvalidDisplayName, ErrInvalidDisplayName, "Cannot unmarshal into nil DisplayName.", nil)
	}
	if len(text) == 0 {
		*d = DisplayName{}
		return nil
	}
	parsed, err := ParseDisplayName(string(text))
	if err != nil {
		return err
	}
	*d = parsed
	return nil
}

func firstNonASCIIByte(s string) int {
	for i := range len(s) {
		if s[i] >= utf8.RuneSelf {
			return i
		}
	}
	return len(s)
}

func isNormalizedNFC(s string) bool {
	n := norm.NFC.QuickSpanString(s)
	if n == len(s) {
		return true
	}
	return norm.NFC.IsNormalString(s[n:])
}

// AnnotationOptions configures [ValidateAnnotationKey] and [ValidateAnnotations].
//
// The zero value enforces [MaxAnnotationBytes] (256 KiB total UTF-8 byte budget
// across keys and values), requires dot-namespaced DNS-1123 prefixes, attaches no
// field violation, and uses [DefaultErrorDomain].
// Multiple structs merge left to right: boolean flags combine with logical OR,
// positive MaxBytes overwrites earlier values, and non-empty Field and ErrorDomain
// strings validate and overwrite earlier values.
// Negative MaxBytes, blank/invalid Field values, or invalid ASCII ErrorDomain
// values fail with [ErrInvalidOption].
type AnnotationOptions struct {
	// MaxBytes overrides the maximum combined UTF-8 byte length of all keys and values (0 uses [MaxAnnotationBytes]).
	MaxBytes int
	// DisableDotNamespacedKeys permits bare keys and single-label prefixes while still enforcing key syntax and length limits.
	DisableDotNamespacedKeys bool
	// Field attaches an [aipstatus.BadRequest] violation targeting Field on validation errors when non-empty.
	Field string
	// ErrorDomain overrides [DefaultErrorDomain] on validation errors when non-empty.
	ErrorDomain string
}

type annotationConfig struct {
	errCfg                   errorConfig
	disableDotNamespacedKeys bool
	maxBytes                 int
}

func applyAnnotationOptions(cfg *annotationConfig, o AnnotationOptions) error {
	if o.MaxBytes < 0 {
		return fmt.Errorf("%w: maximum annotation bytes must not be negative", ErrInvalidOption)
	}
	if o.MaxBytes > 0 {
		cfg.maxBytes = o.MaxBytes
	}
	if o.DisableDotNamespacedKeys {
		cfg.disableDotNamespacedKeys = true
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

func buildAnnotationConfig(opts []AnnotationOptions) (annotationConfig, error) {
	cfg := annotationConfig{
		maxBytes: MaxAnnotationBytes,
	}
	if len(opts) == 0 {
		return cfg, nil
	}
	if len(opts) == 1 {
		if err := applyAnnotationOptions(&cfg, opts[0]); err != nil {
			return annotationConfig{}, err
		}
		return cfg, nil
	}
	for _, o := range opts {
		if err := applyAnnotationOptions(&cfg, o); err != nil {
			return annotationConfig{}, err
		}
	}
	return cfg, nil
}

type annotationKeyFailure uint8

const (
	annotationKeyOK annotationKeyFailure = iota
	annotationKeyInvalidUTF8
	annotationKeyInvalidSyntax
	annotationKeyMissingDotNamespace
)

// ValidateAnnotationKey validates a single Kubernetes-compatible annotation key.
//
// By default, keys must use the form "<prefix>/<name>" where <prefix> is a valid
// lowercase DNS-1123 subdomain of at most [MaxAnnotationPrefixLength] (253) bytes containing
// at least one "." and <name> is 1 to [MaxAnnotationNameLength] (63) ASCII characters matching
// [A-Za-z0-9] at both ends with [A-Za-z0-9._-] allowed internally.
// Setting [AnnotationOptions.DisableDotNamespacedKeys] permits unprefixed keys and single-label prefixes.
//
// It returns a plain error wrapping [ErrInvalidOption] for invalid options, or an
// [*aipstatus.Error] wrapping [ErrInvalidUTF8] or [ErrInvalidAnnotationKey] on validation failure.
func ValidateAnnotationKey(key string, opts ...AnnotationOptions) error {
	cfg, err := buildAnnotationConfig(opts)
	if err != nil {
		return err
	}
	switch checkAnnotationKey(key, cfg.disableDotNamespacedKeys) {
	case annotationKeyOK:
		return nil
	case annotationKeyInvalidUTF8:
		return cfg.errCfg.invalidUTF8Error()
	case annotationKeyMissingDotNamespace:
		return cfg.errCfg.newError(
			ReasonInvalidAnnotationKey,
			ErrInvalidAnnotationKey,
			fmt.Sprintf("Annotation key %q must include a dot-namespaced prefix.", key),
			map[string]string{"annotation_key": key},
		)
	default:
		return cfg.errCfg.newError(
			ReasonInvalidAnnotationKey,
			ErrInvalidAnnotationKey,
			fmt.Sprintf("Invalid annotation key %q.", key),
			map[string]string{"annotation_key": key},
		)
	}
}

// ValidateAnnotations validates all keys, UTF-8 values, and total UTF-8 byte budget
// (sum of len(k)+len(v) <= [MaxAnnotationBytes] by default) of an annotations map.
//
// Valid maps allocate zero heap memory. When multiple entries fail key or value validation,
// ValidateAnnotations deterministically reports the lexicographically smallest failing key.
//
// It returns a plain error wrapping [ErrInvalidOption] for invalid options, or an
// [*aipstatus.Error] wrapping [ErrInvalidUTF8], [ErrInvalidAnnotationKey], or
// [ErrAnnotationsTooLarge] on validation failure.
func ValidateAnnotations(annotations map[string]string, opts ...AnnotationOptions) error {
	cfg, err := buildAnnotationConfig(opts)
	if err != nil {
		return err
	}

	var totalBytes int
	var exceeded bool
	hasBad := false
	var badKey string
	var badKeyStatus annotationKeyFailure
	var badValueUTF8 bool

	for k, v := range annotations {
		keyStatus := checkAnnotationKey(k, cfg.disableDotNamespacedKeys)
		valInvalidUTF8 := !utf8.ValidString(v)
		if keyStatus != annotationKeyOK || valInvalidUTF8 {
			if !hasBad || k < badKey {
				hasBad = true
				badKey = k
				badKeyStatus = keyStatus
				badValueUTF8 = valInvalidUTF8
			}
		}
		if !exceeded {
			var ok bool
			totalBytes, ok = addAnnotationBytes(totalBytes, cfg.maxBytes, len(k), len(v))
			exceeded = !ok
		}
	}

	if hasBad {
		if badKeyStatus == annotationKeyInvalidUTF8 {
			return cfg.errCfg.invalidUTF8Error()
		}
		if badKeyStatus == annotationKeyMissingDotNamespace {
			return cfg.errCfg.newError(
				ReasonInvalidAnnotationKey,
				ErrInvalidAnnotationKey,
				fmt.Sprintf("Annotation key %q must include a dot-namespaced prefix.", badKey),
				map[string]string{"annotation_key": badKey},
			)
		}
		if badKeyStatus != annotationKeyOK {
			return cfg.errCfg.newError(
				ReasonInvalidAnnotationKey,
				ErrInvalidAnnotationKey,
				fmt.Sprintf("Invalid annotation key %q.", badKey),
				map[string]string{"annotation_key": badKey},
			)
		}
		if badValueUTF8 {
			return cfg.errCfg.newError(
				ReasonInvalidUTF8,
				ErrInvalidUTF8,
				fmt.Sprintf("Annotation value for key %q must be valid UTF-8.", badKey),
				map[string]string{"annotation_key": badKey},
			)
		}
	}

	if exceeded {
		return cfg.errCfg.newError(
			ReasonAnnotationsTooLarge,
			ErrAnnotationsTooLarge,
			fmt.Sprintf("Total annotations size exceeds maximum %d bytes.", cfg.maxBytes),
			nil,
		)
	}

	return nil
}

func addAnnotationBytes(total, maxBytes, keyLen, valLen int) (int, bool) {
	rem := maxBytes - total
	if keyLen > rem || valLen > rem-keyLen {
		return total, false
	}
	return total + keyLen + valLen, true
}

func checkAnnotationKey(key string, disableDotNamespace bool) annotationKeyFailure {
	if !utf8.ValidString(key) {
		return annotationKeyInvalidUTF8
	}
	if key == "" {
		return annotationKeyInvalidSyntax
	}

	prefix, name, hasSlash := strings.Cut(key, "/")
	if !hasSlash {
		if !isValidAnnotationName(key) {
			return annotationKeyInvalidSyntax
		}
		if !disableDotNamespace {
			return annotationKeyMissingDotNamespace
		}
		return annotationKeyOK
	}

	if strings.IndexByte(name, '/') >= 0 {
		return annotationKeyInvalidSyntax
	}
	if !isValidDNS1123Subdomain(prefix) || !isValidAnnotationName(name) {
		return annotationKeyInvalidSyntax
	}
	if !disableDotNamespace && strings.IndexByte(prefix, '.') < 0 {
		return annotationKeyMissingDotNamespace
	}
	return annotationKeyOK
}

func isValidAnnotationName(name string) bool {
	n := len(name)
	if n == 0 || n > MaxAnnotationNameLength {
		return false
	}
	if !isASCIIAlnum(name[0]) || !isASCIIAlnum(name[n-1]) {
		return false
	}
	for i := 1; i < n-1; i++ {
		b := name[i]
		if !isASCIIAlnum(b) && b != '-' && b != '_' && b != '.' {
			return false
		}
	}
	return true
}

func isValidDNS1123Subdomain(prefix string) bool {
	n := len(prefix)
	if n == 0 || n > MaxAnnotationPrefixLength {
		return false
	}
	rem := prefix
	for {
		label, after, hasDot := strings.Cut(rem, ".")
		if !isValidDNS1123Label(label) {
			return false
		}
		if !hasDot {
			return true
		}
		rem = after
	}
}

func isValidDNS1123Label(label string) bool {
	n := len(label)
	if n == 0 || n > MaxAnnotationNameLength {
		return false
	}
	if !isLowerASCIIAlnum(label[0]) || !isLowerASCIIAlnum(label[n-1]) {
		return false
	}
	for i := 1; i < n-1; i++ {
		b := label[i]
		if !isLowerASCIIAlnum(b) && b != '-' {
			return false
		}
	}
	return true
}

func isASCIIAlnum(b byte) bool {
	return isASCIILetter(b) || isASCIIDigit(b)
}

func isLowerASCIIAlnum(b byte) bool {
	return isASCIILower(b) || isASCIIDigit(b)
}

// Quantity constrains numeric quantity types to signed integers and floating-point numbers.
type Quantity interface {
	~int | ~int8 | ~int16 | ~int32 | ~int64 | ~float32 | ~float64
}

// QuantityOptions configures [ValidateQuantity].
//
// The zero value rejects negative and non-finite quantities, applies no explicit
// Min or Max bounds, attaches no field violation, and uses [DefaultErrorDomain].
// Multiple structs merge left to right: boolean flags combine with logical OR,
// non-zero finite Min and Max bounds overwrite earlier values, and non-empty Field
// and ErrorDomain strings validate and overwrite earlier values.
// Non-finite Min or Max, negative bounds without AllowNegative, Min > Max,
// blank/invalid Field values, or invalid ASCII ErrorDomain values fail with
// [ErrInvalidOption].
type QuantityOptions[T Quantity] struct {
	// AllowNegative permits negative quantities and negative Min or Max bounds.
	AllowNegative bool
	// Min sets an inclusive lower bound when non-zero.
	Min T
	// Max sets an inclusive upper bound when non-zero.
	Max T
	// Field attaches an [aipstatus.BadRequest] violation targeting Field on validation errors when non-empty.
	Field string
	// ErrorDomain overrides [DefaultErrorDomain] on validation errors when non-empty.
	ErrorDomain string
}

func isNonFinite[T Quantity](v T) bool {
	f := float64(v)
	return math.IsNaN(f) || math.IsInf(f, 0)
}

type quantityConfig[T Quantity] struct {
	errCfg        errorConfig
	allowNegative bool
	hasMin        bool
	hasMax        bool
	minVal        T
	maxVal        T
}

func applyQuantityOptions[T Quantity](cfg *quantityConfig[T], o QuantityOptions[T]) error {
	if o.AllowNegative {
		cfg.allowNegative = true
	}
	if isNonFinite(o.Min) {
		return fmt.Errorf("%w: minimum quantity must be finite", ErrInvalidOption)
	}
	if o.Min != 0 {
		cfg.hasMin = true
		cfg.minVal = o.Min
	}
	if isNonFinite(o.Max) {
		return fmt.Errorf("%w: maximum quantity must be finite", ErrInvalidOption)
	}
	if o.Max != 0 {
		cfg.hasMax = true
		cfg.maxVal = o.Max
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

func buildQuantityConfig[T Quantity](opts []QuantityOptions[T]) (quantityConfig[T], error) {
	var cfg quantityConfig[T]
	if len(opts) == 1 {
		if err := applyQuantityOptions(&cfg, opts[0]); err != nil {
			return quantityConfig[T]{}, err
		}
	} else if len(opts) > 1 {
		for _, o := range opts {
			if err := applyQuantityOptions(&cfg, o); err != nil {
				return quantityConfig[T]{}, err
			}
		}
	}
	if !cfg.allowNegative && ((cfg.hasMin && cfg.minVal < 0) || (cfg.hasMax && cfg.maxVal < 0)) {
		return quantityConfig[T]{}, fmt.Errorf("%w: negative quantity bound requires AllowNegative", ErrInvalidOption)
	}
	if cfg.hasMin && cfg.hasMax && cfg.minVal > cfg.maxVal {
		return quantityConfig[T]{}, fmt.Errorf("%w: minimum quantity must not exceed maximum quantity", ErrInvalidOption)
	}
	return cfg, nil
}

// ValidateQuantity checks that v is finite (unconditionally rejecting NaN and ±Inf),
// non-negative (unless [QuantityOptions.AllowNegative] is true), and within any
// configured [QuantityOptions.Min] and [QuantityOptions.Max] bounds.
//
// It returns a plain error wrapping [ErrInvalidOption] for invalid or conflicting options,
// or an [*aipstatus.Error] wrapping [ErrInvalidQuantity] on validation failure.
func ValidateQuantity[T Quantity](v T, opts ...QuantityOptions[T]) error {
	cfg, err := buildQuantityConfig(opts)
	if err != nil {
		return err
	}

	if isNonFinite(v) {
		return cfg.errCfg.newError(ReasonInvalidQuantity, ErrInvalidQuantity, "Quantity must be a finite number.", nil)
	}
	if !cfg.allowNegative && v < 0 {
		return cfg.errCfg.newError(ReasonInvalidQuantity, ErrInvalidQuantity, "Quantity must not be negative.", nil)
	}
	if cfg.hasMin && v < cfg.minVal {
		return cfg.errCfg.newError(ReasonInvalidQuantity, ErrInvalidQuantity, "Quantity is less than the configured minimum.", nil)
	}
	if cfg.hasMax && v > cfg.maxVal {
		return cfg.errCfg.newError(ReasonInvalidQuantity, ErrInvalidQuantity, "Quantity exceeds the configured maximum.", nil)
	}
	return nil
}

// RepeatedOptions configures [ValidateRepeated], [AddElement], and [RemoveElement].
//
// The zero value permits empty slices, enforces [DefaultMaxRepeatedItems] (100),
// attaches no field violation, and uses [DefaultErrorDomain].
// Multiple structs merge left to right: boolean flags combine with logical OR,
// positive MinItems and MaxItems overwrite earlier values, and non-empty Field and
// ErrorDomain strings validate and overwrite earlier values.
// Negative MinItems or MaxItems, combining positive MaxItems with DisableMaxItems,
// MinItems exceeding MaxItems (when enabled), blank/invalid Field values, or invalid
// ASCII ErrorDomain values fail with [ErrInvalidOption].
type RepeatedOptions struct {
	// MinItems sets the minimum required element count (0 permits empty slices unless NonEmpty is true).
	MinItems int
	// MaxItems overrides the maximum element count (0 uses [DefaultMaxRepeatedItems]).
	MaxItems int
	// DisableMaxItems disables the upper bound on element count.
	DisableMaxItems bool
	// NonEmpty requires at least 1 element.
	NonEmpty bool
	// Field attaches an [aipstatus.BadRequest] violation targeting Field on validation errors when non-empty.
	Field string
	// ErrorDomain overrides [DefaultErrorDomain] on validation errors when non-empty.
	ErrorDomain string
}

type repeatedConfig struct {
	errCfg          errorConfig
	minItems        int
	maxItems        int
	hasMax          bool
	disableMaxItems bool
	nonEmpty        bool
}

func applyRepeatedOptions(cfg *repeatedConfig, o RepeatedOptions) error {
	if o.MinItems < 0 {
		return fmt.Errorf("%w: minimum items must not be negative", ErrInvalidOption)
	}
	if o.MinItems > 0 {
		cfg.minItems = o.MinItems
	}
	if o.MaxItems < 0 {
		return fmt.Errorf("%w: maximum items must not be negative", ErrInvalidOption)
	}
	if o.MaxItems > 0 {
		cfg.hasMax = true
		cfg.maxItems = o.MaxItems
	}
	if o.DisableMaxItems {
		cfg.disableMaxItems = true
	}
	if o.NonEmpty {
		cfg.nonEmpty = true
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

func buildRepeatedConfig(opts []RepeatedOptions) (repeatedConfig, error) {
	cfg := repeatedConfig{
		maxItems: DefaultMaxRepeatedItems,
	}
	if len(opts) == 1 {
		if err := applyRepeatedOptions(&cfg, opts[0]); err != nil {
			return repeatedConfig{}, err
		}
	} else if len(opts) > 1 {
		for _, o := range opts {
			if err := applyRepeatedOptions(&cfg, o); err != nil {
				return repeatedConfig{}, err
			}
		}
	}
	if cfg.hasMax && cfg.disableMaxItems {
		return repeatedConfig{}, fmt.Errorf("%w: MaxItems and DisableMaxItems cannot be combined", ErrInvalidOption)
	}
	if cfg.nonEmpty && cfg.minItems < 1 {
		cfg.minItems = 1
	}
	if !cfg.disableMaxItems && cfg.minItems > cfg.maxItems {
		return repeatedConfig{}, fmt.Errorf("%w: minimum items must not exceed maximum items", ErrInvalidOption)
	}
	return cfg, nil
}

// ValidateRepeated checks that len(items) satisfies configured minimum and maximum item bounds
// (default maximum [DefaultMaxRepeatedItems]).
//
// It returns a plain error wrapping [ErrInvalidOption] for invalid or conflicting options,
// or an [*aipstatus.Error] wrapping [ErrInvalidRepeatedField] on validation failure.
func ValidateRepeated[S ~[]E, E any](items S, opts ...RepeatedOptions) error {
	cfg, err := buildRepeatedConfig(opts)
	if err != nil {
		return err
	}
	n := len(items)
	if n < cfg.minItems {
		return cfg.errCfg.newError(
			ReasonInvalidRepeatedField,
			ErrInvalidRepeatedField,
			fmt.Sprintf("Repeated field has %d items, fewer than minimum %d.", n, cfg.minItems),
			nil,
		)
	}
	if !cfg.disableMaxItems && n > cfg.maxItems {
		return cfg.errCfg.newError(
			ReasonInvalidRepeatedField,
			ErrInvalidRepeatedField,
			fmt.Sprintf("Repeated field has %d items, exceeding maximum %d.", n, cfg.maxItems),
			nil,
		)
	}
	return nil
}

// AddElement returns a freshly allocated slice containing all elements of items followed by elem,
// never mutating the caller's backing slice in place.
//
// If elem is already present in items, AddElement returns an [*aipstatus.Error] with code
// [aipstatus.CodeAlreadyExists], reason [ReasonElementAlreadyExists], and cause [ErrElementAlreadyExists].
// If the resulting slice length violates configured item bounds, it returns [ErrInvalidRepeatedField].
// Invalid options return a plain error wrapping [ErrInvalidOption].
func AddElement[T comparable](items []T, elem T, opts ...RepeatedOptions) ([]T, error) {
	cfg, err := buildRepeatedConfig(opts)
	if err != nil {
		return nil, err
	}
	if slices.Contains(items, elem) {
		return nil, cfg.errCfg.newCodeError(
			aipstatus.CodeAlreadyExists,
			ReasonElementAlreadyExists,
			ErrElementAlreadyExists,
			"Element already exists in repeated field.",
			nil,
		)
	}
	nextLen := len(items) + 1
	if !cfg.disableMaxItems && nextLen > cfg.maxItems {
		return nil, cfg.errCfg.newError(
			ReasonInvalidRepeatedField,
			ErrInvalidRepeatedField,
			fmt.Sprintf("Adding element would produce %d items, exceeding maximum %d.", nextLen, cfg.maxItems),
			nil,
		)
	}
	if nextLen < cfg.minItems {
		return nil, cfg.errCfg.newError(
			ReasonInvalidRepeatedField,
			ErrInvalidRepeatedField,
			fmt.Sprintf("Adding element would produce %d items, fewer than minimum %d.", nextLen, cfg.minItems),
			nil,
		)
	}
	out := make([]T, nextLen)
	copy(out, items)
	out[len(items)] = elem
	return out, nil
}

// RemoveElement returns a freshly allocated slice with the first occurrence of elem removed
// from items, never mutating the caller's backing slice in place.
//
// If elem is absent from items, RemoveElement returns an [*aipstatus.Error] with code
// [aipstatus.CodeNotFound], reason [ReasonElementNotFound], and cause [ErrElementNotFound].
// If the resulting slice length violates configured item bounds, it returns [ErrInvalidRepeatedField].
// Invalid options return a plain error wrapping [ErrInvalidOption].
func RemoveElement[T comparable](items []T, elem T, opts ...RepeatedOptions) ([]T, error) {
	cfg, err := buildRepeatedConfig(opts)
	if err != nil {
		return nil, err
	}
	idx := slices.Index(items, elem)
	if idx < 0 {
		return nil, cfg.errCfg.newCodeError(
			aipstatus.CodeNotFound,
			ReasonElementNotFound,
			ErrElementNotFound,
			"Element not found in repeated field.",
			nil,
		)
	}
	nextLen := len(items) - 1
	if nextLen < cfg.minItems {
		return nil, cfg.errCfg.newError(
			ReasonInvalidRepeatedField,
			ErrInvalidRepeatedField,
			fmt.Sprintf("Removing element would leave %d items, fewer than minimum %d.", nextLen, cfg.minItems),
			nil,
		)
	}
	if !cfg.disableMaxItems && nextLen > cfg.maxItems {
		return nil, cfg.errCfg.newError(
			ReasonInvalidRepeatedField,
			ErrInvalidRepeatedField,
			fmt.Sprintf("Removing element would leave %d items, exceeding maximum %d.", nextLen, cfg.maxItems),
			nil,
		)
	}
	out := make([]T, nextLen)
	copy(out[:idx], items[:idx])
	copy(out[idx:], items[idx+1:])
	return out, nil
}
