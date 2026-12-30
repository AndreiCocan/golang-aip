package lifecycle

import (
	"errors"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/AndreiCocan/golang-aip/aipstatus"
)

type sampleState uint8

const (
	sampleUnspecified sampleState = iota
	sampleCreating
	sampleActive
	sampleDeleting
	sampleDeleted
	sampleUnknown
)

func buildSampleStateMachine(t *testing.T) *StateMachine[sampleState] {
	t.Helper()
	sm, err := NewStateMachine(
		[]Transition[sampleState]{
			{From: sampleCreating, To: sampleActive},
			{From: sampleActive, To: sampleDeleting},
			{From: sampleDeleting, To: sampleDeleted},
		},
		StateMachineOptions[sampleState]{
			ActiveStates:   []sampleState{sampleCreating, sampleDeleting},
			TerminalStates: []sampleState{sampleDeleted},
			StateNames: map[sampleState]string{
				sampleUnspecified: "STATE_UNSPECIFIED",
				sampleCreating:    "CREATING",
				sampleActive:      "ACTIVE",
				sampleDeleting:    "DELETING",
				sampleDeleted:     "DELETED",
			},
		},
	)
	if err != nil {
		t.Fatalf("NewStateMachine() unexpected error: %v", err)
	}
	return sm
}

func TestNewStateMachineInvariants(t *testing.T) {
	t.Run("option_isolation", func(t *testing.T) {
		active := []sampleState{sampleCreating, sampleDeleting}
		names := map[sampleState]string{sampleCreating: "CREATING", sampleActive: "ACTIVE"}
		sm := MustNewStateMachine(
			[]Transition[sampleState]{{From: sampleCreating, To: sampleActive}},
			StateMachineOptions[sampleState]{
				ActiveStates:   active,
				TerminalStates: []sampleState{sampleDeleted},
				StateNames:     names,
			},
		)
		active[0] = sampleDeleted
		names[sampleCreating] = "MUTATED"

		if !sm.IsActive(sampleCreating) || !sm.IsActive(sampleDeleting) {
			t.Errorf("expected creating and deleting to be active")
		}
		if sm.IsActive(sampleDeleted) || !sm.IsTerminal(sampleDeleted) {
			t.Errorf("expected deleted to be terminal and not active")
		}
		if got := sm.stateName(sampleCreating); got != "CREATING" {
			t.Errorf("stateName(creating) = %q, want CREATING", got)
		}
	})

	tests := []struct {
		name        string
		transitions []Transition[sampleState]
		opts        []StateMachineOptions[sampleState]
	}{
		{
			name: "multiple_options",
			opts: []StateMachineOptions[sampleState]{{}, {}},
		},
		{
			name:        "zero_state_in_transition_from",
			transitions: []Transition[sampleState]{{From: sampleUnspecified, To: sampleActive}},
		},
		{
			name:        "zero_state_in_transition_to",
			transitions: []Transition[sampleState]{{From: sampleActive, To: sampleUnspecified}},
		},
		{
			name: "zero_state_in_active",
			opts: []StateMachineOptions[sampleState]{{ActiveStates: []sampleState{sampleUnspecified}}},
		},
		{
			name: "zero_state_in_terminal",
			opts: []StateMachineOptions[sampleState]{{TerminalStates: []sampleState{sampleUnspecified}}},
		},
		{
			name: "overlap_active_and_terminal",
			opts: []StateMachineOptions[sampleState]{{
				ActiveStates:   []sampleState{sampleActive},
				TerminalStates: []sampleState{sampleActive},
			}},
		},
		{
			name:        "terminal_state_has_outgoing_transition",
			transitions: []Transition[sampleState]{{From: sampleDeleted, To: sampleActive}},
			opts:        []StateMachineOptions[sampleState]{{TerminalStates: []sampleState{sampleDeleted}}},
		},
		{
			name: "empty_state_name",
			opts: []StateMachineOptions[sampleState]{{StateNames: map[sampleState]string{sampleActive: "  "}}},
		},
		{
			name: "invalid_utf8_state_name",
			opts: []StateMachineOptions[sampleState]{{StateNames: map[sampleState]string{sampleActive: "\xff"}}},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := NewStateMachine(tc.transitions, tc.opts...); !errors.Is(err, ErrInvalidOption) {
				t.Fatalf("NewStateMachine() err = %v, want %v", err, ErrInvalidOption)
			}
		})
	}

	t.Run("must_new_panics_on_invalid_config", func(t *testing.T) {
		defer func() {
			if recover() == nil {
				t.Fatalf("MustNewStateMachine() did not panic on invalid config")
			}
		}()
		MustNewStateMachine([]Transition[sampleState]{{From: sampleUnspecified, To: sampleActive}})
	})

	t.Run("allow_unspecified_state", func(t *testing.T) {
		sm, err := NewStateMachine(
			[]Transition[sampleState]{{From: sampleUnspecified, To: sampleActive}},
			StateMachineOptions[sampleState]{
				AllowUnspecified: true,
				ActiveStates:     []sampleState{sampleUnspecified},
			},
		)
		if err != nil {
			t.Fatalf("NewStateMachine(AllowUnspecified) unexpected error: %v", err)
		}
		if !sm.CanTransition(sampleUnspecified, sampleActive) {
			t.Errorf("CanTransition(unspecified, active) = false, want true")
		}
		if err := sm.ValidateOutput(sampleUnspecified); err != nil {
			t.Errorf("ValidateOutput(unspecified) unexpected error: %v", err)
		}
	})
}

