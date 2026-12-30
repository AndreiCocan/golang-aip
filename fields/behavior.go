package fields

import (
	"fmt"
	"strconv"
	"strings"
)

// Behavior is a bitmask of field behavior flags describing how a resource field
// participates in create, update, and read operations.
type Behavior uint8

const (
	// BehaviorUnspecified indicates no explicit field behavior flags are set.
	BehaviorUnspecified Behavior = 0
	// BehaviorOptional indicates a field is optional on input.
	BehaviorOptional Behavior = 1 << (iota - 1)
	// BehaviorRequired indicates a field must hold a non-empty value on input.
	BehaviorRequired
	// BehaviorOutputOnly indicates a field is server-populated and ignored on input.
	BehaviorOutputOnly
	// BehaviorInputOnly indicates a field is accepted on input and omitted from responses.
	BehaviorInputOnly
	// BehaviorImmutable indicates a field cannot be modified after resource creation.
	BehaviorImmutable
	// BehaviorUnorderedList indicates a repeated field whose element order is not guaranteed.
	BehaviorUnorderedList
	// BehaviorIdentifier indicates the resource's primary identifier field.
	BehaviorIdentifier
)

const allValidBehaviors = BehaviorOptional |
	BehaviorRequired |
	BehaviorOutputOnly |
	BehaviorInputOnly |
	BehaviorImmutable |
	BehaviorUnorderedList |
	BehaviorIdentifier

type behaviorNameEntry struct {
	flag Behavior
	name string
}

var behaviorNames = [7]behaviorNameEntry{
	{flag: BehaviorOptional, name: "OPTIONAL"},
	{flag: BehaviorRequired, name: "REQUIRED"},
	{flag: BehaviorOutputOnly, name: "OUTPUT_ONLY"},
	{flag: BehaviorInputOnly, name: "INPUT_ONLY"},
	{flag: BehaviorImmutable, name: "IMMUTABLE"},
	{flag: BehaviorUnorderedList, name: "UNORDERED_LIST"},
	{flag: BehaviorIdentifier, name: "IDENTIFIER"},
}

// ParseBehavior parses an exact canonical UPPER_SNAKE_CASE field behavior name
// (such as "REQUIRED", "OUTPUT_ONLY", or "UNSPECIFIED").
// It returns an error wrapping [ErrInvalidBehavior] when name is not recognized.
func ParseBehavior(name string) (Behavior, error) {
	switch name {
	case "UNSPECIFIED", "FIELD_BEHAVIOR_UNSPECIFIED":
		return BehaviorUnspecified, nil
	case "OPTIONAL":
		return BehaviorOptional, nil
	case "REQUIRED":
		return BehaviorRequired, nil
	case "OUTPUT_ONLY":
		return BehaviorOutputOnly, nil
	case "INPUT_ONLY":
		return BehaviorInputOnly, nil
	case "IMMUTABLE":
		return BehaviorImmutable, nil
	case "UNORDERED_LIST":
		return BehaviorUnorderedList, nil
	case "IDENTIFIER":
		return BehaviorIdentifier, nil
	default:
		return BehaviorUnspecified, fmt.Errorf("%w: unknown field behavior %q", ErrInvalidBehavior, name)
	}
}

// Has reports whether b contains every flag bit set in flag.
// When flag is [BehaviorUnspecified], Has reports whether b equals [BehaviorUnspecified].
func (b Behavior) Has(flag Behavior) bool {
	if flag == BehaviorUnspecified {
		return b == BehaviorUnspecified
	}
	return b&flag == flag
}

