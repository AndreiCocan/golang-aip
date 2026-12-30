package aippgx

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/AndreiCocan/golang-aip/aipstatus"
)

type fakeTimeoutError struct{}

func (fakeTimeoutError) Error() string { return "i/o timeout" }
func (fakeTimeoutError) Timeout() bool { return true }

type fakeSafeRetryError struct{}

func (fakeSafeRetryError) Error() string     { return "connection reset before write" }
func (fakeSafeRetryError) SafeToRetry() bool { return true }

func TestNewErrorMapperConfig(t *testing.T) {
	validStatus := aipstatus.MustNew(
		aipstatus.CodeAlreadyExists,
		"Email is already registered.",
		aipstatus.ErrorInfo{Reason: "EMAIL_TAKEN", Domain: "example.com/users"},
	)

	invalidCases := []struct {
		name string
		cfg  ErrorMapperConfig
	}{
		{name: "empty_domain_struct", cfg: ErrorMapperConfig{Domain: &aipstatus.Domain{}}},
		{name: "empty_constraint_key", cfg: ErrorMapperConfig{Constraints: map[string]*aipstatus.Error{"": validStatus}}},
		{name: "nil_constraint_status", cfg: ErrorMapperConfig{Constraints: map[string]*aipstatus.Error{"users_email_key": nil}}},
		{name: "zero_constraint_status", cfg: ErrorMapperConfig{Constraints: map[string]*aipstatus.Error{"users_email_key": {}}}},
		{name: "nil_constraint_mapper", cfg: ErrorMapperConfig{ConstraintMappers: []func(*pgconn.PgError) *aipstatus.Error{nil}}},
		{name: "fk_code_invalid", cfg: ErrorMapperConfig{ForeignKeyCode: aipstatus.Code(99)}},
		{name: "negative_retry_delay", cfg: ErrorMapperConfig{RetryDelay: -time.Millisecond}},
	}

	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := NewErrorMapper(tc.cfg); !errors.Is(err, ErrInvalidOption) {
				t.Fatalf("NewErrorMapper() err = %v, want ErrInvalidOption", err)
			}
			assertPanics(t, func() {
				MustNewErrorMapper(tc.cfg)
			})
		})
	}

	defMapper, err := NewErrorMapper(ErrorMapperConfig{})
	if err != nil {
		t.Fatalf("NewErrorMapper(zero) err = %v", err)
	}
	if defMapper.effectiveDomain() != DefaultErrorDomain {
		t.Errorf("zero effectiveDomain() = %q, want %q", defMapper.effectiveDomain(), DefaultErrorDomain)
	}
	if defMapper.effectiveFKCode() != aipstatus.CodeFailedPrecondition {
		t.Errorf("zero effectiveFKCode() = %v, want FAILED_PRECONDITION", defMapper.effectiveFKCode())
	}

	constraints := map[string]*aipstatus.Error{"users_email_key": validStatus}
	mappers := []func(*pgconn.PgError) *aipstatus.Error{
		func(*pgconn.PgError) *aipstatus.Error { return nil },
	}
	m, err := NewErrorMapper(ErrorMapperConfig{
		Domain:            aipstatus.MustNewDomain("example.com/db"),
		Constraints:       constraints,
		ConstraintMappers: mappers,
		ForeignKeyCode:    aipstatus.CodeInvalidArgument,
		RetryDelay:        0,
	})
	if err != nil {
		t.Fatalf("NewErrorMapper(valid) err = %v", err)
	}
	constraints["users_email_key"] = nil
	delete(constraints, "users_email_key")
	mappers[0] = nil

	if m.effectiveDomain() != "example.com/db" {
		t.Errorf("effectiveDomain() = %q, want %q", m.effectiveDomain(), "example.com/db")
	}
	if m.effectiveFKCode() != aipstatus.CodeInvalidArgument {
		t.Errorf("effectiveFKCode() = %v, want INVALID_ARGUMENT", m.effectiveFKCode())
	}
	got := m.Map(&pgconn.PgError{Code: "23505", ConstraintName: "users_email_key"})
	if statusErr, ok := aipstatus.FromError(got); !ok || statusErr.ErrorInfo().Reason != "EMAIL_TAKEN" {
		t.Errorf("defensive clone failed, got %v", got)
	}
	if gotOther := m.Map(&pgconn.PgError{Code: "23505", ConstraintName: "other_key"}); aipstatus.CodeOf(gotOther) != aipstatus.CodeAlreadyExists {
		t.Errorf("cloned mapper slice mutated, got %v", gotOther)
	}
}

