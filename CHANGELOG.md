# Changelog

All notable changes to golang-aip are documented in this file.
## [0.2.0] - 2026-12-30

### Features

- **fields**: Add CamelCaseAliases option to Schema
- **proto**: Forward CamelCaseAliases in FieldSchemaOptions

## [0.1.0] - 2026-12-30

### Features

- **aipstatus**: Add structured status errors, Domain factory, and match helpers
- **resourcename**: Add resource name patterns, descriptors, IDs, and Unicode NFC
- **fields**: Add field masks, field behaviors, views, and request context
- **codes**: Add standardized codes, Accept-Language parsing, and locale negotiation
- **values**: Add standard field formats, ranges, quantities, and redaction
- **filtering**: Add filter parser, schema type checker, and evaluator
- **ordering**: Add order-by parser, schema resolver, and in-memory sorter
- **pagination**: Add authenticated page tokens, fingerprints, and keyset helpers
- **unreachable**: Add partial-success unreachable tracker and up-scoping
- **etag**: Add RFC 7232 ETag parsing, hashing, and conditional matching
- **idempotency**: Add request ID validation, lease-fenced runner, and validate-only helpers
- **lifecycle**: Add delete, soft-delete, expiration, purge, revision, and state helpers
- **lro**: Add long-running operation manager, codec, policies, and jobs
- **batch**: Add generic batch policy, hoisting reconciliation, and partial success
- **proto**: Add protobuf status, field mask, ApplyUpdate, schema, resource, and LRO adapters
- **http**: Add HTTP error envelope, ETag, query, field mask, locale, and middleware adapters
- **grpc**: Add gRPC status, metadata, locale, and unary/stream interceptors
- **connect**: Add Connect error, header, locale, and server interceptor adapters
- **postgres**: Add Style-A PostgreSQL SQL compiler with ResourceName B-tree mapping
- **pgx**: Add pgx/v5 error mapper, RunTx, batch/COPY, stores, and PG 16/18 EXPLAIN suites

