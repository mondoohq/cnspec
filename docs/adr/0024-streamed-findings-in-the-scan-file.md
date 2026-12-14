# 0024. A scan stores the findings providers stream in the scan file

- **Status:** Proposed
- **Date:** 2026-12-14
- **Deciders:** (to be filled in at review)
- **Consulted / Informed:** owners of the scan file importer; owners of the provider runtime in mql

## Context

[ADR 0023](0023-findings-in-the-scan-file.md) added the `findings` and `finding_sources`
tables to the scan file and one producer for them: queries that construct mql's
`finding.exchange` resource. That route keeps every finding in the runtime as an MQL
resource until the asset's scan ends, which suits findings a query builds a few at a time.

mql adds a second route, finding streams (mql ADR-202612141344): a provider opens a stream
for a finding source it declares, sends batches of `fex.FindingDocument` to the host while a
query runs, and closes the stream. The runtime (`providers.Runtime`) validates each batch and
hands it to a sink the host application installs with `SetFindingsSink`. After the asset's
scan the host calls `FinishFindings`, which returns one verdict per source that had a stream:
complete only if every stream was closed complete, no batch failed and no document was
rejected. The runtime tells every provider it connects that it implements the stream calls
(`ConnectReq.finding_streams`) and decides whether a sink exists when a provider opens a stream,
so a sink installed after the providers connected takes every stream opened afterwards.

The scan file must take these findings too, in the same tables, with the same shape and the
same rule for completeness, so the importer does not need to know which route a finding took.

## Decision

### A sink per asset runtime

`policy/scan/finding_streams.go` implements `providers.FindingsSink` as `streamedFindings`, one
per asset runtime.

- **Installed** in `scanDispatcher.scanSingleAsset`, as its first step, when the scan writes a
  scan file. The asset's main provider was connected by mql's asset explorer before that, and
  streams into the sink all the same (see "Which providers can stream"). That is decided by the same switch `WithServices` takes the SQLite datalake on
  (`UploadResultsV2`), read from the scan's context, because the datalake does not exist yet.
- **Bound** to the asset's data store inside `WithServices`, right before the asset's policies
  run, when the store keeps findings for the asset (`FindingsStore.KeepsFindings`). Until it
  is bound, and after it is unbound, the sink refuses every batch (`errNoScanFile`), which the
  runtime counts as a failed batch: the source becomes incomplete. The sink holds no findings
  in memory while unbound.
- **Writes** each batch through `FindingsStore.WriteFindings`, the call the `finding.exchange`
  route uses.
- **Finished** in `WithServices` after the asset's scan returns, whatever it returned, and
  before the file is finalized and uploaded: the sink is unbound (a write in progress is waited
  for), `FinishFindings` is called, and each verdict is written with `WriteFindingSources`. That
  write uses a context that is not cancelled with the scan, so a cancelled scan still records
  its verdicts.

### Same shape as the `finding.exchange` route

Each streamed document goes through `findingexchange.Normalize`, which reads from it exactly
the values `findingexchange.Convert` takes from a `finding.exchange` resource (id, source, ref,
category, severity, summary, description, references, the first file evidence's path and
SHA-256, properties) and converts them. Both routes therefore store the same fields, with the
same defaults (summary falls back to the ref, category to security, the ref is the group id,
status affected) and the same bounds (ADR 0023, "Bounds"); the validation is one function, not
two copies.

Everything else in a streamed document is dropped: the MRN (mql's runtime clears it already),
timestamps, the status, affected components, remediations, sub-findings, scan errors, every
evidence but the first file evidence, and of that one everything but its path and digest; in
particular its contents, so no matched content is stored. A `VulnerabilityExchange` document
is dropped: the scan file stores findings only. A category or severity rating that has no
`finding.exchange` name is dropped as well.

A dropped document does not fail its batch; the others are written. The sink counts drops per
source (one counter and at most four reasons per source, nothing per finding) and makes the
source incomplete at finish, as a rejected finding does on the `finding.exchange` route.

### Who decides completeness

A source is recorded complete only if all of these hold:

1. mql's runtime saw it complete: every stream opened for it was closed complete, no batch
   failed (including a batch the sink refused or the store failed to write), and no document
   was rejected by the runtime's validation.
2. The sink dropped none of its documents.
3. The asset's scan returned without error and its context was not cancelled.

The provider's `complete` flag is necessary, not sufficient (mql's rule); the host adds what
only it can see. Every source that is not complete is logged as a warning with the runtime's
reasons and the sink's.

The verdict is written with `WriteFindingSources`, whose upsert ANDs with any earlier write for
the same source (ADR 0023). So the two routes merge: a source is complete in the file only if
the `finding.exchange` route and the stream route both said complete, where each has spoken. A
source that only one route observed carries that route's verdict.

### Failed and cancelled scans

