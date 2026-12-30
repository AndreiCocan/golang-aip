// Package postgres compiles API query, mutation, lifecycle, revision, and
// batch plans into parameterized PostgreSQL SQL clauses without requiring a
// database driver at runtime.
//
// # Core Workflow
//
// Define a [Table] once at startup with [NewTable] or [MustNewTable] to map
// API field paths and resource name patterns onto PostgreSQL columns, types,
// primary keys, tie-breakers, and optional ETag columns. All methods on
// [Table] and [Revisions] are immutable and safe for concurrent use.
//
// Call [Table.ValidateFilter] and [Table.ValidateOrder] during startup to
// detect schema drift between API filter or order schemas and the database
// table definition.
//
// # Parameterized Clauses
//
// Every SQL builder returns a [Clause] with PostgreSQL positional placeholders
// ($1, $2, ...) and matching argument values. Identifiers and type names are
// validated and quoted through [Ident], [TableRef], and [PGType]. Composed
// queries can shift placeholder numbering with [Clause.Rebind] or
// [Clause.RebindFrom], or convert to question-mark placeholders for drivers
// and query builders with [Clause.QuestionSQL] and [Clause.Question].
//
// # Operations
//
//   - Filtering: [Table.Filter] and [Table.FilterString] compile filter trees
//     across scalar, array, JSONB, tsvector, trigram, custom, and composite
//     resource name columns with null-safe negation and OR-to-IN collapsing.
//   - Ordering and pagination: [Table.Order], [Table.OrderRaw], and
//     [Table.Paginate] compile deterministic ORDER BY clauses, tuple or
//     factored keyset seek predicates, and LIMIT/OFFSET clauses.
//   - Field masks and mutations: [Table.SelectColumns], [Table.SelectAll],
//     [Table.UpdateSet], [Table.Upsert], and [Table.ETagGuard] compile
//     projections, partial updates (including guarded JSONB path updates),
//     upserts, and optimistic concurrency guards.
//   - Lifecycle and revisions: [Table.Delete], [Table.SoftDelete],
//     [Table.Undelete], [Table.Expunge], [Table.ExpungeDue],
//     [Table.DeleteExpired], [Table.PurgePreview], [Table.PurgeDelete], and
//     [Table.Revisions] manage soft deletion, expiration, bulk purges, and
//     immutable resource snapshots with aliases.
//   - Batch operations: [BatchGet], [Table.BatchGetComposite],
//     [Table.BatchCreate], [Table.BatchUpdate], [BatchDelete],
//     [Table.BatchDeleteComposite], [Table.BatchDeleteWithETags],
//     [BatchSoftDelete], [Table.BatchSoftDeleteComposite], and
//     [Table.BatchSoftDeleteWithETags] compile set-based PostgreSQL statements
//     using UNNEST arrays or VALUES tuples while enforcing the 65535-parameter
//     wire protocol limit.
package postgres
