# 0023. A scan stores the findings its queries state in the scan file

- **Status:** Proposed
- **Date:** 2026-12-14
- **Deciders:** @chris-rock
- **Consulted / Informed:** owners of the scan file importer; owners of the mql core provider

## Context

mql adds a core resource, `finding.exchange`, that a query constructs to state a finding
about the asset that is not a package vulnerability: a malware match, a leaked secret, a
misconfiguration a third-party rule set reports. Its fields follow the public Finding
Exchange (FEX) types in `go.mondoo.com/mql/providers-sdk/v1/upstream/fex`: `id`,
`source`, `ref`, `category`, `severity`, `summary`, `description`, `references`,
`filePath`, `fileSha256`, `properties`. For example:

```
someprovider.scan(path: "/tmp").result {
  finding.exchange(source: "yara", ref: rule, category: "malware", severity: severity,
                   summary: rule, filePath: path, fileSha256: sha256)
}
```

A scan that reports to Mondoo Platform writes one SQLite scan file per asset
(`policy/scandb`) and uploads it. The file has tables for scores, datapoints, risk factors
and resource recordings, and no place for findings. The importer could only recover them
from the datapoints, and that does not work, for three reasons measured against the mql
change that adds the resource:

1. A datapoint holds only what the query's block returns. A block that lists no fields
   gets the resource's default fields (`source ref severity`); `description`, `filePath`
   and the rest are not in the result.
2. A resource recording holds only the fields that were read, and exists only when
   resource recording is switched on for the scan.
3. Storing a block result keeps only its data (`block2result` in mql): a field that failed
   reads back as an empty value, and a failed list as `[]`. From a stored datapoint, a scan
   that failed is indistinguishable from a clean scan with zero findings.

The importer closes a finding when a later scan no longer reports it. Closing on a scan
that did not look, or looked only partly, closes findings that are still there. So the
scan file must also say which sources a scan observed completely.

## Decision

### Two additive tables

```sql
CREATE TABLE findings (
    source TEXT NOT NULL,            -- the document's source.name (lowercase)
    kind TEXT NOT NULL,              -- 'finding' or 'vulnerability'
    id TEXT NOT NULL,                -- the document's id
    data BLOB NOT NULL,              -- protobuf encoded fex.FindingDocument
    checksum INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (source, kind, id)
);

CREATE TABLE finding_sources (
    source TEXT NOT NULL,
    kind TEXT NOT NULL,              -- 'finding' or 'vulnerability'
    complete BOOLEAN NOT NULL,
    checksum INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (source, kind)
);
```

One row per document, holding a protobuf-binary `fex.FindingDocument`, keyed by source,
kind and id. A key written twice in one scan keeps the first row (`INSERT OR IGNORE`), so
the writer is idempotent and may be called with many small batches, by more than one
producer.

### One table for findings and vulnerabilities

A `fex.FindingDocument` holds either a `FindingExchange` or a `VulnerabilityExchange`, and
the table stores both. `kind` says which, as `finding` or `vulnerability`:

- It is a column, so a reader selects one kind with `WHERE kind = ...` and never decodes a
  document it does not want.
- It is part of the key, so a finding and a vulnerability of one source may carry the same
  id without one replacing the other.
- It is part of the key of `finding_sources` too. Completeness is per source and kind: a
  scan that saw all of a source's findings says nothing about its vulnerabilities, and an
  importer closes by absence only within the kind an entry names.

The scan writes findings only today: `finding.exchange` and provider streams state
findings, and a streamed vulnerability is refused before it reaches the store. The store
itself takes both kinds, so writing vulnerabilities later needs no change to the file
format. One thing is open for that step: a vulnerability's id is its CVE or advisory id,
so two statements about one CVE from one source share a key and the first wins. Whether
they are merged into one document or keyed more finely is decided when the scan starts to
write them.

A reader skips rows and source entries of a kind it does not know.

`finding_sources` lists the sources the scan observed. It is a table, not metadata keys:
it is a set with a flag per entry, it is queried by key, and it has to take part in the
row checksums (below), which metadata does not. A source written more than once stays
complete only if every write said complete (`ON CONFLICT ... complete = complete AND
excluded.complete`), so a later "complete" never hides an earlier "incomplete".

Both tables follow the precedent of `asset` and `asset_filters`: they are additive, older
readers never query them, and the stamped `schema_version` stays `1.0`, because the
importer checks that version by exact match and a bump would make every file from this
client unprocessable by importers that do not know the tables yet. A file without the
tables reads as "no findings, nothing observed", which closes nothing.

### Observed and complete

The rule is decided at execution time, on the raw results, where nested errors are still
visible (reason 3 above):

- A query counts for a source when its compiled code (`llx.CodeBundle`) has a chunk that
  constructs `finding.exchange` with a string-literal `source` argument. The rule reads the
  compiled code, never the query text.
