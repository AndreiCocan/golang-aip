CREATE TABLE parent_orgs (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL
);

CREATE TABLE items (
    id TEXT PRIMARY KEY,
    org_id TEXT NOT NULL REFERENCES parent_orgs (id),
    sku TEXT NOT NULL,
    code TEXT NOT NULL,
    title TEXT NOT NULL,
    description TEXT,
    category TEXT NOT NULL,
    price NUMERIC(12, 2) NOT NULL CHECK (price >= 0),
    priority INTEGER NOT NULL DEFAULT 0,
    rank INTEGER,
    active BOOLEAN NOT NULL DEFAULT TRUE,
    big_counter NUMERIC(20, 0) NOT NULL DEFAULT 0,
    duration INTERVAL NOT NULL DEFAULT '0 seconds'::interval,
    author_name TEXT,
    tags TEXT[] NOT NULL DEFAULT '{}',
    labels JSONB,
    attrs JSONB NOT NULL DEFAULT '{}'::jsonb,
    line_items JSONB,
    search_vec TSVECTOR GENERATED ALWAYS AS (
        to_tsvector('english', coalesce(title, '') || ' ' || coalesce(description, ''))
    ) STORED,
    secret_token TEXT NOT NULL DEFAULT '',
    immutable_tag TEXT NOT NULL DEFAULT '',
    etag TEXT NOT NULL DEFAULT '"v0"',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    delete_time TIMESTAMPTZ,
    purge_time TIMESTAMPTZ,
    expire_time TIMESTAMPTZ
);

CREATE INDEX idx_items_cat_price
    ON items (category, price);

CREATE UNIQUE INDEX idx_items_sku
    ON items (sku);

CREATE INDEX idx_items_code_pat
    ON items (code text_pattern_ops);

CREATE INDEX idx_items_tags_gin
    ON items USING gin (tags array_ops);

CREATE INDEX idx_items_labels_gin
    ON items USING gin (labels jsonb_ops);

CREATE INDEX idx_items_attrs_path
    ON items USING gin (attrs jsonb_path_ops);

CREATE INDEX idx_items_search_gin
    ON items USING gin (search_vec);

CREATE INDEX idx_items_title_trgm
    ON items USING gin (title gin_trgm_ops);

CREATE INDEX idx_items_created_id_desc
    ON items (created_at DESC, id DESC);

CREATE INDEX idx_items_prio_desc_id_asc
    ON items (priority DESC, id ASC);

CREATE INDEX idx_items_active_created
    ON items (created_at DESC, id DESC)
    WHERE delete_time IS NULL;

CREATE INDEX idx_items_purge_due
    ON items (purge_time)
    WHERE purge_time IS NOT NULL;

CREATE INDEX idx_items_expire_time
    ON items (expire_time)
    WHERE expire_time IS NOT NULL;

CREATE TABLE revisions (
    parent_id TEXT NOT NULL,
    revision_id TEXT NOT NULL,
    snapshot JSONB NOT NULL,
    create_time TIMESTAMPTZ NOT NULL,
    author TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (parent_id, revision_id)
);

CREATE INDEX revisions_latest_idx
    ON revisions (parent_id, create_time DESC, revision_id ASC);

CREATE TABLE revision_aliases (
    parent_id TEXT NOT NULL,
    alias_id TEXT NOT NULL,
    revision_id TEXT NOT NULL,
    PRIMARY KEY (parent_id, alias_id),
    FOREIGN KEY (parent_id, revision_id)
        REFERENCES revisions (parent_id, revision_id)
        ON DELETE CASCADE
);

CREATE TABLE scoped_resources (
    org_id TEXT NOT NULL,
    resource_id TEXT NOT NULL,
    title TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (org_id, resource_id)
);

CREATE INDEX idx_scoped_resources_org_res_pat
    ON scoped_resources (org_id, resource_id text_pattern_ops);