func TestStateMachineMethodsAndNilSafety(t *testing.T) {
	sm := buildSampleStateMachine(t)

	if !sm.CanTransition(sampleCreating, sampleActive) {
		t.Errorf("CanTransition(creating, active) = false, want true")
	}
	if sm.CanTransition(sampleActive, sampleCreating) {
		t.Errorf("CanTransition(active, creating) = true, want false")
	}
	if err := sm.ValidateTransition(sampleCreating, sampleActive); err != nil {
		t.Errorf("ValidateTransition(creating, active) unexpected error: %v", err)
	}

	err := sm.ValidateTransition(sampleDeleted, sampleActive, ErrorOptions{Field: "state", ErrorDomain: "library.example.com"})
	assertStatusError(t, err, statusExpectation{
		code:   aipstatus.CodeFailedPrecondition,
		reason: ReasonInvalidStateTransition,
		cause:  ErrInvalidStateTransition,
		domain: "library.example.com",
		field:  "state",
		metadata: map[string]string{
			"from_state": "DELETED",
			"to_state":   "ACTIVE",
		},
	})

	if err := sm.ValidateTransition(sampleCreating, sampleActive, ErrorOptions{Field: "  "}); !errors.Is(err, ErrInvalidOption) {
		t.Errorf("ValidateTransition(invalid opt) err = %v, want %v", err, ErrInvalidOption)
	}

	if !sm.IsActive(sampleCreating) || sm.IsResting(sampleCreating) {
		t.Errorf("creating should be active and not resting")
	}
	if sm.IsActive(sampleActive) || !sm.IsResting(sampleActive) {
		t.Errorf("active should be resting and not active")
	}
	if !sm.IsTerminal(sampleDeleted) || !sm.IsResting(sampleDeleted) {
		t.Errorf("deleted should be terminal and resting")
	}
	if sm.IsKnown(sampleUnspecified) || sm.IsKnown(sampleUnknown) || sm.IsResting(sampleUnknown) {
		t.Errorf("unspecified and unknown states must not be known or resting")
	}

	if err := sm.ValidateOutput(sampleActive); err != nil {
		t.Errorf("ValidateOutput(active) unexpected error: %v", err)
	}
	assertStatusError(t, sm.ValidateOutput(sampleUnspecified), statusExpectation{
		code:   aipstatus.CodeInvalidArgument,
		reason: ReasonUnspecifiedState,
		cause:  ErrUnspecifiedState,
	})
	assertStatusError(t, sm.ValidateOutput(sampleUnknown), statusExpectation{
		code:     aipstatus.CodeInvalidArgument,
		reason:   ReasonInvalidStateName,
		cause:    ErrInvalidStateName,
		metadata: map[string]string{"state": "5"},
	})
	if err := sm.ValidateOutput(sampleActive, ErrorOptions{ErrorDomain: "bad domain"}); !errors.Is(err, ErrInvalidOption) {
		t.Errorf("ValidateOutput(invalid opt) err = %v, want %v", err, ErrInvalidOption)
	}

	t.Run("nil_receiver_safe", func(t *testing.T) {
		var nilSM *StateMachine[sampleState]
		if nilSM.CanTransition(sampleCreating, sampleActive) {
			t.Errorf("nil.CanTransition() = true, want false")
		}
		if nilSM.IsActive(sampleCreating) || nilSM.IsResting(sampleActive) || nilSM.IsTerminal(sampleDeleted) || nilSM.IsKnown(sampleActive) {
			t.Errorf("nil receiver classification methods must all return false")
		}
		assertStatusError(t, nilSM.ValidateTransition(sampleCreating, sampleActive), statusExpectation{
			code:   aipstatus.CodeFailedPrecondition,
			reason: ReasonInvalidStateTransition,
			cause:  ErrInvalidStateTransition,
		})
		assertStatusError(t, nilSM.ValidateOutput(sampleUnspecified), statusExpectation{
			code:   aipstatus.CodeInvalidArgument,
			reason: ReasonUnspecifiedState,
			cause:  ErrUnspecifiedState,
		})
		assertStatusError(t, nilSM.ValidateOutput(sampleActive), statusExpectation{
			code:   aipstatus.CodeInvalidArgument,
			reason: ReasonInvalidStateName,
			cause:  ErrInvalidStateName,
		})
	})

	t.Run("invalid_utf8_string_state_sanitized", func(t *testing.T) {
		strSM := MustNewStateMachine([]Transition[string]{{From: "A", To: "B"}})
		err := strSM.ValidateTransition("\xff", "B")
		assertStatusError(t, err, statusExpectation{
			code:     aipstatus.CodeFailedPrecondition,
			reason:   ReasonInvalidStateTransition,
			cause:    ErrInvalidStateTransition,
			metadata: map[string]string{"from_state": "UNKNOWN", "to_state": "B"},
		})
	})
}

