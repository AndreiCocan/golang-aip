package lifecycle

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

// Transition defines a single allowed directed state transition from From to To.
type Transition[S comparable] struct {
	// From is the source state of the transition.
	From S
	// To is the destination state of the transition.
	To S
}

// StateMachineOptions configures [NewStateMachine] and [MustNewStateMachine].
// The zero value registers no active or terminal sets, uses [fmt.Sprint] for state names,
// and disallows the zero value of S.
type StateMachineOptions[S comparable] struct {
	// ActiveStates marks transitional states that are expected to resolve to a resting state.
	// Cannot overlap with TerminalStates or contain the zero value unless AllowUnspecified is true.
	ActiveStates []S
	// TerminalStates marks terminal states that cannot have outgoing transitions.
	// Cannot overlap with ActiveStates or contain the zero value unless AllowUnspecified is true.
	TerminalStates []S
	// StateNames maps states to display names used in structured error messages and metadata.
	// Every provided name must be non-empty valid UTF-8.
	StateNames map[S]string
	// AllowUnspecified permits the zero value of S in transitions, active/terminal sets, and [StateMachine.ValidateOutput].
	AllowUnspecified bool
}

type stateMachineConfig[S comparable] struct {
	active           map[S]struct{}
	terminal         map[S]struct{}
	names            map[S]string
	allowUnspecified bool
}

// StateMachine is an immutable, validated directed graph of allowed resource lifecycle
// state transitions along with active, resting, and terminal state classification.
//
// StateMachine instances are safe for concurrent read access, and all query and validation
// methods are safe to call on a nil receiver.
type StateMachine[S comparable] struct {
	transitions      map[S]map[S]struct{}
	known            map[S]struct{}
	active           map[S]struct{}
	terminal         map[S]struct{}
	names            map[S]string
	allowUnspecified bool
}

func resolveStateMachineConfig[S comparable](opts []StateMachineOptions[S]) (stateMachineConfig[S], error) {
	if len(opts) > 1 {
		return stateMachineConfig[S]{}, fmt.Errorf("%w: at most one StateMachineOptions may be provided", ErrInvalidOption)
	}
	var cfg stateMachineConfig[S]
	if len(opts) == 0 {
		return cfg, nil
	}
	o := opts[0]
	cfg.allowUnspecified = o.AllowUnspecified

	if len(o.ActiveStates) > 0 {
		cfg.active = make(map[S]struct{}, len(o.ActiveStates))
		for _, s := range o.ActiveStates {
			cfg.active[s] = struct{}{}
		}
	}
	if len(o.TerminalStates) > 0 {
		cfg.terminal = make(map[S]struct{}, len(o.TerminalStates))
		for _, s := range o.TerminalStates {
			cfg.terminal[s] = struct{}{}
		}
	}
	if len(o.StateNames) > 0 {
		cfg.names = make(map[S]string, len(o.StateNames))
		for state, name := range o.StateNames {
			if !utf8.ValidString(name) || strings.TrimSpace(name) == "" {
				return stateMachineConfig[S]{}, fmt.Errorf("%w: state name must be non-empty valid UTF-8", ErrInvalidOption)
			}
			cfg.names[state] = name
		}
	}
	return cfg, nil
}

// NewStateMachine validates transitions and opts and constructs an immutable [StateMachine].
//
// It returns an error wrapping [ErrInvalidOption] if more than one [StateMachineOptions] is
// supplied, if any state name is empty or invalid UTF-8, if the zero state is used without
// [StateMachineOptions.AllowUnspecified], if any state is marked both active and terminal,
// or if any terminal state has an outgoing transition.
func NewStateMachine[S comparable](transitions []Transition[S], opts ...StateMachineOptions[S]) (*StateMachine[S], error) {
	cfg, err := resolveStateMachineConfig(opts)
	if err != nil {
		return nil, err
	}

	if err := validateStateMachineConfig(cfg); err != nil {
		return nil, err
	}

	adj, known, err := buildStateMachineGraph(transitions, cfg)
	if err != nil {
		return nil, err
	}

	return &StateMachine[S]{
		transitions:      adj,
		known:            known,
		active:           cfg.active,
		terminal:         cfg.terminal,
		names:            cfg.names,
		allowUnspecified: cfg.allowUnspecified,
	}, nil
}