Findings written before a failure stay in the file. Every streamed source of a scan that failed
or was cancelled is recorded **incomplete, never absent**: absent means "not observed", which
closes nothing; incomplete means "observed partly", which also closes nothing but tells the
importer the source was seen. A complete verdict there would be wrong even for a stream that
closed complete: the `finding.exchange` queries of the same source may not have run, and the
`finding.exchange` route records nothing when the policy execution fails. A stream left open
because the scan stopped makes its source incomplete through mql's rule as well.

Today a scan whose asset fails is not uploaded (`WithServices` returns before the upload), so
these verdicts reach the importer only once partial scans are uploaded; they are in files kept
with `--output-scan-db`.

### Duplicate ids between the routes: first write wins

`InsertFinding` is `INSERT OR IGNORE` on `(source, id)`. A finding id written by one route and
then by the other keeps the first row, whichever route wrote it. The two routes derive ids the
same way (mql's `fex.DeriveFindingID`), so the same finding reported both ways is stored once.
Which values survive depends on timing: a stream that runs during the policy executes writes
before the `finding.exchange` route, which writes after the execution.

### Concurrent writers share one SQLite connection

Stream batches are written from the runtime's callback goroutine while the policy executor
writes scores and data into the same store. The scan file's schema sets
`locking_mode=EXCLUSIVE`, so the first pooled connection that writes keeps the file locked
until it closes, and a second connection that `database/sql` opens for a concurrent caller
waits on the lock until it reports the database busy. Measured: eight goroutines writing
findings, data, scores and source verdicts did not finish within 40 seconds before this change. The writable
store now has `SetMaxOpenConns(1)`: every caller shares the one connection and `database/sql`
queues them. That also makes the schema's per-connection PRAGMAs hold for every write.
`TestSqliteScanDataStore_ConcurrentWriters` writes 20,480 findings, 1,200 data rows, 1,200
scores and 1,200 source verdicts from eight goroutines and checks that every write succeeds and
every row is there. mql's runtime already serialises the sink calls of one runtime; the store
serialises everything else.

### Which providers can stream

| Provider | Connected | Streams into the sink |
|---|---|---|
| The asset's main provider, a plugin process | by mql's `discovery.AssetExplorer`, before `scanSingleAsset` (roots in `NewAssetExplorer`, discovered children in `AssetExplorer.Connect`) | yes, for streams opened once the sink is installed |
| The same, reconnected after a crash | replays the original connect request, which advertises streams | yes |
| The main provider of a delayed-discovery asset (container registry images) | again by `HandleDelayedDiscovery`, after the sink is installed | yes |
| A peer provider a query starts for a cross-provider resource or field | during the scan, after the sink is installed | yes |
| A builtin or in-process provider | gets the runtime's callback object directly | yes |

Every provider can stream because mql advertises streams on every connect that runs queries and
answers `OpenFindings` for the sink installed at that moment (mql ADR-202612141344). A stream
opened before `scanSingleAsset` installs the sink, which only a provider streaming during
discovery would do, is refused with `FailedPrecondition` and the provider reports "no stream";
nothing is recorded for it. A stream opened after the sink is installed but before it is bound
to the scan file is refused batch by batch (`errNoScanFile`), which makes its source
incomplete.

## Security implications

- Streamed documents come from a provider reading the scanned system and are untrusted, as
  with `finding.exchange`. mql's runtime limits a provider to the sources it declares, bounds
  documents and batches, and clears MRNs; the scan file additionally applies ADR 0023's string
  bounds and UTF-8 repair, and stores only the fields listed above. File contents, which for a
  secret scanner would be the secret, are never stored.
- The sink attributes every document to the asset of the runtime it is installed on, and the
  store's wrapper refuses any other asset MRN. A document carries no identity the scan file
  trusts.
- A provider can mark its own streams complete but cannot make a source complete on its own:
  the host decides (above). A provider that can stream for a source can still make the importer
  close that source's earlier findings by streaming a complete but empty stream; which sources
  a scan file may speak for stays the importer's decision (ADR 0023).
- The single shared connection adds no new access; it changes only how writers queue.

## Performance implications

Measured on a 4-core Linux container (Intel Xeon, 2.3 GHz), go1.27.5, with
`BenchmarkStreamedFindingsIntoScanFile` in `policy/scan/finding_streams_test.go`
(`-benchtime 1x`, three runs each): a provider in a separate process, started by go-plugin as
the coordinator starts installed providers, streams 100,000 synthetic YARA-like findings
(about 200 bytes of protobuf each) through the SDK's `FindingStream`, mql's runtime and the
sink. The memory figures are of the host process; the provider's are not counted.

| Target | Time for 100,000 | Per finding | Go heap, peak (sampled every 10 ms) | Go runtime memory, peak | Host RSS before → peak at end of stream | File |
|---|---|---|---|---|---|---|
| scan file, write-time checksums | 2.02-2.10 s | 20-21 µs | 27 MiB | 39-40 MiB | 71-73 → 142-144 MiB | 19.2 MiB |
| sink, store discards | 0.47-0.60 s | 4.7-6.0 µs | 26-27 MiB | 38-40 MiB | 71-73 → 93-96 MiB | - |

- The Go heap does not grow with the number of findings: 22 MiB peak at 10,000, 27 MiB at
  100,000 and 300,000; 3.5-4.5 MiB stays allocated after the stream. Nothing is kept per
  finding in the host.
- About 15 µs of the 20 µs per finding is the scan file: normalizing, marshaling, the row
  checksum and the SQLite insert. ADR 0023 measured 8.7 µs per finding for the insert alone.
- Resident memory outside the Go runtime grows with the file: 96, 143 and 189 MiB peak at
  10,000, 100,000 and 300,000 findings, from 72 MiB before. That is SQLite's memory in the
  host process (its page cache is configured to 10,000 pages, the rollback journal is kept in
  memory). Writing findings straight into a store, without streaming, grew the resident set by
  38 MiB for 100,000 findings in a separate measurement; the remainder was not attributed.
- `Finalize` vacuums the file with `temp_store=MEMORY`, which raises the peak to 211-216 MiB at
  100,000 findings and 419 MiB at 300,000. That cost belongs to every scan file of that size,
  not to streaming, and was there before this change.

What stays per asset in cnspec is one counter and up to four reasons per source with dropped
documents; mql's runtime keeps one entry per stream and per source.

Sharing one SQLite connection serialises writers. They were serialised already by the exclusive
lock, when they did not fail on it, so no throughput is lost; a writer now waits in
`database/sql` instead of in SQLite's busy handler.

A scan that writes no scan file installs no sink. A provider that tries to stream there gets
one refused `OpenFindings` per stream and reports that it did not stream.

## Consequences

**Positive**

- Findings a provider streams reach the scan file in the shape and bounds of the
  `finding.exchange` route, and the importer reads one table for both.
- Completeness is decided by the host from what it observed, and merged across the routes, so a
  partial or failed run never closes findings.
- Concurrent writes into a scan file no longer stall on the exclusive lock.

**Negative**

- Fields a streamed finding carries beyond `finding.exchange`'s (affected components, line
  numbers in evidence, remediations, sub-findings) are dropped until the scan file stores them
  for both routes.