// Validate verifies that b contains only defined behavior bits and no conflicting
// flag combinations. It returns an error wrapping [ErrInvalidBehavior] on failure.
func (b Behavior) Validate() error {
	if unknown := b &^ allValidBehaviors; unknown != 0 {
		return fmt.Errorf("%w: unknown behavior bits 0x%02x", ErrInvalidBehavior, uint8(unknown))
	}
	if b.Has(BehaviorRequired) && b.Has(BehaviorOptional) {
		return fmt.Errorf("%w: REQUIRED and OPTIONAL cannot be combined", ErrInvalidBehavior)
	}
	if b.Has(BehaviorOutputOnly) {
		if b.Has(BehaviorInputOnly) {
			return fmt.Errorf("%w: OUTPUT_ONLY and INPUT_ONLY cannot be combined", ErrInvalidBehavior)
		}
		if b.Has(BehaviorRequired) {
			return fmt.Errorf("%w: OUTPUT_ONLY and REQUIRED cannot be combined", ErrInvalidBehavior)
		}
		if b.Has(BehaviorOptional) {
			return fmt.Errorf("%w: OUTPUT_ONLY and OPTIONAL cannot be combined", ErrInvalidBehavior)
		}
		if b.Has(BehaviorIdentifier) {
			return fmt.Errorf("%w: OUTPUT_ONLY and IDENTIFIER cannot be combined", ErrInvalidBehavior)
		}
	}
	if b.Has(BehaviorIdentifier) {
		if b.Has(BehaviorInputOnly) {
			return fmt.Errorf("%w: IDENTIFIER and INPUT_ONLY cannot be combined", ErrInvalidBehavior)
		}
		if b.Has(BehaviorRequired) {
			return fmt.Errorf("%w: IDENTIFIER and REQUIRED cannot be combined", ErrInvalidBehavior)
		}
		if b.Has(BehaviorOptional) {
			return fmt.Errorf("%w: IDENTIFIER and OPTIONAL cannot be combined", ErrInvalidBehavior)
		}
		if b.Has(BehaviorUnorderedList) {
			return fmt.Errorf("%w: IDENTIFIER and UNORDERED_LIST cannot be combined", ErrInvalidBehavior)
		}
	}
	return nil
}

// IsWritableOnCreate reports whether a valid field behavior accepts user input during
// resource creation (excluding [BehaviorOutputOnly] and [BehaviorIdentifier]).
func (b Behavior) IsWritableOnCreate() bool {
	if b.Validate() != nil {
		return false
	}
	return !b.Has(BehaviorOutputOnly) && !b.Has(BehaviorIdentifier)
}

// IsWritableOnUpdate reports whether a valid field behavior accepts user mutation during
// resource updates (excluding [BehaviorOutputOnly], [BehaviorImmutable], and [BehaviorIdentifier]).
func (b Behavior) IsWritableOnUpdate() bool {
	if b.Validate() != nil {
		return false
	}
	return !b.Has(BehaviorOutputOnly) && !b.Has(BehaviorImmutable) && !b.Has(BehaviorIdentifier)
}

// IsReadable reports whether a valid field behavior may be returned in responses
// (excluding [BehaviorInputOnly]).
func (b Behavior) IsReadable() bool {
	if b.Validate() != nil {
		return false
	}
	return !b.Has(BehaviorInputOnly)
}

// String formats b as pipe-separated canonical behavior names, "UNSPECIFIED" when zero,
// or includes "BEHAVIOR(0x...)" for any unrecognized bits.
func (b Behavior) String() string {
	if b == BehaviorUnspecified {
		return "UNSPECIFIED"
	}
	var sb strings.Builder
	for _, entry := range behaviorNames {
		if b&entry.flag != 0 {
			if sb.Len() > 0 {
				sb.WriteByte('|')
			}
			sb.WriteString(entry.name)
		}
	}
	if unknown := b &^ allValidBehaviors; unknown != 0 {
		if sb.Len() > 0 {
			sb.WriteByte('|')
		}
		sb.WriteString("BEHAVIOR(0x")
		sb.WriteString(strconv.FormatUint(uint64(unknown), 16))
		sb.WriteByte(')')
	}
	return sb.String()
}