func TestValidateStateNotDirectlyWritable(t *testing.T) {
	tests := []struct {
		name       string
		state      sampleState
		opts       []StateWriteOptions
		wantStatus *statusExpectation
		wantOptErr bool
	}{
		{name: "zero_state_allowed", state: sampleUnspecified},
		{
			name:  "non_zero_state_rejected",
			state: sampleActive,
			opts:  []StateWriteOptions{{Field: "book.state", ErrorDomain: "library.example.com"}},
			wantStatus: &statusExpectation{
				code:   aipstatus.CodeInvalidArgument,
				reason: ReasonStateNotWritable,
				cause:  ErrStateNotWritable,
				domain: "library.example.com",
				field:  "book.state",
			},
		},
		{
			name:  "non_zero_state_allowed_with_opt_out",
			state: sampleActive,
			opts:  []StateWriteOptions{{AllowDirectWrite: true}},
		},
		{
			name:       "multiple_options_rejected",
			state:      sampleUnspecified,
			opts:       []StateWriteOptions{{}, {}},
			wantOptErr: true,
		},
		{
			name:       "invalid_field_option",
			state:      sampleUnspecified,
			opts:       []StateWriteOptions{{Field: "  "}},
			wantOptErr: true,
		},
		{
			name:       "invalid_domain_option",
			state:      sampleUnspecified,
			opts:       []StateWriteOptions{{ErrorDomain: "bad domain"}},
			wantOptErr: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateStateNotDirectlyWritable(tc.state, tc.opts...)
			if tc.wantOptErr {
				if !errors.Is(err, ErrInvalidOption) {
					t.Fatalf("ValidateStateNotDirectlyWritable() err = %v, want %v", err, ErrInvalidOption)
				}
				return
			}
			if tc.wantStatus != nil {
				assertStatusError(t, err, *tc.wantStatus)
				return
			}
			if err != nil {
				t.Fatalf("ValidateStateNotDirectlyWritable() unexpected error: %v", err)
			}
		})
	}
}