func validateStateMachineConfig[S comparable](cfg stateMachineConfig[S]) error {
	var zero S
	if !cfg.allowUnspecified {
		if _, ok := cfg.active[zero]; ok {
			return fmt.Errorf("%w: unspecified zero state cannot be active without AllowUnspecified", ErrInvalidOption)
		}
		if _, ok := cfg.terminal[zero]; ok {
			return fmt.Errorf("%w: unspecified zero state cannot be terminal without AllowUnspecified", ErrInvalidOption)
		}
	}

	for s := range cfg.active {
		if _, ok := cfg.terminal[s]; ok {
			return fmt.Errorf("%w: state %v cannot be both active and terminal", ErrInvalidOption, s)
		}
	}
	return nil
}

func buildStateMachineGraph[S comparable](transitions []Transition[S], cfg stateMachineConfig[S]) (map[S]map[S]struct{}, map[S]struct{}, error) {
	var zero S
	adj := make(map[S]map[S]struct{}, len(transitions))
	known := make(map[S]struct{}, len(transitions)+len(cfg.active)+len(cfg.terminal))

	for s := range cfg.active {
		known[s] = struct{}{}
	}
	for s := range cfg.terminal {
		known[s] = struct{}{}
	}
	for s := range cfg.names {
		if s != zero || cfg.allowUnspecified {
			known[s] = struct{}{}
		}
	}

	for _, tr := range transitions {
		if !cfg.allowUnspecified && (tr.From == zero || tr.To == zero) {
			return nil, nil, fmt.Errorf("%w: transition cannot reference unspecified zero state without AllowUnspecified", ErrInvalidOption)
		}
		if _, isTerm := cfg.terminal[tr.From]; isTerm {
			return nil, nil, fmt.Errorf("%w: terminal state %v cannot have outgoing transitions", ErrInvalidOption, tr.From)
		}
		if adj[tr.From] == nil {
			adj[tr.From] = make(map[S]struct{})
		}
		adj[tr.From][tr.To] = struct{}{}
		known[tr.From] = struct{}{}
		known[tr.To] = struct{}{}
	}
	return adj, known, nil
}

// MustNewStateMachine calls [NewStateMachine] and panics if construction fails.
func MustNewStateMachine[S comparable](transitions []Transition[S], opts ...StateMachineOptions[S]) *StateMachine[S] {
	m, err := NewStateMachine(transitions, opts...)
	if err != nil {
		panic(err)
	}
	return m
}

func (m *StateMachine[S]) stateName(state S) string {
	if m != nil {
		if name, ok := m.names[state]; ok {
			return name
		}
	}
	s := fmt.Sprint(state)
	if !utf8.ValidString(s) {
		return "UNKNOWN"
	}
	return s
}

// CanTransition reports whether a transition between the given source and target states is permitted by m.
// Returns false on a nil receiver.
func (m *StateMachine[S]) CanTransition(from, to S) bool {
	if m == nil {
		return false
	}
	targets, ok := m.transitions[from]
	if !ok {
		return false
	}
	_, allowed := targets[to]
	return allowed
}

// ValidateTransition checks whether a transition between the given source and target states is permitted by m.
//
// Disallowed transitions (including on a nil receiver) return an [*aipstatus.Error]
// with [aipstatus.CodeFailedPrecondition] wrapping [ErrInvalidStateTransition] and
// carrying "from_state" and "to_state" metadata. Invalid options or passing more than one
// [ErrorOptions] return [ErrInvalidOption].
func (m *StateMachine[S]) ValidateTransition(from, to S, opts ...ErrorOptions) error {
	errCfg, err := resolveErrorOptions(opts)
	if err != nil {
		return err
	}
	if m.CanTransition(from, to) {
		return nil
	}
	fromName := m.stateName(from)
	toName := m.stateName(to)
	return errCfg.preconditionError(
		ReasonInvalidStateTransition,
		ErrInvalidStateTransition,
		fromName,
		fmt.Sprintf("State transition from %s to %s is not allowed.", fromName, toName),
		map[string]string{
			"from_state": fromName,
			"to_state":   toName,
		},
	)
}

