# 0017. A scan installs the providers of its policies in steps

- **Status:** Proposed
- **Date:** 2026-12-04
- **Deciders:** @preslavgerchev
- **Consulted / Informed:** cnspec policy owners; owners of the provider runtime in mql

## Context

A policy and a query pack name the providers they need (`require:`). A scan that reports
to Mondoo Platform gets the bundle of its space, and before it looks at an asset it
installs every provider that any policy of the bundle requires
(`Bundle.EnsureRequirements` in `distributeJob`, `policy/scan/local_scanner.go`).

The bundle of a space holds every policy that is enabled there. A scan of one Linux
host then installs the providers for AWS, Azure, Google Cloud, Kubernetes and every
other platform the space has a policy for, and none of those policies apply to the host.
A provider is a binary of tens to hundreds of megabytes.

The scan needs a provider for three different things, at three different times:

1. **To compile the asset filters.** A filter compiles only with the resource schema of
   the provider it reads. A filter that does not compile is skipped, and its policy then
   does not match. So the schemas are needed for every policy of the bundle, before the
   filters run. A schema is two JSON files, about 0.2 MB for a provider on average.
2. **To run a filter that reads another provider.** Few filters do that.
3. **To run the checks.** Only the policies that apply to the asset run.

Only the first one needs something from every required provider, and it needs the
schema, not the binary.

mql already has the parts: `providers.InstallSchemaOnly` installs a provider without its
binary, `Provider.HasBinary` says which kind an installation is, and the provider
coordinator completes a schema-only installation when something starts that provider
and auto-update is on (`providers.TryProviderUpdate`).

## Decision

A scan that reports to Mondoo Platform installs the requirements of its bundle in
three steps.

1. **Schemas only, before the scan.** `Bundle.EnsureRequirementSchemas` installs each
   required provider that is missing with `providers.InstallSchemaOnly`. A provider that
   is installed stays as it is. `distributeJob` calls it in place of
   `EnsureRequirements`.
2. **The filters run.** A filter that starts a provider completes its installation.
   This is the existing behaviour of the provider coordinator, and no code changes for
   it.
3. **The binaries of the policies that apply, after the resolve.** For each asset,
   `installProvidersOfAppliedPolicies` (`policy/scan/policy_providers.go`) takes the
   policies and query packs that the resolved policy reports on, collects what they
   require (`Bundle.RequiredProviders`), and installs those providers with their binary
   (`policy.EnsureProviderBinaries`). `runPolicy` calls it between the resolve and the
   execution of the checks. Several assets resolve at the same time, so the installation
   is behind one lock.

`cnspec serve` updates the installed providers on a timer. It now keeps a schema-only
installation schema-only (`updateProvider`, `apps/cnspec/cmd/serve.go`). Without that,
the first update would download the binary of every provider a scan had installed for
its filters.

What does not change:

- `Bundle.EnsureRequirements` and its other callers: `cnspec scan -f` with a local
  bundle, `cnspec bundle lint`, `cnspec bundle fmt` and the publish path install the
  full provider, as before. A bundle that a user names is small and its policies are
  meant to run.
- A scan without a platform that takes its bundle from the public registry
  (`prepareAsset`). It compiles the bundle on the client and installs the requirements
  of that bundle in full.
- Without auto-update, a scan installs nothing. It warns for each missing provider, as
  before.

## Security implications

This decision does not widen what a scan can reach. It installs fewer binaries, from
the same registry, with the same verification as a full install.

- A schema-only installation has no code to run. The provider coordinator refuses to
  start it without a binary, with an error that names the reason.
- The binaries that step 3 installs are the ones `require:` names for policies that
  apply to the asset. Before, the scan installed the same binaries and all the others.
- A provider that is installed schema-only and then started is completed by a download
  in the middle of a scan (step 2). The download is the same as before, at another time.

## Performance implications

Expected: less to download and less on disk for a scan of a space with policies for
many platforms. The measured numbers are in the pull request of this change.

- Step 1 makes one small request for each missing provider in place of one large
  download.
- Step 3 runs once for each asset, behind a lock. When the providers are installed it
  reads the list of installed providers from disk and returns.
- A filter or a check that starts a provider with no binary waits for the download.
  Before, that download was done at the start of the scan.

## Consequences

**Positive**
- A scan installs the binaries of the providers its assets use, not of every provider
  the space has a policy for.
- The asset filters compile as before, because every schema is there. No policy stops
  matching.

**Negative**
- A provider can be on disk without its binary. `cnspec providers list` and tools that
  read the providers folder see such an installation.
- A scan with auto-update off and a schema-only provider from an earlier scan cannot
  start that provider. The error says so.
- The binary of a provider that a check needs but no applied policy requires is
  downloaded when the check starts it, in the middle of the scan.

**Follow-up**
- Decide if a scan without a platform that uses the public registry bundle gets the same
  steps.
- Decide if `cnspec scan -f` gets them.

## Alternatives considered

- **Do not install the requirements at all.** Rejected: a filter that reads a provider
  with no schema does not compile and is skipped, so policies that match today stop
  matching. This was tried and measured.
- **Install the requirements only behind a flag.** Rejected for the same reason: with
  the flag off the filters change, and with it on nothing improves.
- **Rely on step 2 alone, without step 3.** The coordinator would complete each provider
  when a check starts it. Rejected: the downloads would be spread over the scan, one
  provider at a time, each inside a running query with its timeout.
- **Install the schema of every provider in the registry.** Not needed: `require:` names
  the providers a policy reads.

## References

- [`policy/bundle_require.go`](../../policy/bundle_require.go): `EnsureRequirements`,
  `EnsureRequirementSchemas`, `RequiredProviders`, `EnsureProviderBinaries`
- [`policy/scan/local_scanner.go`](../../policy/scan/local_scanner.go): `distributeJob`,
  `runPolicy`
- [`policy/scan/policy_providers.go`](../../policy/scan/policy_providers.go):
  `installProvidersOfAppliedPolicies`
- [`apps/cnspec/cmd/serve.go`](../../apps/cnspec/cmd/serve.go): `updateProvider`
- mql `providers.InstallSchemaOnly`, `providers.TryProviderUpdate`, `Provider.HasBinary`
