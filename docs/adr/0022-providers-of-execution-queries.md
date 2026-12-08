# 0022. A scan installs the providers that its filters and execution queries read

- **Status:** Proposed
- **Date:** 2026-12-08
- **Deciders:** @preslavgerchev
- **Consulted / Informed:** cnspec policy owners; owners of the provider runtime in mql

## Context

A policy and a query pack name the providers they need (`require`). A scan that reports
to Mondoo Platform installs every provider that the bundle of its space requires, before
it looks at an asset (`Bundle.EnsureRequirements`).

The bundle of a space holds every policy that is enabled there. A scan of one Linux
host installs the providers for every cloud and SaaS platform the space has a policy
for, and none of those policies apply to the host.

A `require` list is also not what an asset runs:

- It is for a policy and is written by hand. A check can read a provider that its
  policy does not list.
- A policy with a group for each platform reads the provider of each platform. Each
  group runs only on assets of its platform. An accurate list makes every asset of the
  policy install every one of those providers.

A scan needs a provider at two times:

1. **To compile and run the asset filters.** The scan compiles the filters itself, and
   a filter compiles only with the resources of the provider it reads.
2. **To run the checks.** The service compiles them, and the scan runs that code.

For both, the MQL is compiled somewhere that can say which providers it reads. A
compiled query, filter and property has the field `providers`, and so has each
execution query of a resolved policy. mql makes the record when it compiles.

## Decision

The rule is one sentence. With the mql feature `PolicyFiltersV2`, and a service that
names the providers that its filters and execution queries read, each asset installs
the named providers. In every other case the scan installs the providers that the
bundle requires, as before.

The scan does not install a provider itself. It asks mql for each named provider
(`providers.EnsureProvider`), the same call that `EnsureRequirements` makes for a
provider that a bundle requires. All of the scan side is in one file,
`policy/scan/policy_providers.go`.

1. **No install before the scan.** `distributeJob` does not call `EnsureRequirements`
   (`installsRequirementsBeforeScan`). The call is now after the scan parameters,
   because the feature comes with them.
2. **Before a level of filters runs,** the scan installs the providers that the
   filters of that level name (`filterLevelRun`,
   `policy/scan/policy_providers.go`). The filters run level by level, to any depth
   (ADR 0021): the group filters first, and a filter under another one, such as the
   filter of a check or query, only when a filter above it matched. So the provider that only the filter of a check reads is installed
   only when that filter has to run. The scan runs each level through
   `executor.ExecuteFilterQueriesByLevel`.
3. **After the resolve of an asset,** the scan installs the providers that the
   execution queries of its resolved policy name (`installProvidersOfExecutionQueries`).
4. **Each provider once for a scan job.** The assets of a job run at the same time
   and share one record of what was asked for (`jobProviders`). The first asset that
   needs a provider installs it. The assets after it only look at the record, behind
   the lock of the job, and do not ask mql again. Before, a scan asked once for the
   job, before it started; an install for each asset would be a step back.

   The job installs through an interface (`providerInstaller`). Its one
   implementation calls `Bundle.EnsureRequirements` and `providers.EnsureProvider` of
   mql.
5. **Built-in providers are left out.** The lists leave no provider out, so `core` is in
   them. The scan asks mql which providers are built in
   (`providers.GetBuiltinProviderNames`) and does not name them itself.
6. **Fallback: a service that names no providers.** When no filter of the response
   names a provider (the whole response, not one level), or no execution query of the
   resolved policy does, the scan
   installs every provider that the bundle requires, as before, at that place. It does
   that once for a scan job (`jobProviders`), behind a lock, because the assets of a
   job run at the same time. The two places decide for themselves: a service can name
   the providers of the filters, which it compiles for the request, and still send a
   resolved policy that it stored before it named any.
7. **The list is known when one item names a provider.** One response comes from one
   version of a service. An item that reads no resource has no provider, and neither
   has an item that the service could not compile.
8. **A named provider that cannot be installed does not stop the scan.** There is no
   registry on the network, auto-update is off, or there is no build for the platform.
   The scan warns once for the job and goes on with the providers it has. A filter of
   that provider then does not compile and does not match, and a query of it fails, as
   in a scan without the feature when the provider is not there.

   This matters most for `cnspec serve`. A scheduled scan of an agent has no bundle
   from the server, so today it installs no provider up front, and a host without a
   way to the registry is scanned with what it has. An install error that stopped the
   asset would take every check from such a host. The fallback of point 6 is
   different: it is the install of a scan without the feature, and it keeps the
   error of that install.

Without the feature a scan is as before: it installs every required provider before it
starts, and installs nothing for an asset. Without auto-update a scan installs nothing,
with or without the feature, and warns for a missing provider.

