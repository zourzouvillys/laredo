# Changelog

All notable changes to this project will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

## [0.5.0] - 2026-12-19

### Added
- **`memory.DiscardRows()`** (`CompiledTarget` option): keep only the compiled
  object for each row, not a copy of the source row. Cuts retained heap for
  tables of many small rows (a 20,000-row test table went from ~445 to ~94
  bytes per row). `ExportSnapshot` then returns an error and
  `SupportsConsistentSnapshot` reports `false`; do not combine it with a
  snapshot store. See the In-Memory Targets guide.

### Changed
- Dependency updates: the `golang.org/x`, AWS SDK, pgx, OpenTelemetry and
  testcontainers groups (#82), `klauspost/compress` 1.20.2 (#83). Modules that
  depend on laredo inherit these minimums.

## [0.3.0] – [0.4.0] - 2026-07-01 – 2026-11-10

The entries below shipped across v0.3.0 and v0.4.0. The changelog was not cut
when those tags were made, so they are recorded together rather than guessed
apart.

### Added
- **Archive source** (`source/archive`, EDR-0006): replay a snapshotter archive
  (base snapshot + diffs + manifest) from disk as a `SyncSource`, so an engine can
  start with no database — for offline backup/restore, immediate startup, and
  seeding local development. Configured with `type = archive` (alias `file`),
  reusing the EDR-0005 `store` / `store_config` / `format` / `key_prefix` wiring.
  It follows a growing archive and re-baselines on wholesale replacement, and
  resumes across restarts via a `state_path`. `group = true` expands one block into
  one single-table source per referencing table, deriving each table's `key_prefix`
  from `<schema>.<table>/`. See the Archive Source guide.
- **laredo CLI**: `laredo archive export` produces an archive from a PostgreSQL
  source — one-shot (a base snapshot recording the schema), or `--follow` for a
  live base-plus-diffs archive. The latter uses the new `snapshotter/sourcesub`
  adapter, which presents any `SyncSource` as a `snapshotter.Subscription` so the
  snapshotter `Writer` can materialize any source, not just a fan-out.
- **snapshotter**: the manifest gained an optional `Columns` field (additive, no
  version bump) so an archive carries its schema and round-trips losslessly; the
  `Writer` records it via the new optional `snapshotter.SchemaProvider` interface,
  and `snapshotter.WriteBaseSnapshot` writes a one-shot base-snapshot archive.
- **Observability**: `EngineObserver.OnReBaselineTriggered(sourceID)`, surfaced as
  `laredo_source_rebaseline_total` (Prometheus) / `laredo.source.rebaseline`
  (OTel) — counts mid-stream re-baselines for any source (archive replacement,
  PostgreSQL reconnect), which were previously invisible in metrics.
- **Tests**: an end-to-end tier (`test/e2e`, build tag `e2e`, `make test-e2e`, run
  in CI) — a full server assembled from HOCON config exercised over the real Query
  gRPC, with no external services.

### Fixed
- **Engine: a failed source is retried forever instead of abandoned.** A
  failed `Init`, a failed baseline, or a stream that ends in an error used to
  end the source's goroutine and leave every pipeline on it in `ERROR`, serving
  the rows it already held, until the process restarted. The engine now waits
  (1s doubling to 30s, jittered, reset after a stream that stayed up a minute),
  closes the source, and runs it again from `Init`, as a new process would. It
  keeps doing so until `Stop`. Targets keep their rows meanwhile, and `OnInit`
  is not run again. A source stopped on purpose (`ErrorStopSource`,
  `ErrorStopAll`, or every pipeline already in `ERROR`) is not retried, and a
  pipeline isolated by `ErrorIsolate` stays isolated. Tune it with
  `WithSourceRetry(SourceRetry{...})`. Each failure's `OnSourceDisconnected`
  reason ends `; retrying in <d> (attempt <n>)`.
- **A re-baseline removes rows the source no longer has.** Baseline rows only
  inserted and overwrote, so a row deleted at the source while a pipeline was
  not streaming survived every later re-baseline. Targets that implement the new
  optional `SweepingTarget` interface (`memory.IndexedTarget` and
  `memory.CompiledTarget` do) record the keys a baseline delivers and, once it
  completes, remove the rest as deletes, notifying listeners. A baseline that
  fails part way removes nothing. `IndexedTarget` also no longer leaves a
  duplicate entry in a non-unique index when a re-baseline overwrites a row.
- **Engine**: a `Reload` (or any streaming-dependent operation) issued immediately
  after `AwaitReady` could permanently drop a pipeline's streamed changes.
  Readiness was signaled before the per-pipeline change buffers were created, and
  buffer setup only covered pipelines *currently* `STREAMING`; a reload that
  flipped a pipeline to `BASELINING` during that window left it with no buffer, so
  every later change was dropped (`buf == nil`). Buffers are now created for every
  pipeline on a source — delivery is gated on `STREAMING` downstream regardless.
- **laredo CLI**: every server-talking command failed with "context canceled". The
  request-context helper deferred its cancel and returned an already-canceled
  context; it now releases the timer on process exit instead.

### Changed
- **Cascading fan-out source** (`source/fanout`): `Pause` is now a true pause —
  `Stream` buffers incoming changes and forwards nothing while paused, and
  `Resume` flushes the backlog. The upstream client connection is kept, so resume
  needs no re-snapshot. Previously `Pause`/`Resume` only flipped reported state.

### Added
- **laredo CLI**: `laredo archive reconstruct --at <position>` materializes a
  table's state as of a source position from the snapshotter's cold archive
  (EDR-0003's point-in-time reconstruction, now exposed as a command). It reads
  object storage directly — local or s3, via `snapshotter/destwire` — so it works
  offline (forensics, onboard), with no `laredo-server` connection. Prints the
  rows and the effective position as JSON.
- **snapshotter/laredo-server**: S3 cold-tier archives from HOCON (EDR-0005).
  Extracted the snapshotter binary's destination/format building into a new
  importable `snapshotter/destwire` package (`BuildDestination`, `BuildFormats`,
  `AmbientAWSConfig`); `laredo-snapshotter` now delegates to it, and
  `laredo-server` accepts `archive.store = s3` through the same path — one wiring,
  no duplication. S3 uses the ambient AWS credential chain (env / IRSA /
  instance-role); named profiles and assume-role for the server archive remain
  future work.
- **laredo-server**: Cold-tier archive from HOCON (EDR-0005). A
  `replication-fanout` target may carry an `archive { store, store_config,
  format, key_prefix }` block; `laredo-server` builds a `snapshotter.Reader` and
  registers it via `replication.WithArchive` for the target's `(schema, table)`,
  so clients that fall behind the in-memory journal replay from the cold archive
  (`SYNC_MODE_REPLAY_ARCHIVE`) instead of taking a full live re-snapshot. New
  `config.BuildArchiveReader`. `store = local` is supported (the offline-first /
  onboard case); `store = s3` is rejected with a clear error pending a shared
  destination-builder. A missing/empty archive degrades to the live path; a bad
  archive block fails startup loudly.
- **laredo-server**: Serve a fan-out straight from HOCON. A `type =
  replication-fanout` target is now a first-class config target type, and the
  stock binary mounts a single engine-global `LaredoReplicationService` (routing
  by table) on a dedicated listener — default port `4002`, separate from the
  OAM/Query port — whenever any fan-out target is configured. The target's
  `journal`, in-memory `snapshot` retention, `client_buffer`, `max_clients`, and
  `heartbeat_interval` map onto `target/fanout.New` options; a top-level
  `fanout { grpc { port } }` block overrides the listener port. New
  `service.EnableReplication` mounts the handler like `EnableOAM` / `EnableQuery`.
  See ADR-007 (amends ADR-005).
- **Fan-out replication**: Per-subscription server-side filtering. A `Sync`
  client can attach AND-combined column predicates (`equals`, `prefix`, `in`) via
  the new `SyncRequest.filters` field; the server applies them uniformly across
  the snapshot, journal catch-up, and live phases, so excluded rows never cross
  the wire. Enables partition scoping (e.g. one tenant's slice of a shared table)
  from a single fan-out target.
- **Fan-out client**: `WithFilterEquals`, `WithFilterPrefix`, and `WithFilterIn`
  options to set a subscription filter.
- **Fan-out replication**: Cold-tier replay (`SYNC_MODE_REPLAY_ARCHIVE`). A `Sync`
  client whose position predates the in-memory journal can be resumed from the
  cold archive written by `laredo-snapshotter` (base snapshot + diffs) instead of
  a full live re-snapshot, then handed off gaplessly to the hot journal and live
  stream. Register an archive per table with `replication.WithArchive`; any
  archive problem falls back to a full live snapshot before any data is sent. See
  EDR-0002.
- **Snapshotter**: `snapshotter.Reader` — the read-side inverse of `Writer`
  (`LoadManifest`, `ReadSnapshot` / `ReadDiff`, and `Plan` chain selection), plus
  exported `ManifestObjectKey` / `ArtifactObjectKey` helpers, so consumers can
  reconstruct a table from the archive.
- **Snapshotter**: Point-in-time reconstruction — `Reader.ReconstructAsOf` (and
  `PlanAsOf`) materialize a table's full state as of any source position from the
  archive (newest base snapshot + the folded diffs up to it), returning the rows
  and the effective position. Library-only; see EDR-0003.
- **Cascading replication**: `source/fanout` — a `SyncSource` that consumes an
  upstream laredo fan-out, so a downstream engine can treat a fan-out as a source
  (edge / regional trees) without each leaf holding a PostgreSQL slot. Inherits
  snapshot, resume, cold-tier replay, and failover from `client/fanout`; orders
  positions with a pluggable comparator (default PostgreSQL-LSN). See EDR-0004.
- **Fan-out client**: `Columns()` (table schema from the handshake) and
  `ListenWithPosition` (change listener that also receives the source position).
- **Fan-out replication**: the `Sync` handshake now carries the table's column
  definitions, so cascading consumers can discover the schema.

## [0.2.0] - 2026-04-14

### Added
- **PostgreSQL source**: Publication sync on startup — add/remove tables and update publish operations without drop/recreate
- **PostgreSQL source**: Row filters and column lists for publications (PostgreSQL 15+)
- **PostgreSQL source**: Ephemeral mode automatically triggers a full re-baseline on reconnect
- **PostgreSQL source**: `BeforeConnect` hook for per-connection config mutation
- **Fan-out replication**: Delta-from-snapshot sync mode — clients can use a local snapshot and receive only the journal delta until they reach live
- **Fan-out replication**: Atomic handoff — the journal is pinned during snapshot send so clients see no gaps between snapshot and live stream

### Changed
- Dependency bumps: `lodash`, `github.com/aws/aws-sdk-go-v2/service/kinesis`, `path-to-regexp`, `go.opentelemetry.io/otel/sdk`, `github.com/aws/aws-sdk-go-v2/service/s3`, `github.com/aws/aws-sdk-go-v2/aws/protocol/eventstream`, `google.golang.org/grpc`, `picomatch`, `brace-expansion`

### Removed
- Dead stub files in `internal/engine/` (`pipeline.go`, `ttl.go`, `shutdown.go`) that were unused scaffolding; their responsibilities live in the root `laredo` package engine

## [0.1.0] - 2026-03-22

### Added
- **Kinesis source**: DynamoDB checkpoint for ACK/resume, S3 manifest schema discovery, shard split/merge handling
- **Fan-out client**: `LocalSnapshotPath` for fast restart, `WithIndex`/`LookupByIndex` for secondary indexes
- **OAM service**: `WatchStatus` server-streaming RPC for real-time event monitoring
- **Query service**: `Subscribe` server-streaming RPC with optional replay of existing rows
- **Docker**: `--init-dir` flag for `/docker-entrypoint-init.d/` config merging pattern
- **GoReleaser**: SHA-256 checksums, SPDX SBOM generation
- **CI**: Code coverage reporting in step summary
- **Tests**: Fan-out client unit tests, PG reconnect integration test, fan-out multi-client E2E test, fan-out benchmarks, test data generators
- **Docs**: Fan-out client library guide, custom source/target implementation guides, environment variables reference, error codes reference, four operational runbooks (slot invalidation, reset source, snapshot restore, scaling fan-out), gRPC API reference for Replication service
- `CONTRIBUTING.md` with development workflow and code style guide

[Unreleased]: https://github.com/zourzouvillys/laredo/compare/v0.5.0...HEAD
[0.5.0]: https://github.com/zourzouvillys/laredo/compare/v0.4.0...v0.5.0
[0.4.0]: https://github.com/zourzouvillys/laredo/compare/v0.3.0...v0.4.0
[0.3.0]: https://github.com/zourzouvillys/laredo/compare/v0.2.0...v0.3.0
[0.2.0]: https://github.com/zourzouvillys/laredo/compare/v0.1.0...v0.2.0
[0.1.0]: https://github.com/zourzouvillys/laredo/releases/tag/v0.1.0
