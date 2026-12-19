# 0024. Upload reports in formats cnspec does not convert, for the platform to convert

- **Status:** Proposed
- **Date:** 2026-11-28
- **Deciders:** @chris-rock
- **Consulted / Informed:** Mondoo Platform third-party import owners

## Context

`cnspec upload --format <format> <file>` turns a third-party scanner's report
into findings and uploads them. cnspec converts a small set of formats itself,
the open standards and a few widely used open-source scanners
(`upload/report_conversion`): SARIF, JUnit, DefectDojo, Burp and ZAP, plus SBOM
formats through the SBOM path. Mondoo Platform converts many more formats
(vendor and tool-specific ones), and those converters are not part of cnspec.
Keeping them out of cnspec keeps the binary small and lets a converter change
without a cnspec release.

Before this decision, `cnspec upload` rejected every format outside its own
registry (`apps/cnspec/cmd/upload.go`), so a user of the platform's converters
had no supported CLI path.

The findings upload is a protojson `FindingsUploadRequest` (mql
`providers-sdk/v1/upstream/fex/fex.proto`), PUT to a signed URL of kind
`UPLOAD_URL_KIND_THIRD_PARTY_FINDINGS` (`upload/findings.go`). A platform that
does not know a field in that file rejects the file.

## Decision

1. **The report travels in the findings upload.** `FindingsUploadRequest` gets
   an optional `report` (`ThirdPartyReport{format, data}`, field 14). A report
   upload carries the report and no findings, over the same signed-URL upload
   and kind. The platform converts the report and ingests the result as the
   request's findings. Every other field keeps its meaning: `source`,
   `space_mrn`, `import_started_at`, `complete_kinds`.
2. **The platform says which formats it converts.** `PolicyResolver` gets
   `GetSupportedReportFormats(scope_mrn) → formats`. cnspec uploads a report
   only for a format in that list. A platform that predates the RPC answers
   NotFound. cnspec reports that the platform could not be asked and sends
   nothing, so an older platform never receives a file it would reject.
3. **CLI.** For a format with no local converter, `cnspec upload` asks the
   platform for its formats and, if listed, uploads the report unchanged. A local
   converter always wins over the platform's. `--format list` shows both sets
   when cnspec has credentials. `--dry-run` stays offline, so for a platform
   format it reports that nothing can be checked locally.
4. **`--delta`.** A full upload closes the source's earlier findings that it no
   longer contains on the assets it covers. `--delta` sends the upload without
   `import_started_at` (`upload.Opts.Delta`), so nothing is closed by absence.
   It applies to local and platform conversion alike. It is the right choice for
   a partial export, or for a source whose reports do not list everything that
   was tested.
5. **A declared target** (*added 2026-11-29*). A finding lands on the asset
   its target identifies: a host, URL, cloud resource id or image digest. Code
   scanners and dependency scanners name only files and packages, never the
   repository or image they scanned, so the uploader names it:
   - `--repo <git remote>` sends `FindingsUploadRequest.target`, a component
     with the repository's `host`, `owner` and `repository`
     (`upload.RepositoryTarget`). The platform derives the same repository
     asset its GitHub, GitLab and Azure DevOps integrations create. It applies
     only to findings that name no target; a finding that names one keeps it.
   - `--asset-mrn <mrn>` sends `FindingsUploadRequest.target_asset_mrn`: every
     finding of the upload belongs to that asset. It covers any asset type,
     including clusters and hosts a report cannot identify. The platform
     refuses an asset outside the upload's space.

   The two are mutually exclusive. The ZAP and Burp converters now put the
   scanned URL under a `url` identifier, so their findings need no target.

## Security implications

- **Threat model.** A report upload reaches the platform through the same
  authenticated, space-scoped upload as converted findings; the platform checks
  the space against the upload's authorization as before. What a report can
  create equals what the same findings converted locally could create.
- **Data handling.** The report is uploaded as the tool wrote it. It may hold
  more than the findings extracted from it (request bodies, hostnames, captured
  credentials). Converting locally sends only the extracted findings, so a user
  who must not send the raw file uses a format cnspec converts. `--format list`
  shows which side converts each format.
- **Authn and authz.** Unchanged: the service-account credentials and the
  space of the existing upload. The new RPC lists format names and reveals no
  space data.
- **Supply chain.** No new dependency.
- **Residual risk.** A parsing defect in a platform converter is reached with
  user-supplied input; it is isolated to the platform's ingest of that upload.

## Performance implications

- **Expected impact.** One extra RPC per platform-format upload. protojson
  encodes the report's bytes as base64, so the uploaded file is about 4/3 of the
  report. The existing 512 MiB report limit applies before encoding.
- **Evidence.** Reasoned from the encoding; not measured.
- **Scale assumptions.** One report per invocation, as today.
- **Regression budget.** No change for formats cnspec converts locally.

## Consequences

### Positive

- Every format the platform converts can be uploaded through `cnspec upload`,
  with no cnspec release per converter.
- `--delta` makes partial reports safe to upload.

### Negative

- For a platform format, cnspec cannot validate the report before uploading; a
  malformed report fails on the platform and the upload reports a failed ingest.
- The raw report leaves the machine (see Security).
- A finding whose report names no target, uploaded without `--repo` or
  `--asset-mrn`, is converted and dropped as unplaceable, and the upload still
  reports as processed. The CLI cannot see that until the platform reports
  per-upload results (Follow-up).
- `--repo` and `--asset-mrn` attach findings where the uploader says. A wrong
  value puts findings on the wrong repository or asset of the same space; the
  platform can check the space, not the uploader's intent.

### Follow-up

- Report the platform's conversion result (findings converted, rows it could not
  place) back to the CLI, once the platform exposes it per upload.

## Alternatives considered

### Option A - A new upload kind for raw reports

Rejected: the third-party findings kind already carries the space scope, URL
lifetime, retry and close rules the report needs; a second kind would duplicate
each of them on both sides.

### Option B - Ship the platform's converters in cnspec

Rejected: every converter change would need a cnspec release, and the binary
would carry a few hundred format parsers most users never run.

### Option C - Send the report and let an older platform fail

Rejected: the failure would surface only as a failed ingest after the upload,
with no hint that the platform is too old. Asking first gives a clear error
before anything is sent.

## References

- [`apps/cnspec/cmd/upload.go`](../../apps/cnspec/cmd/upload.go), [`upload/report.go`](../../upload/report.go), [`upload/findings.go`](../../upload/findings.go)
- [`policy/cnspec_policy.proto`](../../policy/cnspec_policy.proto) (`GetSupportedReportFormats`)
- mql [`providers-sdk/v1/upstream/fex/fex.proto`](https://github.com/mondoohq/mql/blob/main/providers-sdk/v1/upstream/fex/fex.proto) (`FindingsUploadRequest.report`)
