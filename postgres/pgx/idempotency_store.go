package aippgx

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/AndreiCocan/golang-aip/aipstatus"
	"github.com/AndreiCocan/golang-aip/idempotency"
	"github.com/AndreiCocan/golang-aip/postgres"
)

const maxIdempotencyClaimAttempts = 8

var _ idempotency.Store = (*IdempotencyStore)(nil)

// IdempotencyStore persists [idempotency.Record] leases and terminal outcomes
// in PostgreSQL using the schema defined by [IdempotencyMigrationSQL].
//
// IdempotencyStore is immutable after construction and safe for concurrent use
// when backed by a concurrency-safe [Queryer] such as [*pgxpool.Pool].
type IdempotencyStore struct {
	db     Queryer
	table  postgres.TableRef
	mapper *ErrorMapper

	claimUpsertSQL   string
	claimSelectSQL   string
	completeSQL      string
	releaseSQL       string
	deleteExpiredSQL string
}

// NewIdempotencyStore constructs a PostgreSQL-backed [*IdempotencyStore] using
// db and optional cfg. Passing a nil db, more than one [StoreConfig], or an
// invalid configuration returns an error wrapping [ErrInvalidOption].
func NewIdempotencyStore(db Queryer, cfg ...StoreConfig) (*IdempotencyStore, error) {
	if db == nil {
		return nil, fmt.Errorf("%w: database queryer must not be nil", ErrInvalidOption)
	}
	resolved, err := resolveStoreConfig(DefaultIdempotencyTable, cfg)
	if err != nil {
		return nil, err
	}
	mapper, err := NewErrorMapper(ErrorMapperConfig{Domain: resolved.domain})
	if err != nil {
		return nil, err
	}
	tableSQL := resolved.table.SQL()
	return &IdempotencyStore{
		db:               db,
		table:            resolved.table,
		mapper:           mapper,
		claimUpsertSQL:   buildIdempotencyClaimUpsertSQL(tableSQL),
		claimSelectSQL:   buildIdempotencyClaimSelectSQL(tableSQL),
		completeSQL:      buildIdempotencyCompleteSQL(tableSQL),
		releaseSQL:       buildIdempotencyReleaseSQL(tableSQL),
		deleteExpiredSQL: buildIdempotencyDeleteExpiredSQL(tableSQL),
	}, nil
}

// MustNewIdempotencyStore calls [NewIdempotencyStore] and panics on failure.
func MustNewIdempotencyStore(db Queryer, cfg ...StoreConfig) *IdempotencyStore {
	s, err := NewIdempotencyStore(db, cfg...)
	if err != nil {
		panic(err)
	}
	return s
}

// Table returns the configured PostgreSQL [postgres.TableRef], or the zero
// value for a nil receiver.
func (s *IdempotencyStore) Table() postgres.TableRef {
	if s == nil {
		return postgres.TableRef{}
	}
	return s.table
}

// Claim atomically acquires an in-flight lease for req.Key when no active
// record exists (replacing expired completed or failed records and expired
// in-flight leases), or returns a defensive copy of the existing active record.
func (s *IdempotencyStore) Claim(ctx context.Context, req idempotency.ClaimRequest) (idempotency.ClaimResult, error) {
	if err := s.checkContext(ctx); err != nil {
		return idempotency.ClaimResult{}, err
	}

	now := normalizeUTC(req.Now)
	if now.IsZero() {
		now = time.Now().UTC().Round(0)
	}
	leaseExp := normalizeUTC(req.LeaseExpiresAt)
	var leaseExpArg *time.Time
	if !leaseExp.IsZero() {
		leaseExpArg = &leaseExp
	}

	token, err := generateLeaseToken()
	if err != nil {
		return idempotency.ClaimResult{}, s.mapper.Map(err)
	}
	fpArg := slices.Clone(req.Fingerprint)

	for range maxIdempotencyClaimAttempts {
		rec, err := s.scanIdempotencyRow(
			s.db.QueryRow(ctx, s.claimUpsertSQL, req.Key.Scope, req.Key.RequestID.String(), token, fpArg, now, leaseExpArg),
			req.Key,
		)
		if err == nil {
			return idempotency.ClaimResult{
				Acquired: true,
				Token:    token,
				Record:   rec,
			}, nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return idempotency.ClaimResult{}, s.mapper.Map(err)
		}

		existing, err := s.scanIdempotencyRow(
			s.db.QueryRow(ctx, s.claimSelectSQL, req.Key.Scope, req.Key.RequestID.String()),
			req.Key,
		)
		if err == nil {
			return idempotency.ClaimResult{
				Acquired: false,
				Record:   existing,
			}, nil
		}
		if errors.Is(err, pgx.ErrNoRows) {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return idempotency.ClaimResult{}, ctxErr
			}
			continue
		}
		return idempotency.ClaimResult{}, s.mapper.Map(err)
	}

	return idempotency.ClaimResult{}, aipstatus.MustNew(
		aipstatus.CodeAborted,
		"Concurrent idempotency state change prevented claim; please retry.",
		aipstatus.ErrorInfo{
			Reason: ReasonTxAborted,
			Domain: s.mapper.effectiveDomain(),
		},
	)
}