// IsActive reports whether state was registered as an active (transitional) state in m.
// Returns false on a nil receiver.
func (m *StateMachine[S]) IsActive(state S) bool {
	if m == nil {
		return false
	}
	_, ok := m.active[state]
	return ok
}

// IsResting reports whether state is a known state in m that is not marked active.
// Returns false on a nil receiver or for unknown states.
func (m *StateMachine[S]) IsResting(state S) bool {
	return m.IsKnown(state) && !m.IsActive(state)
}

// IsTerminal reports whether state was registered as a terminal state in m.
// Returns false on a nil receiver.
func (m *StateMachine[S]) IsTerminal(state S) bool {
	if m == nil {
		return false
	}
	_, ok := m.terminal[state]
	return ok
}

// IsKnown reports whether state appears in m's transitions, active set, terminal set, or
// registered names (excluding the zero state unless [StateMachineOptions.AllowUnspecified] was set).
// Returns false on a nil receiver.
func (m *StateMachine[S]) IsKnown(state S) bool {
	if m == nil {
		return false
	}
	_, ok := m.known[state]
	return ok
}

// ValidateOutput checks that state is a valid non-unspecified state known to m for
// returning in a resource response.
//
// Zero states (unless [StateMachineOptions.AllowUnspecified] was configured) fail with
// [aipstatus.CodeInvalidArgument] wrapping [ErrUnspecifiedState]. Unrecognized states
// (including any non-zero state on a nil receiver) fail with [aipstatus.CodeInvalidArgument]
// wrapping [ErrInvalidStateName]. Invalid options or passing more than one [ErrorOptions]
// return [ErrInvalidOption].
func (m *StateMachine[S]) ValidateOutput(state S, opts ...ErrorOptions) error {
	errCfg, err := resolveErrorOptions(opts)
	if err != nil {
		return err
	}
	var zero S
	if state == zero && (m == nil || !m.allowUnspecified) {
		return errCfg.invalidArgError(
			ReasonUnspecifiedState,
			ErrUnspecifiedState,
			"Resource output state must not be unspecified.",
			nil,
		)
	}
	if !m.IsKnown(state) {
		name := m.stateName(state)
		return errCfg.invalidArgError(
			ReasonInvalidStateName,
			ErrInvalidStateName,
			fmt.Sprintf("Resource output state %s is not recognized.", name),
			map[string]string{"state": name},
		)
	}
	return nil
}

// StateWriteOptions configures [ValidateStateNotDirectlyWritable].
// The zero value rejects non-zero state values with [ErrStateNotWritable].
type StateWriteOptions struct {
	// AllowDirectWrite permits non-zero state values to be written directly.
	AllowDirectWrite bool
	// ErrorDomain overrides [DefaultErrorDomain] when non-empty.
	ErrorDomain string
	// Field attaches a single [aipstatus.FieldViolation] to structured errors when non-empty.
	Field string
}