- A construction whose `source` is not a literal (a variable, a field) observes no source:
  its findings are stored, and nothing is closed on their account.
- A source is **observed** when at least one such query ran and returned without error,
  nested errors included. A query that ran clean and found nothing observes its source:
  that is how the importer learns the findings are gone. A scan that ran no such query
  records nothing.
- An observed source is **complete** when none of its queries errored, every finding of it
  could be read and converted, and every construction of it is readable (next section).
  Only a complete source lets the importer close the source's earlier findings by absence.
- A query whose results the scan does not collect (a check rather than a data query)
  states findings the scan never sees; its sources are not complete.

### Where the values come from

Neither stored place has all fields (reasons 1 and 2). The scan reads them from the
runtime instead:

1. While the policy executes, a datapoint collector added to the executor
   (`executor.WithDatapointCollector`) keeps the latest raw result of each query that
   constructs `finding.exchange`.
2. The raw result of a single resource in a block keeps a reference to the resource under
   the block's `_` key. The scan walks the result for references to `finding.exchange`.
3. For each reference, the scan reads all eleven fields from the runtime by resource id.
   The resource is still in the core provider's cache for the asset's scan, so every field
   is available whatever the block listed.

A list of findings (`.map(finding.exchange(...))`, a field of type `[]finding.exchange`)
is expanded per element without the `_` reference, so its findings cannot be read. Such a
construction is detected in the compiled code (no single-block expansion bound to it) and
makes its source incomplete. To be converted, a query must yield each finding as a single
resource value: a top-level construction, or a construction inside a block
(`list { finding.exchange(...) }`).

### Conversion

`policy/findingexchange` is a pure package (compiled code, raw results and field values
in, FEX out). A finding becomes a `FindingExchange` with: the id; the source as the FEX
source name; the ref as both `ref` and `group_id`; the summary, or the ref when the summary
is empty; the category and severity mapped to the FEX enums (an empty category is
`CATEGORY_SECURITY`, an empty severity stays unset); references with the value as name and
URL; file path and SHA-256 as one file evidence; the properties; status affected. The
defaults for summary and category exist because the importer requires both, the same rules
`upload/report_conversion.Validate` checks.

It sets no affected component. The scan file describes exactly one asset, named in its
metadata, and the importer attaches each finding to it; a component built here would invent
an identity convention the importer then has to parse. It sets no timestamps: the importer
stamps observation times, and a time set here would change every row on every scan.

### Bounds

There is no cap on the number of findings per scan. Strings are bounded, because they come
from the scanned system:

| Field | Bound | Over the bound |
|---|---|---|
| id | 256 bytes | finding rejected |
| source | 64 bytes | finding rejected |
| ref | 512 bytes | finding rejected |
| summary | 1024 bytes | truncated |
| description | 16 KiB | truncated |
| file path | 4096 bytes | dropped from the evidence |
| references | 32 entries of 2048 bytes | longer entries dropped, list cut |
| properties | 64 entries, key 128 bytes, value 2048 bytes | longer keys dropped, values truncated, map cut |

Identity strings are never shortened, since a shortened id could collide with another
finding's. A rejected finding makes its source incomplete. Every string is made valid
UTF-8 first, since proto3 refuses to marshal anything else and Linux file names need not
be UTF-8.

Without a count cap, memory is the constraint in cnspec. The conversion holds one batch of
500 documents and one small entry per source; it never builds a list of all findings, and
`StreamFindings` reads with a row cursor.

### Checksums and the manifest

Both tables carry a row checksum and are part of the content manifest
(`policy/checksum.ManifestSchema`). The importer skips a scan file whose rows all match its
baseline. If the findings were not in that comparison, a scan whose only change is its
findings, or a source turning incomplete, would be skipped. `asset` and `asset_filters` are
exempt because ingest never reads them; `findings` and `finding_sources` are read by ingest,
so the exemption does not apply. The finding row checksum hashes the source, the id and the
deterministically marshaled document bytes; the source row checksum hashes the source and
the flag. The server-side backfill pass checksums the tables where they exist and skips
them in older files.

### No new upload

The file is uploaded as today. The findings upload helper (`upload.UploadFindings`) is not
used.

## Security implications

- Every value of a finding comes from the scanned system and is untrusted. The strings are
  bounded and made valid UTF-8 before they are stored; the importer must still treat every
  field as untrusted input.
- A scan can state findings for any source name, and can mark any source complete. The
  scan file does not decide which sources a scan may speak for: the importer must decide
  which sources it accepts from a scan file, and in particular must not let a scan close
  findings of a source that other producers report for the same asset.
- No matched content is stored. A finding carries the file path and digest, not the bytes
  that matched; `fex.File.contents` is never set.
- The tables add nothing to what the uploaded file already exposes to the importer: the
  same values were already in the datapoints, in part.

## Performance implications

Measured on a 4-core Linux container, writing synthetic findings shaped like the EICAR
example (all fields set, about 280 bytes of protobuf each) in batches of 500 with write-time
checksums on:

