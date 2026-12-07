# 0021. The filter response names the providers of each asset filter

- **Status:** Proposed
- **Date:** 2026-12-07
- **Deciders:** @preslavgerchev
- **Consulted / Informed:** cnspec policy owners; owners of the provider runtime in mql

## Context

A scan that reports to Mondoo Platform gets the asset filters of every policy that is
enabled in its space, and runs them on the asset. To compile a filter, the client needs
the resource schema of each provider the filter reads. A filter that does not compile is
skipped, and it counts as not matched.

The client cannot tell which provider a filter reads before it has that schema. So the
scan makes the schema of every provider available that any policy of the space requires
(`Bundle.EnsureRequirementSchemas`, ADR "A scan installs the providers of its policies
in steps"). That removed the binaries, and the schemas remain: a scan of one host
installs the schema of each cloud and SaaS provider the space has a policy for.

Two things changed since:

- The filters are a hierarchy of two levels (ADR "Asset filters that depend on their group's filters"). The roots
  run first: the group filters, and the filters with no group filter in front of them. A
  child, the filter of a check or query in a group with filters, runs only when a root
  above it matched.
- Most roots read only the `asset` resource (`asset.platform == "..."`), which every
  client has built in today. The
  filters that read a provider are mostly children.

So for an asset whose group filters do not match, no filter that runs reads a provider.
The scan still installs the schemas, because it does not know that.

A service that has the schema of every provider can compile each filter and see which
providers it reads.

## Decision

1. **The response names the providers.** `GetPolicyFiltersV2Resp` gets one field, a
   map from the code ID of a filter to the providers that filter reads:

   ```proto
   map<string, QueryProviders> providers = 3;   // key: the code ID of a filter

   message QueryProviders {
     repeated string providers = 1; // "aws", "os": the names `require:` uses
   }
   ```

   A client looks a filter up with one map access. The message is named for a query,
   not for a filter, so that a later response can name the providers of other queries
   with it.

   | In the response | Meaning for the client |
   |---|---|
   | A filter has an entry | It reads exactly these providers. The list has every provider, also one that a client has built in today, such as `core`. |
   | A filter has no entry | It is not known: the service could not compile it. |
   | The map is empty | No filter is known. The client makes every required schema available, as before. |

   There is no separate field for "the service knows the providers". A filter without
   an entry is handled in the same way when the service knows nothing and when it does
   not know this one filter, so the absent entry says all that the client needs.

2. **A service computes the map with `policy.AssetFilterProviders(filters, schema)`.**
   The schema must have the resources of every provider. The function compiles each
   filter and reads what mql records on the compiled code bundle (`provider_schemas` and
   `min_provider_versions`): each provider whose resources or fields the code touches. A
   field counts for the provider that adds it: the os provider adds `purl` to the
   `asset` resource of the core provider. The function leaves no provider out. It does
   not assume which providers a client has built in: the client installs a provider only
   when it does not have it, and a built-in provider is one it has. cnspec has no code of
   its own that walks compiled code.
   cnspec's own local services have only the schemas of the client, so they leave the
   map empty.

3. **The client installs schemas for one level at a time.** With the `PolicyFiltersV2`
   feature, `executor.ExecuteFilterQueriesByLevel` asks for the schemas of the filters of
   a level before that level runs:

   ```text
   schemas of the roots                      -> run the roots
   schemas of the children of matched roots  -> run those children
   ```

   A child that does not run asks for nothing. The executor has no install code. It
   calls an `executor.FilterSchemas` that the scan gives it.

4. **What "the schemas of a level" are** (`policy/scan/filter_schemas.go`):

   | The level | The scan makes available |
   |---|---|
   | Every filter of the level is known | The schemas of the providers of those filters (`policy.EnsureProviderSchemas`) |
   | One filter of the level has no entry | The schema of every required provider (`Bundle.EnsureRequirementSchemas`), once for the scan job |

   A missing provider is installed schema-only, behind the lock of the provider installs.
   A provider that is installed stays as it is. The assets of one scan job share the
   record of what was handled, so each provider is handled once for the job.

5. **The scan does not install every schema before it starts** when the feature is on.
   The install of all schemas in `distributeJob` moved behind the call that gets the
   features of the server, and it runs only without the feature.

6. **The binaries are as before.** A filter that starts a provider completes its
   installation. After the resolve, the scan installs the providers of the policies that
   apply to the asset.

7. **A filter that the service compiled and the client cannot compile is a warning.** It
   applies when the client has the schemas of the providers of that filter. The filter
   counts as not matched, as before, and the log names the filter and its providers.
   Without known providers it stays a debug line, because there it is the normal case.

8. **Without auto-update** the scan installs nothing, and it warns once for each missing
   provider in a scan job.

Without the `PolicyFiltersV2` feature nothing changes.

## Security implications

- **What a service can make a client do.** The response names providers, and the client
  installs their schemas. The client installs by name from the registry it is configured
  for, with the same download and the same verification as every other provider
  install. A service cannot name a source. This is the same trust as `require:` in a
  policy that the service sends today.
- **A schema-only installation has no code to run.** The binary is installed only when
  something starts the provider, or when a policy that applies to the asset requires it.
- **A wrong answer costs a missed filter.** If a service leaves out a provider, the
  filter does not compile on the client, it counts as not matched, and the checks behind
  it do not run. So the design fails open where it can: a filter that the service could
  not compile is not known, and a level with a filter that is not known gets every
  required schema. The case that remains, a filter with a wrong list, is the warning of
  point 7.
- **No new data leaves the client.** The request does not change.

## Performance implications

Expected: fewer schema downloads and a smaller providers folder for a scan of a space
with policies for many platforms. One download for each provider that a running filter
reads, in place of one for each required provider.

Measured with a prototype of this change, one `cnspec scan local` of a macOS host
against a space whose policies require 17 providers, empty providers folder, one run
each:

| | Binaries | Schema-only | Not installed | Providers folder |
|---|---|---|---|---|
| `main` | 17 | 0 | 0 | 1.3 GB |
| Installs in steps | 5 | 12 | 0 | 858 MB |
| Prototype of this change | 4 | 7 | 6 | 505 MB |

The 7 schemas that remain come from roots that read a provider themselves. A filter of
a group that reads only `asset` in front of them removes those too. That is a change to
the policy content.

Costs:

- The service compiles every filter for each response. Not measured.
- The client compiles each known filter twice: once to find a filter that does not
  compile (point 7), and once to run it. Not measured.
- A level waits for its downloads, and the downloads are behind one lock for the
  process. Before, they were at the start of the scan.

## Consequences

**Positive**
- A scan installs the schema of a provider only when a filter that runs reads it.
- The provider of a check filter is installed only for an asset whose group filter
  matched.
- A filter that should compile and does not is visible in the log.

**Negative**
- The result of a scan now depends on the answer of the service. A wrong entry hides
  checks, with a warning and no error.
- A provider with a resource name that another provider also has is installed for a
  filter that reads that name, although the asset needs one of them.
- The lookup needs a service with the schema of every provider. A scan without a
  platform gets no gain.

**Follow-up**
- Give the groups of the shipped policies a filter that reads only `asset`, where a root
  reads a provider today.
- Measure the time of the service-side compile and of the second compile on the client.
- Decide if the filter of a risk factor check becomes a child of the filter of its risk
  factor. Today both are roots.

## Alternatives considered

- **Keep the installs in steps only.** Every required schema stays. Rejected as the end
  state: the schemas are most of what a host scan still installs without need.
- **A separate method "which providers does this filter need".** The client asks when a
  filter does not compile. Rejected: one more call for each asset, and the answer is
  needed for every filter that runs, so it belongs in the response that has the filters.
- **The client reads the provider from the compile error.** The error names an unknown
  identifier, not a provider. The client would need a table of all resources of all
  providers, which is the schema it does not have.
- **A table from resource name to provider in the client binary.** It goes stale with
  each provider release, and it does not cover fields that a provider adds to a
  resource.
- **Install the schema of every provider in the registry.** More downloads than today,
  for providers no policy of the space uses.
- **A list of entries, each with a code ID and its providers, next to a field
  `providers_known`.** This was the first shape of this change. Rejected: a client must
  build the lookup from the list itself, and the extra field says nothing that an
  absent entry does not say.

## References

- [`policy/cnspec_policy.proto`](../../policy/cnspec_policy.proto): `GetPolicyFiltersV2Resp`,
  `QueryProviders`
- [`policy/filter_providers.go`](../../policy/filter_providers.go): `AssetFilterProviders`
- [`policy/executor/filters_v2.go`](../../policy/executor/filters_v2.go):
  `ExecuteFilterQueriesByLevel`, `FilterSchemas`
- [`policy/executor/filters_v2_providers.go`](../../policy/executor/filters_v2_providers.go):
  the warning for a known filter that does not compile
- [`policy/scan/filter_schemas.go`](../../policy/scan/filter_schemas.go): the schemas of
  a level
- [`policy/bundle_require.go`](../../policy/bundle_require.go): `EnsureProviderSchemas`,
  `EnsureRequirementSchemas`
- [0016. Asset filters that depend on their group's filters](0016-asset-filter-dependencies.md)
- [0017. A scan installs the providers of its policies in steps](0017-provider-installs-in-steps.md)
