# 0022. Each execution query names the providers it reads

- **Status:** Proposed
- **Date:** 2026-12-07
- **Deciders:** @preslavgerchev
- **Consulted / Informed:** cnspec policy owners; owners of the provider runtime in mql

## Context

A scan that reports to Mondoo Platform installs the binaries of the providers that its
assets need after the resolve (ADR "A scan installs the providers of its policies in
steps", step 3). It takes them from the `require` lists of the policies and query packs
that apply to the asset.

A `require` list is for a policy. What an asset runs is less than that:

- A check with variants runs one variant. A policy for Okta with a Terraform variant
  lists `terraform`, so a scan of an Okta organization installs `terraform` and never
  starts it.
- A policy with a group for each platform reads the provider of each platform. Each
  group runs only on assets of its platform. With an accurate list, every asset of the
  policy installs every one of those providers.
- A list can be wrong. The linter now checks it (`require-missing-provider`,
  `require-unused-provider`), but only for bundles that are linted.

The resolved policy does not have these problems. A service builds it for one asset,
after the filters and the variants, and it has the compiled code of exactly the queries
that the asset runs. When mql compiles code, it records the providers whose resources
and fields the code touches. A compiled query, filter and property already keep those
names in a field `providers`.

## Decision

1. **`ExecutionQuery` gets a field `providers`.** The resolver sets it where it
   compiles the query (`mquery2executionQuery`, `policy/resolver.go`), with the helper
   that a compiled query uses (`providersOfCompiledMql`). Checks, data queries, the
   variant that matched and properties all become execution queries there. The list
   leaves no provider out: `core`, which a client has built in today, is in it too.

2. **A scan installs the binaries of the providers that its execution queries name.**
   After the resolve, `installProvidersOfResolvedPolicy`
   (`policy/scan/policy_providers.go`) collects the providers of all execution queries
   of the resolved policy and installs them with `policy.EnsureProviderBinaries`. It
   does not read `require`. It leaves out the providers that the client has built in.
   It asks mql which ones those are (`providers.GetBuiltinProviderNames`) and does not
   name them itself.

3. **The list is known when one execution query names a provider.** One resolve builds
   a resolved policy, so its queries all have their providers or none has. When no
   query names a provider, the scan does what it did before: it installs what the
   `require` lists of the applied policies name. This is the case for a service whose
   resolver does not set the field, and for a resolved policy that was stored before
   the field existed.

4. **No checksum changes.** The field is in no checksum of the execution query, the
   execution job, the collector job or the resolved policy. A stored resolved policy is
   found as before. It gets the field when the service builds it again.

What does not change:

- The steps before the resolve: the schemas for the asset filters.
- A scan without a platform. It compiles its bundle on the client, so it needs the
  providers before the resolve, and `require` names them.
- `require` in a bundle. It stays for a scan without a platform, for the linter, as the
  fallback of this decision, and as documentation of what a policy is for.

## Security implications

This decision does not widen what a scan can install or reach.

- A service names providers, and the client installs them from the same registry, with
  the same verification as every other provider install. A service already decides
  which code the client runs; the names add nothing to that.
- A wrong name costs a download of a provider that the asset does not start. A missing
  name means that a provider is not installed, and a query that reads it does not get
  its data. This is the same result as a provider that is missing in a `require` list
  today.
- The design fails open to the behaviour before it: without names, the `require` lists
  apply.

## Performance implications

Expected: fewer provider binaries on a client, because the list is for the asset and
not for its policies. The measured numbers are in the pull request of this change, when
a run against a service that sets the field exists.

- The resolver calls one function for each execution query, on data that the compile
  already made. It compiles nothing more.
- The client reads the providers of the execution queries of one resolved policy:
  one loop over the queries for each asset.
- A resolved policy gets a short list of names for each execution query.

## Consequences

**Positive**
- An asset installs the providers that its checks read. A provider that only a variant
  or a group for another platform reads is not installed.
- A policy with a `require` list that has too little still runs: the list is not the
  source any more.
- A service that sets the field needs no knowledge of the client. The client decides
  what it must install.

**Negative**
- Two sources for the same decision during the change: the execution queries, and
  `require` as the fallback.
- A name with two owners gives one of them. mql records the provider that its merged
  schema resolves a resource to, and for a resource that two providers define
  (`vulnmgmt` is in `os` and `vsphere`) that choice is not stable. At run time the
  provider of the connection wins, so the cost is one install without need, not a wrong
  result.
- A stored resolved policy has no names until the service builds it again, so the
  fallback stays in use for some time after a service has the change.

**Follow-up**
- A service must use a cnspec version with this change for its resolver to set the
  field.
- Decide if the resolver version must change so that stored resolved policies are built
  again. That changes the checksum of every resolved policy once.

## Alternatives considered

- **Read the two records of the compiled code on the client.** An execution query has
  its code bundle, and the bundle has `provider_schemas` and `min_provider_versions`.
  That needs no new field and works with services as they are. Rejected: the client
  would depend on the inside of the compiled code, and mql describes one of the two
  records as provenance, not as a requirement. The field is the contract.
- **Keep `require` as the source.** Rejected for the reasons in the context: it is for
  a policy, not for an asset.
- **A `require` list for each group or check.** It moves the same hand-written list one
  level down. The compile already knows the answer.

## References

- [`policy/cnspec_policy.proto`](../../policy/cnspec_policy.proto): `ExecutionQuery.providers`
- [`policy/resolver.go`](../../policy/resolver.go): `mquery2executionQuery`
- [`policy/query_providers.go`](../../policy/query_providers.go): `providersOfCompiledMql`
- [`policy/scan/policy_providers.go`](../../policy/scan/policy_providers.go):
  `installProvidersOfResolvedPolicy`, `providersOfExecutionQueries`
- [`policy/bundle_require.go`](../../policy/bundle_require.go): `EnsureProviderBinaries`,
  `RequiredProviders`