func TestMapErrorBasicAndDriverSentinels(t *testing.T) {
	if got := MapError(nil); got != nil {
		t.Fatalf("MapError(nil) = %v, want nil", got)
	}

	var nilMapper *ErrorMapper
	if got := nilMapper.Map(pgx.ErrNoRows); aipstatus.CodeOf(got) != aipstatus.CodeNotFound {
		t.Fatalf("nilMapper.Map(ErrNoRows) code = %v, want NOT_FOUND", aipstatus.CodeOf(got))
	}

	existing := aipstatus.MustNew(
		aipstatus.CodePermissionDenied,
		"Denied.",
		aipstatus.ErrorInfo{Reason: "CUSTOM_DENIED", Domain: "example.com/auth"},
	)
	if got := MapError(existing); !errors.Is(got, existing) {
		t.Fatalf("MapError(existing status) = %v, want unchanged %v", got, existing)
	}
	wrappedExisting := fmt.Errorf("layer: %w", existing)
	if got := MapError(wrappedExisting); !errors.Is(got, existing) {
		t.Fatalf("MapError(wrapped status) = %v, want unchanged %v", got, wrappedExisting)
	}

	cases := []struct {
		name      string
		err       error
		wantCode  aipstatus.Code
		wantReas  string
		retryable bool
	}{
		{name: "no_rows", err: fmt.Errorf("get: %w", pgx.ErrNoRows), wantCode: aipstatus.CodeNotFound, wantReas: ReasonNotFound},
		{name: "tx_closed", err: pgx.ErrTxClosed, wantCode: aipstatus.CodeFailedPrecondition, wantReas: ReasonTxClosed},
		{name: "tx_commit_rollback", err: pgx.ErrTxCommitRollback, wantCode: aipstatus.CodeAborted, wantReas: ReasonTxAborted},
		{name: "deadline_exceeded", err: fmt.Errorf("query: %w", context.DeadlineExceeded), wantCode: aipstatus.CodeDeadlineExceeded, wantReas: ReasonDeadlineExceeded, retryable: true},
		{name: "canceled", err: fmt.Errorf("query: %w", context.Canceled), wantCode: aipstatus.CodeCancelled, wantReas: ReasonQueryCancelled},
		{name: "driver_timeout", err: fakeTimeoutError{}, wantCode: aipstatus.CodeDeadlineExceeded, wantReas: ReasonDeadlineExceeded, retryable: true},
		{name: "conn_closed", err: fmt.Errorf("exec: %w", pgconn.ErrConnClosed), wantCode: aipstatus.CodeUnavailable, wantReas: ReasonUnavailable, retryable: true},
		{name: "connect_error", err: &pgconn.ConnectError{Config: &pgconn.Config{Host: "db.internal", User: "secret_user", Database: "secret_db"}}, wantCode: aipstatus.CodeUnavailable, wantReas: ReasonUnavailable, retryable: true},
		{name: "safe_to_retry", err: fakeSafeRetryError{}, wantCode: aipstatus.CodeUnavailable, wantReas: ReasonUnavailable, retryable: true},
		{name: "unknown_error", err: errors.New("unexpected driver failure"), wantCode: aipstatus.CodeInternal, wantReas: ReasonInternal},
	}

	delay := 250 * time.Millisecond
	mapper := MustNewErrorMapper(ErrorMapperConfig{
		Domain:     aipstatus.MustNewDomain("example.com/books"),
		RetryDelay: delay,
	})

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mapped := mapper.Map(tc.err)
			statusErr, ok := aipstatus.FromError(mapped)
			if !ok {
				t.Fatalf("Map(%v) did not return *aipstatus.Error", tc.err)
			}
			if statusErr.Code() != tc.wantCode {
				t.Errorf("Code() = %v, want %v", statusErr.Code(), tc.wantCode)
			}
			info := statusErr.ErrorInfo()
			if info.Reason != tc.wantReas || info.Domain != "example.com/books" {
				t.Errorf("ErrorInfo() = %+v, want reason=%q domain=%q", info, tc.wantReas, "example.com/books")
			}
			if len(info.Metadata) != 0 {
				t.Errorf("ErrorInfo().Metadata = %v, want empty", info.Metadata)
			}
			if !errors.Is(mapped, tc.err) {
				t.Errorf("errors.Is(mapped, orig) = false")
			}
			retryInfo, hasRetry := aipstatus.DetailAs[aipstatus.RetryInfo](mapped)
			if hasRetry != tc.retryable {
				t.Errorf("hasRetry = %v, want %v", hasRetry, tc.retryable)
			}
			if tc.retryable && retryInfo.RetryDelay != delay {
				t.Errorf("RetryDelay = %v, want %v", retryInfo.RetryDelay, delay)
			}
		})
	}
}