// Complete transitions an active in-flight lease matching key and token to
// [idempotency.StateCompleted] or [idempotency.StateFailed] with expiration
// expiresAt. It returns [idempotency.ErrLeaseLost] if the entry is missing,
// not in flight, or fenced by a different token.
func (s *IdempotencyStore) Complete(
	ctx context.Context,
	key idempotency.RecordKey,
	token string,
	outcome idempotency.Outcome,
	expiresAt time.Time,
) error {
	if err := s.checkContext(ctx); err != nil {
		return err
	}

	newState := int16(idempotency.StateCompleted)
	var respArg []byte
	var errJSONArg []byte
	if outcome.Failure != nil {
		newState = int16(idempotency.StateFailed)
		raw, err := marshalStoredError(outcome.Failure)
		if err != nil {
			return s.mapper.Map(err)
		}
		errJSONArg = raw
	} else {
		respArg = slices.Clone(outcome.Response)
	}

	exp := normalizeUTC(expiresAt)
	var expArg *time.Time
	if !exp.IsZero() {
		expArg = &exp
	}

	tag, err := s.db.Exec(
		ctx,
		s.completeSQL,
		newState,
		respArg,
		errJSONArg,
		expArg,
		key.Scope,
		key.RequestID.String(),
		token,
	)
	if err != nil {
		return s.mapper.Map(err)
	}
	if tag.RowsAffected() == 0 {
		return idempotency.ErrLeaseLost
	}
	return nil
}

// Release deletes an active in-flight lease matching key and token. Missing,
// completed, or differently fenced rows are treated as a safe no-op.
func (s *IdempotencyStore) Release(ctx context.Context, key idempotency.RecordKey, token string) error {
	if err := s.checkContext(ctx); err != nil {
		return err
	}
	if _, err := s.db.Exec(ctx, s.releaseSQL, key.Scope, key.RequestID.String(), token); err != nil {
		return s.mapper.Map(err)
	}
	return nil
}

// DeleteExpired removes all completed and failed records whose expires_at is at
// or before cutoff and all in-flight leases whose lease_expires_at is at or
// before cutoff (defaulting to current UTC time when before is zero), returning
// the number of deleted rows.
func (s *IdempotencyStore) DeleteExpired(ctx context.Context, before time.Time) (int64, error) {
	if err := s.checkContext(ctx); err != nil {
		return 0, err
	}
	cutoff := normalizeUTC(before)
	if cutoff.IsZero() {
		cutoff = time.Now().UTC().Round(0)
	}
	tag, err := s.db.Exec(ctx, s.deleteExpiredSQL, cutoff)
	if err != nil {
		return 0, s.mapper.Map(err)
	}
	return tag.RowsAffected(), nil
}

func (s *IdempotencyStore) checkContext(ctx context.Context) error {
	if s == nil || s.db == nil {
		return fmt.Errorf("%w: nil or uninitialized idempotency store", ErrInvalidOption)
	}
	if ctx == nil {
		return fmt.Errorf("%w: context must not be nil", ErrInvalidOption)
	}
	return ctx.Err()
}

func (s *IdempotencyStore) scanIdempotencyRow(row pgx.Row, key idempotency.RecordKey) (idempotency.Record, error) {
	var (
		stateVal       int16
		fingerprint    []byte
		response       []byte
		errorJSON      []byte
		createdAt      time.Time
		expiresAt      *time.Time
		leaseExpiresAt *time.Time
	)
	if err := row.Scan(
		&stateVal,
		&fingerprint,
		&response,
		&errorJSON,
		&createdAt,
		&expiresAt,
		&leaseExpiresAt,
	); err != nil {
		return idempotency.Record{}, err
	}

	if stateVal < int16(idempotency.StateInFlight) || stateVal > int16(idempotency.StateFailed) {
		return idempotency.Record{}, fmt.Errorf("aippgx: invalid stored idempotency state %d", stateVal)
	}
	state := idempotency.State(stateVal)

	var outcome idempotency.Outcome
	switch state {
	case idempotency.StateCompleted:
		outcome.Response = slices.Clone(response)
	case idempotency.StateFailed:
		if len(errorJSON) > 0 {
			failure, err := unmarshalStoredError(errorJSON)
			if err != nil {
				return idempotency.Record{}, err
			}
			outcome.Failure = failure
		}
	case idempotency.StateInFlight:
	}

	rec := idempotency.Record{
		Key:         key,
		State:       state,
		Fingerprint: slices.Clone(fingerprint),
		Outcome:     outcome,
		CreatedAt:   normalizeUTC(createdAt),
	}
	if expiresAt != nil {
		rec.ExpiresAt = normalizeUTC(*expiresAt)
	}
	if leaseExpiresAt != nil {
		rec.LeaseExpiresAt = normalizeUTC(*leaseExpiresAt)
	}
	return rec, nil
}

