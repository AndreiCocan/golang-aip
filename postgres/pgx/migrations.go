package aippgx

import (
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/AndreiCocan/golang-aip/aipstatus"
	"github.com/AndreiCocan/golang-aip/postgres"
)

const (
	// DefaultIdempotencyTable is the default PostgreSQL table name used by
	// [IdempotencyStore] and [IdempotencyMigrationSQL].
	DefaultIdempotencyTable = "aip_idempotency_records"
	// DefaultLROTable is the default PostgreSQL table name used by [LROStore]
	// and [LROMigrationSQL].
	DefaultLROTable = "aip_long_running_operations"
)

// Migrations embeds the default PostgreSQL DDL migration files under
// migrations/*.sql for [IdempotencyStore] and [LROStore].
//
//go:embed migrations/*.sql
var Migrations embed.FS

// StoreConfig configures [IdempotencyStore], [LROStore],
// [IdempotencyMigrationSQL], and [LROMigrationSQL].
//
// The zero value uses [DefaultIdempotencyTable] or [DefaultLROTable] and
// [DefaultErrorDomain].
type StoreConfig struct {
	// Table overrides the target PostgreSQL table. Zero uses the store default;
	// a table reference with an alias fails validation with [ErrInvalidOption].
	Table postgres.TableRef
	// Domain overrides the [aipstatus.ErrorInfo] domain attached to mapped
	// errors. Nil uses [DefaultErrorDomain]; a non-nil zero-value
	// [*aipstatus.Domain] fails validation with [ErrInvalidOption].
	Domain *aipstatus.Domain
}

type resolvedStoreConfig struct {
	table  postgres.TableRef
	domain *aipstatus.Domain
}

func resolveStoreConfig(defaultTable string, cfg []StoreConfig) (resolvedStoreConfig, error) {
	if len(cfg) > 1 {
		return resolvedStoreConfig{}, fmt.Errorf("%w: at most one StoreConfig may be provided", ErrInvalidOption)
	}
	resolved := resolvedStoreConfig{
		table: postgres.MustNewTableRef("", defaultTable, ""),
	}
	if len(cfg) == 0 {
		return resolved, nil
	}
	sc := cfg[0]
	if !sc.Table.IsZero() {
		if !sc.Table.Alias().IsZero() {
			return resolvedStoreConfig{}, fmt.Errorf("%w: store table reference must not define an alias", ErrInvalidOption)
		}
		resolved.table = sc.Table
	}
	if sc.Domain != nil {
		if sc.Domain.String() == "" {
			return resolvedStoreConfig{}, fmt.Errorf("%w: error domain must not be empty", ErrInvalidOption)
		}
		resolved.domain = sc.Domain
	}
	return resolved, nil
}

// IdempotencyMigrationSQL generates the idempotent PostgreSQL DDL creating the
// [IdempotencyStore] table and its partial expiration indexes for
// [DefaultIdempotencyTable] or a custom table in cfg. Generated index names are
// deterministically bounded to at most [postgres.MaxIdentBytes] UTF-8 bytes.
// Passing more than one [StoreConfig] or an invalid config returns
// [ErrInvalidOption].
func IdempotencyMigrationSQL(cfg ...StoreConfig) (string, error) {
	resolved, err := resolveStoreConfig(DefaultIdempotencyTable, cfg)
	if err != nil {
		return "", err
	}
	tableSQL := resolved.table.SQL()
	base := resolved.table.Name().Raw()

	expiresIdx, err := buildBoundedIdent(base, "_expires_at_idx")
	if err != nil {
		return "", err
	}
	leaseIdx, err := buildBoundedIdent(base, "_lease_expires_at_idx")
	if err != nil {
		return "", err
	}

	var b strings.Builder
	b.Grow(640)
	b.WriteString("CREATE TABLE IF NOT EXISTS ")
	b.WriteString(tableSQL)
	b.WriteString(" (\n")
	b.WriteString("    \"scope\" TEXT NOT NULL,\n")
	b.WriteString("    \"request_id\" TEXT NOT NULL,\n")
	b.WriteString("    \"state\" SMALLINT NOT NULL CHECK (\"state\" IN (1, 2, 3)),\n")
	b.WriteString("    \"lease_token\" TEXT NOT NULL DEFAULT '',\n")
	b.WriteString("    \"fingerprint\" BYTEA,\n")
	b.WriteString("    \"response\" BYTEA,\n")
	b.WriteString("    \"error_json\" JSONB,\n")
	b.WriteString("    \"created_at\" TIMESTAMPTZ NOT NULL,\n")
	b.WriteString("    \"expires_at\" TIMESTAMPTZ,\n")
	b.WriteString("    \"lease_expires_at\" TIMESTAMPTZ,\n")
	b.WriteString("    PRIMARY KEY (\"scope\", \"request_id\")\n")
	b.WriteString(");\n\n")

	b.WriteString("CREATE INDEX IF NOT EXISTS ")
	b.WriteString(expiresIdx)
	b.WriteString("\n    ON ")
	b.WriteString(tableSQL)
	b.WriteString(" (\"expires_at\")\n")
	b.WriteString("    WHERE \"state\" IN (2, 3) AND \"expires_at\" IS NOT NULL;\n\n")

	b.WriteString("CREATE INDEX IF NOT EXISTS ")
	b.WriteString(leaseIdx)
	b.WriteString("\n    ON ")
	b.WriteString(tableSQL)
	b.WriteString(" (\"lease_expires_at\")\n")
	b.WriteString("    WHERE \"state\" = 1 AND \"lease_expires_at\" IS NOT NULL;\n")

	return b.String(), nil
}