- Which route's values survive for a duplicate id depends on timing.
- A store caller must not use the store from inside `StreamFindings`' callback: the cursor
  holds the only connection.
- cnspec's `go.mod` pins an unreleased mql commit and must move to the mql release that ships
  finding streams before this merges.

**Follow-up**

- Importer: nothing new; the tables and their meaning are ADR 0023's.

## Alternatives considered

- **Store streamed documents as they arrive, without normalizing.** Keeps every field, but the
  importer would see two shapes in one table, the bounds of ADR 0023 would not apply, and file
  contents would be stored. Rejected for those reasons; the dropped fields can be added for both
  routes at once.
- **Fail the whole batch when one document cannot be stored.** The store would have to stay
  all-or-nothing per batch, and one bad document would cost 255 good ones. Dropping it and making
  the source incomplete keeps the good ones and still closes nothing.
- **Buffer batches that arrive before the sink is bound.** Memory would grow with whatever a
  provider streams during discovery, before there is a file. Refusing them makes the source
  incomplete instead, which is correct and costs nothing.
- **Install the sink before the explorer connects the asset.** It would need a hook in mql's
  `discovery.AssetExplorerConfig` called between creating an asset's runtime and connecting it,
  and a way to find the sink again in `scanSingleAsset`. With mql deciding about the sink per
  stream, installing it at the start of `scanSingleAsset` reaches the same providers without it.
- **Reconnect the main provider after installing the sink.** It would repeat platform
  detection and discovery on every asset and could change the asset; the explorer owns that
  connection.
- **Serialise writes with a mutex in cnspec instead of one connection.** Every writer of the
  store would have to take it, including the executor's and the checksum pass, and a pooled
  second connection would still meet the exclusive lock on reads. One connection fixes it where
  the lock is.
- **Record a failed scan's streamed sources as their runtime verdict.** A stream that closed
  complete before the failure would mark its source complete while the `finding.exchange`
  queries of the same source did not run. Recording them incomplete costs nothing that is
  correct.

## References

- `policy/scan/finding_streams.go` (sink, binding, finish), `policy/scan/scan_pipeline.go`
  (`scanSingleAsset`), `policy/scan/local_scanner.go` (`runMotorizedAsset`)
- `policy/findingexchange/convert.go` (`Normalize`, `Convert`, bounds)
- `policy/scandb/scan_data_store.go` (`NewSqliteScanDataStore`, `WriteFindings`,
  `WriteFindingSources`)
- mql `docs/adr/ADR-202612141344-findings-streaming.md`, `providers/findings.go`,
  `discovery/asset_explorer.go`, `discovery/discovery.go`
- [ADR 0023](0023-findings-in-the-scan-file.md)