type storedErrorJSON struct {
	Code     int32             `json:"code"`
	Message  string            `json:"message"`
	Reason   string            `json:"reason"`
	Domain   string            `json:"domain"`
	Metadata map[string]string `json:"metadata,omitempty"`
}

func marshalStoredError(se *idempotency.StoredError) ([]byte, error) {
	return json.Marshal(storedErrorJSON{
		Code:     int32(se.Code),
		Message:  se.Message,
		Reason:   se.Info.Reason,
		Domain:   se.Info.Domain,
		Metadata: se.Info.Metadata,
	})
}

func unmarshalStoredError(raw []byte) (*idempotency.StoredError, error) {
	var dto storedErrorJSON
	if err := json.Unmarshal(raw, &dto); err != nil {
		return nil, fmt.Errorf("aippgx: decode stored idempotency error: %w", err)
	}
	return &idempotency.StoredError{
		Code:    aipstatus.Code(dto.Code),
		Message: dto.Message,
		Info: aipstatus.ErrorInfo{
			Reason:   dto.Reason,
			Domain:   dto.Domain,
			Metadata: dto.Metadata,
		},
	}, nil
}

func generateLeaseToken() (string, error) {
	var buf [16]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf[:]), nil
}

func normalizeUTC(t time.Time) time.Time {
	if t.IsZero() {
		return time.Time{}
	}
	return t.UTC().Round(0)
}

func buildIdempotencyClaimUpsertSQL(tableSQL string) string {
	var b strings.Builder
	b.Grow(512)
	b.WriteString("INSERT INTO ")
	b.WriteString(tableSQL)
	b.WriteString(` AS "t" ("scope", "request_id", "state", "lease_token", "fingerprint", "response", "error_json", "created_at", "expires_at", "lease_expires_at") `)
	b.WriteString("VALUES ($1, $2, 1, $3, $4, NULL, ")
	b.WriteString("NULL, $5, NULL, $6) ")
	b.WriteString(`ON CONFLICT ("scope", "request_id") DO UPDATE SET `)
	b.WriteString(`"state" = 1, `)
	b.WriteString(`"lease_token" = EXCLUDED."lease_token", `)
	b.WriteString(`"fingerprint" = EXCLUDED."fingerprint", `)
	b.WriteString(`"response" = NULL, `)
	b.WriteString(`"error_json" = NULL, `)
	b.WriteString(`"created_at" = EXCLUDED."created_at", `)
	b.WriteString(`"expires_at" = NULL, `)
	b.WriteString(`"lease_expires_at" = EXCLUDED."lease_expires_at" `)
	b.WriteString(`WHERE ("t"."state" = 1 AND "t"."lease_expires_at" IS NOT NULL AND "t"."lease_expires_at" <= $5) `)
	b.WriteString(`OR ("t"."state" IN (2, 3) AND "t"."expires_at" IS NOT NULL AND "t"."expires_at" <= $5) `)
	b.WriteString(`RETURNING "state", "fingerprint", "response", "error_json", "created_at", "expires_at", "lease_expires_at"`)
	return b.String()
}

func buildIdempotencyClaimSelectSQL(tableSQL string) string {
	var b strings.Builder
	b.Grow(192)
	b.WriteString(`SELECT "state", "fingerprint", "response", "error_json", "created_at", "expires_at", "lease_expires_at" FROM `)
	b.WriteString(tableSQL)
	b.WriteString(` WHERE "scope" = $1 AND "request_id" = $2`)
	return b.String()
}

func buildIdempotencyCompleteSQL(tableSQL string) string {
	var b strings.Builder
	b.Grow(256)
	b.WriteString("UPDATE ")
	b.WriteString(tableSQL)
	b.WriteString(` SET "state" = $1, "lease_token" = '', "response" = $2, "error_json" = $3, "expires_at" = $4, "lease_expires_at" = NULL `)
	b.WriteString(`WHERE "scope" = $5 AND "request_id" = $6 AND "state" = 1 AND "lease_token" = $7`)
	return b.String()
}

func buildIdempotencyReleaseSQL(tableSQL string) string {
	var b strings.Builder
	b.Grow(128)
	b.WriteString("DELETE FROM ")
	b.WriteString(tableSQL)
	b.WriteString(` WHERE "scope" = $1 AND "request_id" = $2 AND "state" = 1 AND "lease_token" = $3`)
	return b.String()
}

func buildIdempotencyDeleteExpiredSQL(tableSQL string) string {
	var b strings.Builder
	b.Grow(224)
	b.WriteString("DELETE FROM ")
	b.WriteString(tableSQL)
	b.WriteString(` WHERE ("state" IN (2, 3) AND "expires_at" IS NOT NULL AND "expires_at" <= $1) `)
	b.WriteString(`OR ("state" = 1 AND "lease_expires_at" IS NOT NULL AND "lease_expires_at" <= $1)`)
	return b.String()
}