func TestMapErrorSQLStatesAndZeroSchemaLeaks(t *testing.T) {
	sentinels := map[string]string{
		"Severity":            "SENTINEL_SEV_901",
		"SeverityUnlocalized": "SENTINEL_SEV_UNLOC_902",
		"Message":             "SENTINEL_MSG_903",
		"Detail":              "SENTINEL_DETAIL_904",
		"Hint":                "SENTINEL_HINT_905",
		"InternalQuery":       "SENTINEL_QUERY_906",
		"Where":               "SENTINEL_WHERE_907",
		"SchemaName":          "SENTINEL_SCHEMA_908",
		"TableName":           "SENTINEL_TABLE_909",
		"ColumnName":          "SENTINEL_COLUMN_910",
		"DataTypeName":        "SENTINEL_TYPE_911",
		"ConstraintName":      "SENTINEL_CONSTRAINT_912",
		"File":                "SENTINEL_FILE_913",
		"Routine":             "SENTINEL_ROUTINE_914",
	}

	cases := []struct {
		sqlState  string
		wantCode  aipstatus.Code
		wantReas  string
		retryable bool
	}{
		{sqlState: "23505", wantCode: aipstatus.CodeAlreadyExists, wantReas: ReasonAlreadyExists},
		{sqlState: "23503", wantCode: aipstatus.CodeFailedPrecondition, wantReas: ReasonForeignKeyViolation},
		{sqlState: "23P01", wantCode: aipstatus.CodeAborted, wantReas: ReasonExclusionConflict},
		{sqlState: "23502", wantCode: aipstatus.CodeInvalidArgument, wantReas: ReasonInvalidArgument},
		{sqlState: "23514", wantCode: aipstatus.CodeInvalidArgument, wantReas: ReasonInvalidArgument},
		{sqlState: "22P02", wantCode: aipstatus.CodeInvalidArgument, wantReas: ReasonInvalidArgument},
		{sqlState: "22001", wantCode: aipstatus.CodeInvalidArgument, wantReas: ReasonInvalidArgument},
		{sqlState: "40001", wantCode: aipstatus.CodeAborted, wantReas: ReasonSerializationFailure, retryable: true},
		{sqlState: "40P01", wantCode: aipstatus.CodeAborted, wantReas: ReasonDeadlockDetected, retryable: true},
		{sqlState: "40003", wantCode: aipstatus.CodeAborted, wantReas: ReasonTxAborted, retryable: true},
		{sqlState: "55P03", wantCode: aipstatus.CodeUnavailable, wantReas: ReasonLockNotAvailable, retryable: true},
		{sqlState: "25P02", wantCode: aipstatus.CodeAborted, wantReas: ReasonTxAborted},
		{sqlState: "25006", wantCode: aipstatus.CodeFailedPrecondition, wantReas: ReasonReadOnlyTx},
		{sqlState: "57014", wantCode: aipstatus.CodeCancelled, wantReas: ReasonQueryCancelled},
		{sqlState: "57P01", wantCode: aipstatus.CodeUnavailable, wantReas: ReasonUnavailable, retryable: true},
		{sqlState: "08006", wantCode: aipstatus.CodeUnavailable, wantReas: ReasonUnavailable, retryable: true},
		{sqlState: "53300", wantCode: aipstatus.CodeUnavailable, wantReas: ReasonUnavailable, retryable: true},
		{sqlState: "42501", wantCode: aipstatus.CodePermissionDenied, wantReas: ReasonPermissionDenied},
		{sqlState: "42P01", wantCode: aipstatus.CodeInternal, wantReas: ReasonInternal},
		{sqlState: "XX000", wantCode: aipstatus.CodeInternal, wantReas: ReasonInternal},
		{sqlState: "", wantCode: aipstatus.CodeInternal, wantReas: ReasonInternal},
		{sqlState: "1", wantCode: aipstatus.CodeInternal, wantReas: ReasonInternal},
	}

	delay := 100 * time.Millisecond
	mapper := MustNewErrorMapper(ErrorMapperConfig{RetryDelay: delay})
	seenMetaKeys := make(map[string]map[string]struct{})

	for _, tc := range cases {
		t.Run("sqlstate_"+tc.sqlState, func(t *testing.T) {
			pgErr := &pgconn.PgError{
				Severity:            sentinels["Severity"],
				SeverityUnlocalized: sentinels["SeverityUnlocalized"],
				Code:                tc.sqlState,
				Message:             sentinels["Message"],
				Detail:              sentinels["Detail"],
				Hint:                sentinels["Hint"],
				Position:            42,
				InternalPosition:    7,
				InternalQuery:       sentinels["InternalQuery"],
				Where:               sentinels["Where"],
				SchemaName:          sentinels["SchemaName"],
				TableName:           sentinels["TableName"],
				ColumnName:          sentinels["ColumnName"],
				DataTypeName:        sentinels["DataTypeName"],
				ConstraintName:      sentinels["ConstraintName"],
				File:                sentinels["File"],
				Line:                99,
				Routine:             sentinels["Routine"],
			}
			wrapped := fmt.Errorf("exec query: %w", pgErr)
			mapped := mapper.Map(wrapped)

			statusErr, ok := aipstatus.FromError(mapped)
			if !ok {
				t.Fatalf("Map(%q) did not produce *aipstatus.Error", tc.sqlState)
			}
			if statusErr.Code() != tc.wantCode {
				t.Errorf("Code() = %v, want %v", statusErr.Code(), tc.wantCode)
			}
			info := statusErr.ErrorInfo()
			if info.Reason != tc.wantReas {
				t.Errorf("Reason = %q, want %q", info.Reason, tc.wantReas)
			}
			if info.Domain != DefaultErrorDomain {
				t.Errorf("Domain = %q, want %q", info.Domain, DefaultErrorDomain)
			}

			if extracted, ok := errors.AsType[*pgconn.PgError](mapped); !ok || extracted != pgErr {
				t.Errorf("errors.AsType[*pgconn.PgError](mapped) failed: got %v, want %v", extracted, pgErr)
			}

			for field, sentinel := range sentinels {
				if strings.Contains(statusErr.Message(), sentinel) {
					t.Errorf("client Message() leaked %s (%q): %q", field, sentinel, statusErr.Message())
				}
				if strings.Contains(statusErr.Error(), sentinel) {
					t.Errorf("client Error() leaked %s (%q): %q", field, sentinel, statusErr.Error())
				}
				if strings.Contains(info.Reason, sentinel) || strings.Contains(info.Domain, sentinel) {
					t.Errorf("ErrorInfo leaked %s (%q): %+v", field, sentinel, info)
				}
				for k, v := range info.Metadata {
					if strings.Contains(k, sentinel) || strings.Contains(v, sentinel) {
						t.Errorf("ErrorInfo.Metadata leaked %s (%q): %q=%q", field, sentinel, k, v)
					}
				}
			}

			keySet := make(map[string]struct{}, len(info.Metadata))
			for k := range info.Metadata {
				keySet[k] = struct{}{}
			}
			reasonKey := info.Domain + "/" + info.Reason
			if prev, exists := seenMetaKeys[reasonKey]; exists {
				if diff := cmp.Diff(prev, keySet); diff != "" {
					t.Errorf("non-uniform metadata keys for %s (-prev +got):\n%s", reasonKey, diff)
				}
			} else {
				seenMetaKeys[reasonKey] = keySet
			}

			retryInfo, hasRetry := aipstatus.DetailAs[aipstatus.RetryInfo](mapped)
			if hasRetry != tc.retryable {
				t.Errorf("hasRetry = %v, want %v", hasRetry, tc.retryable)
			}
			if tc.retryable && retryInfo.RetryDelay != delay {
				t.Errorf("RetryDelay = %v, want %v", retryInfo.RetryDelay, delay)
			}
		})
	}
}