func TestValidateStateName(t *testing.T) {
	tests := []struct {
		name       string
		input      string
		opts       []StateNameOptions
		wantStatus *statusExpectation
		wantOptErr bool
	}{
		{name: "valid_simple", input: "ACTIVE"},
		{name: "valid_with_underscore_and_digit", input: "PHASE_2_READY"},
		{
			name:  "unspecified_rejected_by_default",
			input: "UNSPECIFIED",
			wantStatus: &statusExpectation{
				code:   aipstatus.CodeInvalidArgument,
				reason: ReasonUnspecifiedState,
				cause:  ErrUnspecifiedState,
			},
		},
		{
			name:  "state_unspecified_rejected_by_default",
			input: "STATE_UNSPECIFIED",
			opts:  []StateNameOptions{{Field: "state"}},
			wantStatus: &statusExpectation{
				code:   aipstatus.CodeInvalidArgument,
				reason: ReasonUnspecifiedState,
				cause:  ErrUnspecifiedState,
				field:  "state",
			},
		},
		{
			name:  "state_unspecified_allowed_with_opt_out",
			input: "STATE_UNSPECIFIED",
			opts:  []StateNameOptions{{AllowUnspecified: true}},
		},
		{
			name:  "state_prefix_rejected_by_default",
			input: "STATE_ACTIVE",
			wantStatus: &statusExpectation{
				code:   aipstatus.CodeInvalidArgument,
				reason: ReasonInvalidStateName,
				cause:  ErrInvalidStateName,
			},
		},
		{
			name:  "state_prefix_allowed_with_opt_out",
			input: "STATE_ACTIVE",
			opts:  []StateNameOptions{{AllowStatePrefix: true}},
		},
		{
			name:  "lowercase_rejected",
			input: "active",
			wantStatus: &statusExpectation{
				code:   aipstatus.CodeInvalidArgument,
				reason: ReasonInvalidStateName,
				cause:  ErrInvalidStateName,
			},
		},
		{
			name:  "empty_rejected",
			input: "",
			wantStatus: &statusExpectation{
				code:   aipstatus.CodeInvalidArgument,
				reason: ReasonInvalidStateName,
				cause:  ErrInvalidStateName,
			},
		},
		{
			name:  "leading_digit_rejected",
			input: "1_ACTIVE",
			wantStatus: &statusExpectation{
				code:   aipstatus.CodeInvalidArgument,
				reason: ReasonInvalidStateName,
				cause:  ErrInvalidStateName,
			},
		},
		{
			name:  "trailing_underscore_rejected",
			input: "ACTIVE_",
			wantStatus: &statusExpectation{
				code:   aipstatus.CodeInvalidArgument,
				reason: ReasonInvalidStateName,
				cause:  ErrInvalidStateName,
			},
		},
		{
			name:  "double_underscore_rejected",
			input: "ACTIVE__NOW",
			wantStatus: &statusExpectation{
				code:   aipstatus.CodeInvalidArgument,
				reason: ReasonInvalidStateName,
				cause:  ErrInvalidStateName,
			},
		},
		{
			name:       "multiple_options_rejected",
			input:      "ACTIVE",
			opts:       []StateNameOptions{{}, {}},
			wantOptErr: true,
		},
		{
			name:       "invalid_field_option",
			input:      "ACTIVE",
			opts:       []StateNameOptions{{Field: "  "}},
			wantOptErr: true,
		},
		{
			name:       "invalid_domain_option",
			input:      "ACTIVE",
			opts:       []StateNameOptions{{ErrorDomain: "bad domain"}},
			wantOptErr: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateStateName(tc.input, tc.opts...)
			if tc.wantOptErr {
				if !errors.Is(err, ErrInvalidOption) {
					t.Fatalf("ValidateStateName() err = %v, want %v", err, ErrInvalidOption)
				}
				return
			}
			if tc.wantStatus != nil {
				assertStatusError(t, err, *tc.wantStatus)
				return
			}
			if err != nil {
				t.Fatalf("ValidateStateName() unexpected error: %v", err)
			}
		})
	}
}

