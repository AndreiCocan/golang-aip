package idempotency

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/AndreiCocan/golang-aip/aipstatus"
)

// RecordKey uniquely identifies an idempotency record within a [Store] by operation scope
// and [RequestID]. RecordKey is comparable and safe for use as a map key.
type RecordKey struct {
	Scope     string
	RequestID RequestID
}

// State describes the lifecycle state of a stored idempotency [Record].
type State uint8

const (
	// StateInFlight indicates that an execution currently holds an active lease for the key.
	StateInFlight State = iota + 1
	// StateCompleted indicates that the execution succeeded and a replayable response is stored.
	StateCompleted
	// StateFailed indicates that the execution returned a persisted failure that will be replayed.
	StateFailed
)

// Valid reports whether s is a defined [State] constant.
func (s State) Valid() bool {
	return s >= StateInFlight && s <= StateFailed
}

// String returns the canonical uppercase name of s, or "STATE(n)" for undefined values.
func (s State) String() string {
	switch s {
	case StateInFlight:
		return "IN_FLIGHT"
	case StateCompleted:
		return "COMPLETED"
	case StateFailed:
		return "FAILED"
	default:
		return "STATE(" + strconv.FormatUint(uint64(s), 10) + ")"
	}
}

// StoredError holds the serializable fields of a persisted [*aipstatus.Error] failure.
type StoredError struct {
	Code    aipstatus.Code
	Message string
	Info    aipstatus.ErrorInfo
}

// Outcome carries the terminal result stored by [Store.Complete]: either serialized
// Response bytes for [StateCompleted] or a non-nil Failure for [StateFailed].
type Outcome struct {
	Response []byte
	Failure  *StoredError
}

// Record is a snapshot of an idempotency entry returned by [Store.Claim].
type Record struct {
	Key            RecordKey
	State          State
	Fingerprint    []byte
	Outcome        Outcome
	CreatedAt      time.Time
	ExpiresAt      time.Time
	LeaseExpiresAt time.Time
}

// ClaimRequest carries the inputs to [Store.Claim].
type ClaimRequest struct {
	Key            RecordKey
	Fingerprint    []byte
	Now            time.Time
	LeaseExpiresAt time.Time
}

// ClaimResult reports the outcome of [Store.Claim]. When Acquired is true, Token is
// the fencing lease token required for subsequent [Store.Complete] or [Store.Release]
// calls and Record reflects the newly claimed in-flight entry; otherwise Record holds
// the existing non-expired entry.
type ClaimResult struct {
	Acquired bool
	Token    string
	Record   Record
}

// Store persists idempotency leases and terminal outcomes for a [Runner].
//
// Implementations must be safe for concurrent use, atomically replace expired
// completed/failed records (Now >= ExpiresAt) and expired in-flight leases
// (Now >= LeaseExpiresAt) during [Store.Claim], enforce lease-token fencing in
// [Store.Complete] (returning [ErrLeaseLost] on mismatch), treat stale-token
// [Store.Release] calls as a safe no-op, and defensively clone mutable slices and maps.
type Store interface {
	Claim(ctx context.Context, req ClaimRequest) (ClaimResult, error)
	Complete(ctx context.Context, key RecordKey, token string, outcome Outcome, expiresAt time.Time) error
	Release(ctx context.Context, key RecordKey, token string) error
}

type memoryEntry struct {
	token  string
	record Record
}

// MemoryStore is an in-memory, concurrency-safe implementation of [Store].
// The zero value is ready for immediate use.
type MemoryStore struct {
	mu      sync.Mutex
	seq     uint64
	entries map[RecordKey]memoryEntry
}

// NewMemoryStore constructs an initialized empty [*MemoryStore].
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{
		entries: make(map[RecordKey]memoryEntry),
	}
}

// Claim atomically acquires an in-flight lease for req.Key if no active record exists,
// replacing expired completed/failed records and expired in-flight leases, or returns
// a defensive copy of the existing active record.
func (s *MemoryStore) Claim(ctx context.Context, req ClaimRequest) (ClaimResult, error) {
	if s == nil {
		return ClaimResult{}, fmt.Errorf("%w: nil memory store", ErrInvalidOption)
	}
	if ctx == nil {
		return ClaimResult{}, fmt.Errorf("%w: context must not be nil", ErrInvalidOption)
	}
	if err := ctx.Err(); err != nil {
		return ClaimResult{}, err
	}

	now := normalizeTime(req.Now)
	if now.IsZero() {
		now = time.Now().UTC()
	}
	leaseExp := normalizeTime(req.LeaseExpiresAt)

	s.mu.Lock()
	defer s.mu.Unlock()

	if existing, ok := s.entries[req.Key]; ok && !isRecordExpired(existing.record, now) {
		return ClaimResult{
			Acquired: false,
			Record:   cloneRecord(existing.record),
		}, nil
	}

	if s.entries == nil {
		s.entries = make(map[RecordKey]memoryEntry)
	}
	s.seq++
	token := strconv.FormatUint(s.seq, 10)
	rec := Record{
		Key:            req.Key,
		State:          StateInFlight,
		Fingerprint:    slices.Clone(req.Fingerprint),
		CreatedAt:      now,
		LeaseExpiresAt: leaseExp,
	}
	s.entries[req.Key] = memoryEntry{
		token:  token,
		record: rec,
	}
	return ClaimResult{
		Acquired: true,
		Token:    token,
		Record:   cloneRecord(rec),
	}, nil
}