| Findings | Write time | File size after VACUUM |
|---|---|---|
| 0 | - | 72 KiB (the empty schema) |
| 10,000 | 88 ms (8.8 µs each) | 3.4 MiB |
| 100,000 | 869 ms (8.7 µs each) | 33 MiB |

So about 9 µs and 345 bytes on disk per finding, before compression on upload. Not
measured: the cost of reading eleven fields per finding from the runtime. For the core
provider, which runs in process, each read is a cache lookup; estimated at a few
microseconds per field, so tens of microseconds per finding.

A scan that has no query constructing `finding.exchange`, or that writes no scan file,
does no findings work: the collector is not attached.

What still grows with the number of findings (N) after this change:

- The core provider caches every `finding.exchange` resource for the asset's scan
  (mql `providers/core/resources/core.lr.go`, `runtime.Resources.Set` in the generated
  create function). This is so whenever a query constructs them, with or without this
  change, and the field reads depend on it.
- The runtime's field cache keeps each field the scan reads: eleven entries per finding
  (mql `providers/runtime.go:926`). This growth is added by this change.
- With resource recording on, the recording keeps each resource (mql
  `providers/runtime.go:666`) and each field read (`providers/runtime.go:924`).
- The raw result of each findings query is held by the executor, and by the collector
  until the findings are written (`policy/scan/findings.go:100`), then released. The same
  result is converted and stored as the query's datapoint row
  (`internal/datalakes/inmemory/policyresolver.go:837`), which holds the default fields of
  every finding.
- The `findings` table on disk: one row per finding.

The datapoint row of a findings query could be emptied once its findings are rows, which
would roughly halve what a finding costs in the file. It is kept, because removing it would
break: the query's result in the console, reports and exports, which read datapoints; the
data row's checksum, which the unchanged-scan comparison uses; and any policy check or risk
factor that reads the datapoint. Emptying it needs a way to mark a datapoint as "moved to
the findings table" that every reader understands; that is a separate decision.

## Consequences

**Positive**

- The importer gets complete findings with every field, independent of what a query's block
  lists, in the wire format it already decodes.
- The importer can close findings by absence safely: only for sources the scan observed
  completely, decided where errors are still visible.
- The writer API (`WriteFindings`, `WriteFindingSources`) is idempotent and batch-oriented,
  so a second producer, such as findings streamed directly from a provider, can use it.

**Negative**

- Each finding is stored twice in the file: its default fields in the datapoint, and the
  full document in `findings`.
- The runtime's field cache grows by eleven entries per finding.
- A query that yields a list of findings is not converted, and its source is never complete.
  Query authors must write `list { finding.exchange(...) }`.
- A query with a non-literal source never lets the importer close its findings.
- The importer must add the two tables to its manifest projection and comparison;
  until it does, its comparison does not see a findings-only change.
- Rows marshaled by two protobuf library versions may differ in bytes for the same finding;
  that reads as a change and costs an import, never a missed one.

**Follow-up**

- Importer: read `findings` and `finding_sources`, decide which sources a scan file may
  speak for, and add both tables to the manifest.
- mql: keep the resource reference in per-element blocks of a list, so lists of findings
  can be converted too.

## Alternatives considered

- **Leave the findings as query data and let the importer decode them.** The importer would
  have to understand compiled code and query result shapes, which change with mql releases,
  and the data is not there: a block without field selections has only three of eleven
  fields, and stored results drop field errors, so completeness cannot be judged.
- **A second upload through the findings upload helper.** It would need its own
  credentials path and signed URL, and the two uploads would have to be coordinated: the
  scan file and the findings upload can fail independently, and closing by absence then
  depends on which of the two arrived. One file is one unit of import.
- **Store JSON instead of protobuf.** The importer already decodes protobuf FEX. JSON
  carries field names and enum names in every row, so it is larger for the same message
  (not measured here), and protojson output is documented as not stable across library
  versions, while the row checksum needs stable bytes.
- **Store the observed sources as metadata keys.** Metadata keys are not part of the row
  checksums or the manifest, so a source turning incomplete would not read as a change.
- **Read the fields from the resource recording.** It holds only fields that were read, and
  exists only when resource recording is on for the scan.
- **Cap the number of findings per scan.** A cap bounds the file, but a capped scan can
  never be complete, and the cap would have to be set per scanner. Bounding the memory the
  conversion holds, instead of the count, keeps every finding.

## References

- `policy/scandb/scan_db.sql`, `policy/scandb/scan_data_store.go` (tables, store API)
- `policy/findingexchange` (conversion, source detection, observed/complete rule)
- `policy/scan/findings.go` (collector and runtime field reads)
- `policy/checksum/manifest.go` (manifest schema)
- `go.mondoo.com/mql/providers-sdk/v1/upstream/fex/fex.proto` (FEX types)