func TestReconciliationAndEffectiveFields(t *testing.T) {
	recTests := []struct {
		status ReconciliationStatus
		want   bool
	}{
		{status: ReconciliationStatus{SpecDiverged: false, Working: false}, want: false},
		{status: ReconciliationStatus{SpecDiverged: true, Working: false}, want: false},
		{status: ReconciliationStatus{SpecDiverged: false, Working: true}, want: false},
		{status: ReconciliationStatus{SpecDiverged: true, Working: true}, want: true},
	}
	for _, tc := range recTests {
		if got := tc.status.Reconciling(); got != tc.want {
			t.Errorf("%+v.Reconciling() = %v, want %v", tc.status, got, tc.want)
		}
	}

	deleted := SoftDeleteState{DeleteTime: time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)}
	if ReconcilingForSoftDelete(SoftDeleteState{}, true) {
		t.Errorf("ReconcilingForSoftDelete(live, true) = true, want false")
	}
	if ReconcilingForSoftDelete(deleted, false) {
		t.Errorf("ReconcilingForSoftDelete(deleted, false) = true, want false")
	}
	if !ReconcilingForSoftDelete(deleted, true) {
		t.Errorf("ReconcilingForSoftDelete(deleted, true) = false, want true")
	}

	t.Run("resolve_effective", func(t *testing.T) {
		defaultCalled := false
		ef := ResolveEffective("10.0.0.1", true, func() string {
			defaultCalled = true
			return "10.0.0.2"
		})
		if defaultCalled {
			t.Errorf("defaultFn should not be called when hasRequested is true")
		}
		want := EffectiveField[string]{Requested: "10.0.0.1", HasRequested: true, Effective: "10.0.0.1"}
		if diff := cmp.Diff(want, ef); diff != "" {
			t.Errorf("ResolveEffective(requested) mismatch (-want +got):\n%s", diff)
		}

		efDefault := ResolveEffective("", false, func() string { return "10.0.0.2" })
		wantDefault := EffectiveField[string]{Effective: "10.0.0.2"}
		if diff := cmp.Diff(wantDefault, efDefault); diff != "" {
			t.Errorf("ResolveEffective(default) mismatch (-want +got):\n%s", diff)
		}

		efNil := ResolveEffective("", false, nil)
		if efNil.HasRequested || efNil.Requested != "" || efNil.Effective != "" {
			t.Errorf("ResolveEffective(nil defaultFn) = %+v, want zero", efNil)
		}
	})

	t.Run("effective_field_name", func(t *testing.T) {
		tests := []struct {
			field      string
			opts       []ErrorOptions
			want       string
			wantStatus *statusExpectation
			wantOptErr bool
		}{
			{field: "ip_address", want: "effective_ip_address"},
			{field: "tier2", want: "effective_tier2"},
			{
				field: "effective_ip_address",
				opts:  []ErrorOptions{{Field: "field"}},
				wantStatus: &statusExpectation{
					code:   aipstatus.CodeInvalidArgument,
					reason: ReasonInvalidEffectiveField,
					cause:  ErrInvalidEffectiveField,
					field:  "field",
				},
			},
			{
				field: "IPAddress",
				wantStatus: &statusExpectation{
					code:   aipstatus.CodeInvalidArgument,
					reason: ReasonInvalidEffectiveField,
					cause:  ErrInvalidEffectiveField,
				},
			},
			{
				field: "",
				wantStatus: &statusExpectation{
					code:   aipstatus.CodeInvalidArgument,
					reason: ReasonInvalidEffectiveField,
					cause:  ErrInvalidEffectiveField,
				},
			},
			{
				field: "bad__name",
				wantStatus: &statusExpectation{
					code:   aipstatus.CodeInvalidArgument,
					reason: ReasonInvalidEffectiveField,
					cause:  ErrInvalidEffectiveField,
				},
			},
			{
				field: "bad_",
				wantStatus: &statusExpectation{
					code:   aipstatus.CodeInvalidArgument,
					reason: ReasonInvalidEffectiveField,
					cause:  ErrInvalidEffectiveField,
				},
			},
			{
				field:      "ip_address",
				opts:       []ErrorOptions{{Field: "  "}},
				wantOptErr: true,
			},
		}

		for _, tc := range tests {
			got, err := EffectiveFieldName(tc.field, tc.opts...)
			if tc.wantOptErr {
				if !errors.Is(err, ErrInvalidOption) {
					t.Errorf("EffectiveFieldName(%q) err = %v, want %v", tc.field, err, ErrInvalidOption)
				}
				continue
			}
			if tc.wantStatus != nil {
				assertStatusError(t, err, *tc.wantStatus)
				continue
			}
			if err != nil {
				t.Fatalf("EffectiveFieldName(%q) unexpected error: %v", tc.field, err)
			}
			if got != tc.want {
				t.Errorf("EffectiveFieldName(%q) = %q, want %q", tc.field, got, tc.want)
			}
			if !IsEffectiveFieldName(got) {
				t.Errorf("IsEffectiveFieldName(%q) = false, want true", got)
			}
		}

		if IsEffectiveFieldName("ip_address") {
			t.Errorf("IsEffectiveFieldName(ip_address) = true, want false")
		}
		if IsEffectiveFieldName("effective_") {
			t.Errorf("IsEffectiveFieldName(effective_) = true, want false")
		}
		if IsEffectiveFieldName("effective_effective_ip") {
			t.Errorf("IsEffectiveFieldName(effective_effective_ip) = true, want false")
		}
		if IsEffectiveFieldName("effective_Bad") {
			t.Errorf("IsEffectiveFieldName(effective_Bad) = true, want false")
		}
	})
}

func BenchmarkStateMachineValidateTransition(b *testing.B) {
	sm := MustNewStateMachine(
		[]Transition[sampleState]{
			{From: sampleCreating, To: sampleActive},
			{From: sampleActive, To: sampleDeleting},
			{From: sampleDeleting, To: sampleDeleted},
		},
		StateMachineOptions[sampleState]{
			ActiveStates:   []sampleState{sampleCreating, sampleDeleting},
			TerminalStates: []sampleState{sampleDeleted},
		},
	)

	b.ReportAllocs()
	for b.Loop() {
		if err := sm.ValidateTransition(sampleCreating, sampleActive); err != nil {
			b.Fatalf("unexpected error: %v", err)
		}
	}
}