// LROMigrationSQL generates the idempotent PostgreSQL DDL creating the
// [LROStore] table, state integrity CHECK constraints, and listing and
// expiration indexes for [DefaultLROTable] or a custom table in cfg. Generated
// index names are deterministically bounded to at most [postgres.MaxIdentBytes]
// UTF-8 bytes. Passing more than one [StoreConfig] or an invalid config returns
// [ErrInvalidOption].
func LROMigrationSQL(cfg ...StoreConfig) (string, error) {
	resolved, err := resolveStoreConfig(DefaultLROTable, cfg)
	if err != nil {
		return "", err
	}
	tableSQL := resolved.table.SQL()
	base := resolved.table.Name().Raw()

	parentIdx, err := buildBoundedIdent(base, "_parent_create_idx")
	if err != nil {
		return "", err
	}
	createIdx, err := buildBoundedIdent(base, "_create_idx")
	if err != nil {
		return "", err
	}
	activeTargetIdx, err := buildBoundedIdent(base, "_active_target_idx")
	if err != nil {
		return "", err
	}
	expireIdx, err := buildBoundedIdent(base, "_expire_time_idx")
	if err != nil {
		return "", err
	}

	var b strings.Builder
	b.Grow(1152)
	b.WriteString("CREATE TABLE IF NOT EXISTS ")
	b.WriteString(tableSQL)
	b.WriteString(" (\n")
	b.WriteString("    \"name\" TEXT NOT NULL PRIMARY KEY,\n")
	b.WriteString("    \"parent\" TEXT NOT NULL DEFAULT '',\n")
	b.WriteString("    \"target\" TEXT NOT NULL DEFAULT '',\n")
	b.WriteString("    \"metadata_type_url\" TEXT,\n")
	b.WriteString("    \"metadata_data\" BYTEA,\n")
	b.WriteString("    \"done\" BOOLEAN NOT NULL DEFAULT FALSE,\n")
	b.WriteString("    \"response_type_url\" TEXT,\n")
	b.WriteString("    \"response_data\" BYTEA,\n")
	b.WriteString("    \"error_json\" JSONB,\n")
	b.WriteString("    \"cancelled\" BOOLEAN NOT NULL DEFAULT FALSE,\n")
	b.WriteString("    \"create_time\" TIMESTAMPTZ NOT NULL,\n")
	b.WriteString("    \"update_time\" TIMESTAMPTZ NOT NULL,\n")
	b.WriteString("    \"expire_time\" TIMESTAMPTZ,\n")
	b.WriteString("    CHECK (NOT \"done\" OR (\"response_type_url\" IS NOT NULL) <> (\"error_json\" IS NOT NULL)),\n")
	b.WriteString("    CHECK (\"done\" OR (\"response_type_url\" IS NULL AND \"response_data\" IS NULL AND \"error_json\" IS NULL)),\n")
	b.WriteString("    CHECK (\"response_type_url\" IS NOT NULL OR \"response_data\" IS NULL),\n")
	b.WriteString("    CHECK (\"metadata_type_url\" IS NOT NULL OR \"metadata_data\" IS NULL)\n")
	b.WriteString(");\n\n")

	b.WriteString("CREATE INDEX IF NOT EXISTS ")
	b.WriteString(parentIdx)
	b.WriteString("\n    ON ")
	b.WriteString(tableSQL)
	b.WriteString(" (\"parent\", \"create_time\" DESC, \"name\" DESC);\n\n")

	b.WriteString("CREATE INDEX IF NOT EXISTS ")
	b.WriteString(createIdx)
	b.WriteString("\n    ON ")
	b.WriteString(tableSQL)
	b.WriteString(" (\"create_time\" DESC, \"name\" DESC);\n\n")

	b.WriteString("CREATE INDEX IF NOT EXISTS ")
	b.WriteString(activeTargetIdx)
	b.WriteString("\n    ON ")
	b.WriteString(tableSQL)
	b.WriteString(" (\"target\", \"create_time\" DESC, \"name\" DESC)\n")
	b.WriteString("    WHERE \"target\" <> '' AND NOT \"done\";\n\n")

	b.WriteString("CREATE INDEX IF NOT EXISTS ")
	b.WriteString(expireIdx)
	b.WriteString("\n    ON ")
	b.WriteString(tableSQL)
	b.WriteString(" (\"expire_time\")\n")
	b.WriteString("    WHERE \"expire_time\" IS NOT NULL;\n")

	return b.String(), nil
}

func buildBoundedIdent(base, suffix string) (string, error) {
	if len(base)+len(suffix) <= postgres.MaxIdentBytes {
		return postgres.QuoteIdent(base + suffix)
	}
	sum := sha256.Sum256([]byte(base + "\x00" + suffix))
	hashTag := "_" + hex.EncodeToString(sum[:4])
	maxBaseBytes := postgres.MaxIdentBytes - len(hashTag) - len(suffix)
	if maxBaseBytes < 0 {
		return "", fmt.Errorf("%w: identifier suffix %q exceeds maximum length", ErrInvalidOption, suffix)
	}
	prefix := truncateUTF8Bytes(base, maxBaseBytes)
	return postgres.QuoteIdent(prefix + hashTag + suffix)
}

func truncateUTF8Bytes(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	n := 0
	for _, r := range s {
		rw := utf8.RuneLen(r)
		if rw < 0 || n+rw > maxBytes {
			break
		}
		n += rw
	}
	return s[:n]
}
