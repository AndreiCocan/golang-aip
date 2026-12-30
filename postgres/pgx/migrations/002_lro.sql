CREATE TABLE IF NOT EXISTS "aip_long_running_operations" (
    "name" TEXT NOT NULL PRIMARY KEY,
    "parent" TEXT NOT NULL DEFAULT '',
    "target" TEXT NOT NULL DEFAULT '',
    "metadata_type_url" TEXT,
    "metadata_data" BYTEA,
    "done" BOOLEAN NOT NULL DEFAULT FALSE,
    "response_type_url" TEXT,
    "response_data" BYTEA,
    "error_json" JSONB,
    "cancelled" BOOLEAN NOT NULL DEFAULT FALSE,
    "create_time" TIMESTAMPTZ NOT NULL,
    "update_time" TIMESTAMPTZ NOT NULL,
    "expire_time" TIMESTAMPTZ,
    CHECK (NOT "done" OR ("response_type_url" IS NOT NULL) <> ("error_json" IS NOT NULL)),
    CHECK ("done" OR ("response_type_url" IS NULL AND "response_data" IS NULL AND "error_json" IS NULL)),
    CHECK ("response_type_url" IS NOT NULL OR "response_data" IS NULL),
    CHECK ("metadata_type_url" IS NOT NULL OR "metadata_data" IS NULL)
);

CREATE INDEX IF NOT EXISTS "aip_long_running_operations_parent_create_idx"
    ON "aip_long_running_operations" ("parent", "create_time" DESC, "name" DESC);

CREATE INDEX IF NOT EXISTS "aip_long_running_operations_create_idx"
    ON "aip_long_running_operations" ("create_time" DESC, "name" DESC);

CREATE INDEX IF NOT EXISTS "aip_long_running_operations_active_target_idx"
    ON "aip_long_running_operations" ("target", "create_time" DESC, "name" DESC)
    WHERE "target" <> '' AND NOT "done";

CREATE INDEX IF NOT EXISTS "aip_long_running_operations_expire_time_idx"
    ON "aip_long_running_operations" ("expire_time")
    WHERE "expire_time" IS NOT NULL;