// Complete transitions an active in-flight lease matching key and token to
// [StateCompleted] (when outcome.Failure is nil) or [StateFailed] with expiration
// expiresAt. It returns [ErrLeaseLost] if the entry is missing, not in flight, or
// owned by a different token.
func (s *MemoryStore) Complete(ctx context.Context, key RecordKey, token string, outcome Outcome, expiresAt time.Time) error {
	if s == nil {
		return fmt.Errorf("%w: nil memory store", ErrInvalidOption)
	}
	if ctx == nil {
		return fmt.Errorf("%w: context must not be nil", ErrInvalidOption)
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	existing, ok := s.entries[key]
	if !ok || existing.record.State != StateInFlight || existing.token != token {
		return ErrLeaseLost
	}

	newState := StateCompleted
	if outcome.Failure != nil {
		newState = StateFailed
	}
	existing.record.State = newState
	existing.record.Outcome = cloneOutcome(outcome)
	existing.record.ExpiresAt = normalizeTime(expiresAt)
	existing.record.LeaseExpiresAt = time.Time{}
	existing.token = ""
	s.entries[key] = existing
	return nil
}

// Release deletes an active in-flight lease matching key and token. If key is missing,
// already completed, or owned by another token, Release returns nil without modifying state.
func (s *MemoryStore) Release(ctx context.Context, key RecordKey, token string) error {
	if s == nil {
		return fmt.Errorf("%w: nil memory store", ErrInvalidOption)
	}
	if ctx == nil {
		return fmt.Errorf("%w: context must not be nil", ErrInvalidOption)
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	existing, ok := s.entries[key]
	if ok && existing.record.State == StateInFlight && existing.token == token {
		delete(s.entries, key)
	}
	return nil
}

// Prune deletes all entries whose record TTL or in-flight lease has expired at or
// before now and returns the number of removed entries.
func (s *MemoryStore) Prune(now time.Time) int {
	if s == nil {
		return 0
	}
	now = normalizeTime(now)
	if now.IsZero() {
		now = time.Now().UTC()
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	removed := 0
	for k, entry := range s.entries {
		if isRecordExpired(entry.record, now) {
			delete(s.entries, k)
			removed++
		}
	}
	return removed
}

// Len returns the current number of entries stored in s, or 0 if s is nil.
func (s *MemoryStore) Len() int {
	if s == nil {
		return 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.entries)
}

func normalizeTime(t time.Time) time.Time {
	if t.IsZero() {
		return time.Time{}
	}
	return t.UTC()
}

func isRecordExpired(rec Record, now time.Time) bool {
	if rec.State == StateInFlight {
		return !rec.LeaseExpiresAt.IsZero() && !now.Before(rec.LeaseExpiresAt)
	}
	return !rec.ExpiresAt.IsZero() && !now.Before(rec.ExpiresAt)
}

func cloneStoredError(e *StoredError) *StoredError {
	if e == nil {
		return nil
	}
	return &StoredError{
		Code:    e.Code,
		Message: e.Message,
		Info: aipstatus.ErrorInfo{
			Reason:   e.Info.Reason,
			Domain:   e.Info.Domain,
			Metadata: maps.Clone(e.Info.Metadata),
		},
	}
}

func cloneOutcome(o Outcome) Outcome {
	return Outcome{
		Response: slices.Clone(o.Response),
		Failure:  cloneStoredError(o.Failure),
	}
}

func cloneRecord(r Record) Record {
	return Record{
		Key:            r.Key,
		State:          r.State,
		Fingerprint:    slices.Clone(r.Fingerprint),
		Outcome:        cloneOutcome(r.Outcome),
		CreatedAt:      r.CreatedAt,
		ExpiresAt:      r.ExpiresAt,
		LeaseExpiresAt: r.LeaseExpiresAt,
	}
}