func TestErrorMapperConstraintOverridesAndForeignKeyCode(t *testing.T) {
	sentinelCause := errors.New("custom domain cause")
	emailStatus := aipstatus.MustNew(
		aipstatus.CodeAlreadyExists,
		"A user with this email already exists.",
		aipstatus.ErrorInfo{Reason: "USER_EMAIL_EXISTS", Domain: "example.com/users"},
		aipstatus.Options{
			Cause: sentinelCause,
			Details: []aipstatus.Detail{
				aipstatus.BadRequest{
					FieldViolations: []aipstatus.FieldViolation{
						{Field: "email", Description: "Email must be unique.", Reason: "DUPLICATE_VALUE"},
					},
				},
			},
		},
	)

	explicitCause := errors.New("mapper explicit cause")
	mapper := MustNewErrorMapper(ErrorMapperConfig{
		ForeignKeyCode: aipstatus.CodeNotFound,
		Constraints: map[string]*aipstatus.Error{
			"users_email_key": emailStatus,
		},
		ConstraintMappers: []func(*pgconn.PgError) *aipstatus.Error{
			func(pgErr *pgconn.PgError) *aipstatus.Error {
				if pgErr.ConstraintName == "orders_total_check" {
					return aipstatus.MustNew(
						aipstatus.CodeInvalidArgument,
						"Order total must be positive.",
						aipstatus.ErrorInfo{Reason: "INVALID_ORDER_TOTAL", Domain: "example.com/orders"},
					)
				}
				return nil
			},
			func(pgErr *pgconn.PgError) *aipstatus.Error {
				if pgErr.ConstraintName == "orders_explicit_cause" {
					return aipstatus.MustNew(
						aipstatus.CodeFailedPrecondition,
						"Order state invalid.",
						aipstatus.ErrorInfo{Reason: "ORDER_STATE_INVALID", Domain: "example.com/orders"},
						aipstatus.Options{Cause: explicitCause},
					)
				}
				if pgErr.ConstraintName == "orders_uninit" {
					return &aipstatus.Error{}
				}
				return nil
			},
		},
	})

	emailPgErr := &pgconn.PgError{Code: "23505", ConstraintName: "users_email_key"}
	gotEmail := mapper.Map(emailPgErr)
	if aipstatus.CodeOf(gotEmail) != aipstatus.CodeAlreadyExists {
		t.Fatalf("email constraint code = %v, want ALREADY_EXISTS", aipstatus.CodeOf(gotEmail))
	}
	if !errors.Is(gotEmail, sentinelCause) {
		t.Errorf("email constraint lost existing cause")
	}
	if gotPg, ok := errors.AsType[*pgconn.PgError](gotEmail); !ok || gotPg != emailPgErr {
		t.Errorf("email constraint lost pgErr cause")
	}
	br, ok := aipstatus.DetailAs[aipstatus.BadRequest](gotEmail)
	if !ok || len(br.FieldViolations) != 1 || br.FieldViolations[0].Field != "email" {
		t.Errorf("email constraint lost BadRequest detail: %+v", br)
	}

	checkPgErr := &pgconn.PgError{Code: "23514", ConstraintName: "orders_total_check"}
	gotCheck := mapper.Map(checkPgErr)
	if aipstatus.CodeOf(gotCheck) != aipstatus.CodeInvalidArgument {
		t.Fatalf("check mapper code = %v, want INVALID_ARGUMENT", aipstatus.CodeOf(gotCheck))
	}
	if gotPg, ok := errors.AsType[*pgconn.PgError](gotCheck); !ok || gotPg != checkPgErr {
		t.Errorf("check mapper did not attach pgErr cause")
	}

	explicitPgErr := &pgconn.PgError{Code: "23514", ConstraintName: "orders_explicit_cause"}
	gotExplicit := mapper.Map(explicitPgErr)
	if !errors.Is(gotExplicit, explicitCause) {
		t.Errorf("explicit mapper did not preserve explicit cause")
	}

	uninitPgErr := &pgconn.PgError{Code: "23514", ConstraintName: "orders_uninit"}
	gotUninit := mapper.Map(uninitPgErr)
	if aipstatus.CodeOf(gotUninit) != aipstatus.CodeInvalidArgument {
		t.Errorf("uninitialized mapper return should fall back to SQLSTATE, got %v", aipstatus.CodeOf(gotUninit))
	}

	fkPgErr := &pgconn.PgError{Code: "23503", ConstraintName: "books_publisher_fkey"}
	gotFK := mapper.Map(fkPgErr)
	if aipstatus.CodeOf(gotFK) != aipstatus.CodeNotFound {
		t.Errorf("custom FK code = %v, want NOT_FOUND", aipstatus.CodeOf(gotFK))
	}
}

func assertPanics(t *testing.T, fn func()) {
	t.Helper()
	defer func() {
		if recover() == nil {
			t.Fatalf("expected panic, got none")
		}
	}()
	fn()
}

func BenchmarkErrorMapperMap(b *testing.B) {
	mapper := MustNewErrorMapper(ErrorMapperConfig{RetryDelay: 100 * time.Millisecond})
	pgErr := &pgconn.PgError{
		Code:           "40001",
		Message:        "could not serialize access due to concurrent update",
		TableName:      "books",
		ConstraintName: "books_pkey",
	}
	b.ReportAllocs()
	var sink error
	for b.Loop() {
		sink = mapper.Map(pgErr)
	}
	_ = sink
}
