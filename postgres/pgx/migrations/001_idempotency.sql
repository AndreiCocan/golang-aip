CREATE TABLE IF NOT EXISTS "aip_idempotency_records" (
    "scope" TEXT NOT NULL,
    "request_id" TEXT NOT NULL,
    "state" SMALLINT NOT NULL CHECK ("state" IN (1, 2, 3)),
    "lease_token" TEXT NOT NULL DEFAULT '',
    "fingerprint" BYTEA,
    "response" BYTEA,
    "error_json" JSONB,
    "created_at" TIMESTAMPTZ NOT NULL,
    "expires_at" TIMESTAMPTZ,
    "lease_expires_at" TIMESTAMPTZ,
    PRIMARY KEY ("scope", "request_id")
);

CREATE INDEX IF NOT EXISTS "aip_idempotency_records_expires_at_idx"
    ON "aip_idempotency_records" ("expires_at")
    WHERE "state" IN (2, 3) AND "expires_at" IS NOT NULL;

CREATE INDEX IF NOT EXISTS "aip_idempotency_records_lease_expires_at_idx"
    ON "aip_idempotency_records" ("lease_expires_at")
    WHERE "state" = 1 AND "lease_expires_at" IS NOT NULL;