// ValidateStateNotDirectlyWritable rejects non-zero state values on create or update
// requests because lifecycle state fields are output-only by default.
//
// Non-zero values fail with [aipstatus.CodeInvalidArgument] wrapping [ErrStateNotWritable]
// unless [StateWriteOptions.AllowDirectWrite] is true. Invalid options or passing more than
// one [StateWriteOptions] return [ErrInvalidOption].
func ValidateStateNotDirectlyWritable[S comparable](state S, opts ...StateWriteOptions) error {
	if len(opts) > 1 {
		return fmt.Errorf("%w: at most one StateWriteOptions may be provided", ErrInvalidOption)
	}
	var errCfg errorConfig
	var allowDirectWrite bool
	if len(opts) == 1 {
		o := opts[0]
		var err error
		errCfg, err = buildErrorConfig(o.ErrorDomain, o.Field)
		if err != nil {
			return err
		}
		allowDirectWrite = o.AllowDirectWrite
	}

	if allowDirectWrite {
		return nil
	}

	var zero S
	if state != zero {
		return errCfg.invalidArgError(
			ReasonStateNotWritable,
			ErrStateNotWritable,
			"State field is output-only and cannot be set directly.",
			nil,
		)
	}
	return nil
}

// StateNameOptions configures [ValidateStateName].
// The zero value requires UPPER_SNAKE_CASE identifiers without a "STATE_" prefix or
// "UNSPECIFIED"/"*_UNSPECIFIED" suffix.
type StateNameOptions struct {
	// AllowStatePrefix permits state names beginning with "STATE_".
	AllowStatePrefix bool
	// AllowUnspecified permits "UNSPECIFIED" and "*_UNSPECIFIED" names.
	AllowUnspecified bool
	// ErrorDomain overrides [DefaultErrorDomain] when non-empty.
	ErrorDomain string
	// Field attaches a single [aipstatus.FieldViolation] to structured errors when non-empty.
	Field string
}

// ValidateStateName validates that name is a canonical UPPER_SNAKE_CASE state identifier.
//
// By default, "UNSPECIFIED" and "*_UNSPECIFIED" fail with [aipstatus.CodeInvalidArgument]
// wrapping [ErrUnspecifiedState] (unless [StateNameOptions.AllowUnspecified] is true), and
// non-unspecified names prefixed with "STATE_" fail with [ErrInvalidStateName] (unless
// [StateNameOptions.AllowStatePrefix] is true). Invalid options or passing more than one
// [StateNameOptions] return [ErrInvalidOption].
func ValidateStateName(name string, opts ...StateNameOptions) error {
	if len(opts) > 1 {
		return fmt.Errorf("%w: at most one StateNameOptions may be provided", ErrInvalidOption)
	}
	var errCfg errorConfig
	var allowStatePrefix bool
	var allowUnspecified bool
	if len(opts) == 1 {
		o := opts[0]
		var err error
		errCfg, err = buildErrorConfig(o.ErrorDomain, o.Field)
		if err != nil {
			return err
		}
		allowStatePrefix = o.AllowStatePrefix
		allowUnspecified = o.AllowUnspecified
	}

	if !isUpperSnakeIdent(name) {
		return errCfg.invalidArgError(
			ReasonInvalidStateName,
			ErrInvalidStateName,
			"State name must be a non-empty UPPER_SNAKE_CASE identifier.",
			nil,
		)
	}

	isUnspecified := name == "UNSPECIFIED" || strings.HasSuffix(name, "_UNSPECIFIED")
	if isUnspecified {
		if !allowUnspecified {
			return errCfg.invalidArgError(
				ReasonUnspecifiedState,
				ErrUnspecifiedState,
				"Unspecified state name is not allowed.",
				nil,
			)
		}
		return nil
	}

	if !allowStatePrefix && strings.HasPrefix(name, "STATE_") {
		return errCfg.invalidArgError(
			ReasonInvalidStateName,
			ErrInvalidStateName,
			"State name must not use the 'STATE_' prefix.",
			nil,
		)
	}

	return nil
}

func isUpperSnakeIdent(s string) bool {
	if s == "" || !utf8.ValidString(s) {
		return false
	}
	if s[0] < 'A' || s[0] > 'Z' {
		return false
	}
	if s[len(s)-1] == '_' {
		return false
	}
	prevUnderscore := false
	for i := 1; i < len(s); i++ {
		b := s[i]
		if b == '_' {
			if prevUnderscore {
				return false
			}
			prevUnderscore = true
			continue
		}
		prevUnderscore = false
		if (b < 'A' || b > 'Z') && (b < '0' || b > '9') {
			return false
		}
	}
	return true
}