The feature is off by default. A service switches it on for a scope, with the scan
parameters. It is the feature for "a scan works with what the asset needs, and not with
what its policies list": the asset filters by level use the same one.

`require` stays for a scan without a platform (the scan compiles the bundle itself and
needs the providers before that), for the linter, for the fallback, and as
documentation.

What this decision does not do yet:

- **Schema-only installs for the filters.** A filter needs only the resource schema of
  its provider to compile. The scan installs the provider in full.
- **A group filter that reads another provider.** Every group filter runs, so the
  provider of each one is installed. A group filter that reads only the asset
  (`asset.platform`, `asset.family`) needs no install.

## Security implications

This decision does not widen what a scan can reach.

- The providers come from the same registry, with the same verification, as the ones
  that `require` names.
- A service names the providers. A service that could name a provider could already
  make a scan install it, with a policy that requires it.
- No list fails open: the scan installs what `require` names, as before.

## Performance implications

- Fewer providers to download for a scan of a space with policies for many platforms:
  the providers of the group filters, of the filters under a matched group, and of
  the queries of the asset, not every provider that a policy lists.
- Measured without the filter levels (the feature switched on locally, a macOS host,
  a space with policies for many platforms): 14 providers against 17, because every
  filter of the space ran. The execution queries of that asset named 2 providers. No
  scan has measured the install by level yet: it needs a service that implements
  `GetPolicyFiltersV2`.
- For each asset: a walk over the filters of each level and over the execution queries,
  and a look at the record of the job, behind the lock of the job. Only a provider
  that no asset of the job asked for before goes to mql.
- A provider is downloaded when the first asset that needs it reaches that step, in the
  middle of the scan, and not before the scan.

## Consequences

**Positive**
- A scan installs the providers that its filters and its queries read.
- A check that reads a provider which no `require` list names can run.
- A policy can leave a provider out of `require` when only a group for another platform
  reads it, and the assets of that platform still get it.

**Negative**
- A scan with the feature installs providers where a scan without it installs none: a
  scheduled scan of an agent has no bundle from the server, and installs nothing
  before it starts. With the feature it installs what its filters and its queries
  name. That is the purpose for a check that reads a provider which no `require`
  names, and it is a new download for a host that had none.
- An item whose MQL the service could not compile names no provider, as an item that
  reads no resource. Next to items that name providers, its provider is not installed.
  For a filter the result is the same as before: it does not compile on the client
  either, and counts as not matched.
- For a resource that two providers define, the service names one of them, and the
  asset can run the resource on the other one. The scan then installs a provider that
  it does not start.

**Follow-up**
- Schema-only installs for the providers of the filters.

## Alternatives considered

- **Read the two records of the compiled code on the client.** An execution query has
  its code bundle, and the bundle has `provider_schemas` and `min_provider_versions`.
  That needs no field. Rejected: the client would depend on the inside of the compiled
  code, and mql describes one of the two records as provenance, not as a requirement.
  It also does not work for a filter, which a service sends without its code.
- **No feature, on for every scan.** Rejected: no scan against a service has run with
  this yet. The feature lets a service try it for one scope.
- **A feature for the filters and another for the execution queries.** Rejected: the
  install before the scan can only go when both are in place, so one switch decides
  both.
- **Keep the install before the scan and only add the installs for an asset.** Rejected:
  it installs more and never less.
- **Fail a scan when the service names no providers.** Rejected: a service that does
  not name them yet, or a resolved policy that it stored before, is the normal case
  during a rollout.

## References

- [`policy/scan/policy_providers.go`](../../policy/scan/policy_providers.go):
  `installsRequirementsBeforeScan`, `filterLevelRun`,
  `installProvidersOfExecutionQueries`, `namesProviders`, `providersToInstall`,
  `jobProviders`
- [`policy/scan/policy_filters_v2.go`](../../policy/scan/policy_filters_v2.go):
  `matchingFiltersV2`
- [`policy/executor/filters_v2.go`](../../policy/executor/filters_v2.go):
  `ExecuteFilterQueriesByLevel`
- [`policy/scan/local_scanner.go`](../../policy/scan/local_scanner.go): `distributeJob`,
  `runPolicy`
- [`policy/bundle_require.go`](../../policy/bundle_require.go): `EnsureRequirements`
  (not changed)
- [`policy/resolver.go`](../../policy/resolver.go): `mquery2executionQuery`, which sets
  `ExecutionQuery.providers`
- [`policy/explorer_mquery.go`](../../policy/explorer_mquery.go): the compile sets
  `Mquery.providers`