// ReconciliationStatus tracks whether a declarative resource's observed state has diverged
// from the user's intended specification and whether the system is actively working to converge it.
type ReconciliationStatus struct {
	// SpecDiverged reports whether current observed state differs from intended state.
	SpecDiverged bool
	// Working reports whether the system is actively performing work to reconcile the resource.
	Working bool
}

// Reconciling reports whether the output-only reconciling indicator should be true
// (both SpecDiverged and Working are true).
func (r ReconciliationStatus) Reconciling() bool {
	return r.SpecDiverged && r.Working
}

// ReconcilingForSoftDelete reports whether a soft-deleted resource should expose
// reconciling=true while asynchronous cleanup work is in progress.
func ReconcilingForSoftDelete(state SoftDeleteState, working bool) bool {
	return state.IsDeleted() && working
}

// EffectiveField pairs a client-owned optional requested value with its server-owned
// output-only effective value.
type EffectiveField[T any] struct {
	// Requested holds the unmodified client-specified value when HasRequested is true.
	Requested T
	// HasRequested reports whether the client explicitly supplied Requested.
	HasRequested bool
	// Effective holds the active value used by the service (either Requested or a server default).
	Effective T
}

// ResolveEffective builds an [EffectiveField] preserving client ownership: when hasRequested
// is true, Requested is copied unchanged to Effective and defaultFn is not called; otherwise
// Requested remains zero and Effective is produced by defaultFn (when non-nil).
func ResolveEffective[T any](requested T, hasRequested bool, defaultFn func() T) EffectiveField[T] {
	if hasRequested {
		return EffectiveField[T]{
			Requested:    requested,
			HasRequested: true,
			Effective:    requested,
		}
	}
	var eff T
	if defaultFn != nil {
		eff = defaultFn()
	}
	return EffectiveField[T]{
		Effective: eff,
	}
}

const effectiveFieldPrefix = "effective_"

// EffectiveFieldName returns the canonical output-only effective field name ("effective_" + field)
// for a mutable lower_snake_case field name.
//
// Invalid identifiers and names already prefixed with "effective_" fail with
// [aipstatus.CodeInvalidArgument] wrapping [ErrInvalidEffectiveField].
// Invalid options or passing more than one [ErrorOptions] return [ErrInvalidOption].
func EffectiveFieldName(field string, opts ...ErrorOptions) (string, error) {
	errCfg, err := resolveErrorOptions(opts)
	if err != nil {
		return "", err
	}
	if !isLowerSnakeIdent(field) || strings.HasPrefix(field, effectiveFieldPrefix) {
		return "", errCfg.invalidArgError(
			ReasonInvalidEffectiveField,
			ErrInvalidEffectiveField,
			"Field name must be a non-empty lower_snake_case identifier without an 'effective_' prefix.",
			nil,
		)
	}
	return effectiveFieldPrefix + field, nil
}

// IsEffectiveFieldName reports whether name has the canonical "effective_<lower_snake_case>"
// form without a double "effective_effective_" prefix.
func IsEffectiveFieldName(name string) bool {
	suffix, ok := strings.CutPrefix(name, effectiveFieldPrefix)
	if !ok {
		return false
	}
	return isLowerSnakeIdent(suffix) && !strings.HasPrefix(suffix, effectiveFieldPrefix)
}

func isLowerSnakeIdent(s string) bool {
	if s == "" || !utf8.ValidString(s) {
		return false
	}
	if s[0] < 'a' || s[0] > 'z' {
		return false
	}
	if s[len(s)-1] == '_' {
		return false
	}
	prevUnderscore := false
	for i := 1; i < len(s); i++ {
		b := s[i]
		if b == '_' {
			if prevUnderscore {
				return false
			}
			prevUnderscore = true
			continue
		}
		prevUnderscore = false
		if (b < 'a' || b > 'z') && (b < '0' || b > '9') {
			return false
		}
	}
	return true
}
