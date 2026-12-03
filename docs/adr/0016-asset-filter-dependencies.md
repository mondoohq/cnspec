# 0016. Asset filters that depend on their group's filters

- **Status:** Proposed
- **Date:** 2026-12-03
- **Deciders:** @preslavgerchev
- **Consulted / Informed:** cnspec policy owners; owners of the policy resolver

## Context

Before a scan runs any check, it evaluates the asset filters of every policy that is
enabled for the asset. The list it evaluates is flat. It holds the filters of each
policy group and, next to them, the filters of each check and query in those groups
(`gatherLocalAssetFilters`, `policy/policy.go`).

The resolver does not treat them as equals. It first asks if a group matches: one of the
group's own filters must be true (`isGroupMatching`,
`policy/resolved_policy_builder.go`). Only for a matching group does it look at the
group's checks and queries, and at their filters. So the filter of a check or query only
matters when a filter of its group is true.

The evaluation ignores that. A filter such as

```yaml
groups:
  - filters: asset.platform == "azure-postgresql-flexible-server"
    queries:
      - uid: owner
        filters: azure.subscription.postgreSqlService.flexibleServer.tags["Owner"] != null
```

runs its query filter on every asset, with nothing in front of it. On an asset of
another provider this has a cost and no effect on the result:

- The runtime refuses the call when the resource's provider is not a dependency of the
  asset's provider.
- For a provider on the legacy cross-provider allowlist, the runtime starts that
  provider. On a host scan this starts, for example, the azure provider, which then
  tries to sign in.

Measured on one scan of a macOS host with 17 providers installed: the scan evaluated
759 filters, started the azure provider once and logged 275 refused cross-provider
calls. All of that came from filters of groups that did not match the asset.

Policy authors can avoid this by repeating the group's check in every query filter.
That cannot be required of existing content, and policies that customers wrote must keep
working as they are.

## Decision

`GetPolicyFilters` reports which filters depend on a group filter, in a new field next to
the filters. A scan evaluates a dependent filter only after one of the filters it depends
on matched.

1. **The wire shape.** The response message `Mqueries` gets a second field:

   ```proto
   message Mqueries {
     repeated Mquery items = 2;                   // unchanged: the full flat list
     repeated FilterDependency dependencies = 3;  // new
   }
   message FilterDependency {
     string code_id = 1;              // the dependent filter
     repeated string depends_on = 2;  // code IDs of its group's filters; one match is enough
   }
   ```

   A filter with no entry is unconditional. The filters in `items` are exactly what they
   were. `Mqueries` is used by `GetPolicyFilters` only.
2. **Who computes it.** `Bundle.AssetFilterDependencies` takes the computed filters of a
   policy and walks every policy in the bundle. The filter of a check or query (and of its
   variants) depends on the filters of its group. The rules:
   - A filter that is used in several groups depends on the filters of all of them.
   - A filter that is unconditional anywhere is unconditional: as a group filter, in a
     group without filters, or as a filter of a risk factor or of its checks and queries.
   - A filter is unconditional when one of the filters it would depend on is not in the
     list.
3. **Who uses it.** `executor.ExecuteFilterQueries` takes the response. It runs the
   unconditional filters first, then each dependent filter that has at least one matched
   dependency. It returns the matched filters as the service sent them.
4. **The resolver does not change.** A client sends the matched filters back for the
   resolution, and they carry nothing new.
5. **The data lake interface carries the response.** `DataLake.GetPolicyFilters` returns
   `*Mqueries` instead of a list of filters, so an implementation can set the
   dependencies.

The service that serves the filter list decides to call `AssetFilterDependencies`.
cnspec's own local services do not call it yet, so a scan without a platform evaluates
all filters as before.

## Security implications

None — this decision does not change the threat model. A dependency can only stop a
filter from running. It cannot make a policy apply: the resolver still needs a matching
group filter and a matching filter of the check or query. A wrong dependency could hide
a policy from an asset, so the rules in the decision all fall back to "unconditional".

One effect is positive: a host scan no longer starts a cloud provider, with the
credentials found on that host, for a filter of a group that does not apply to the host.

## Performance implications

Positive on the client. In the measured scan the filters evaluated went from 759 to 369,
the provider starts through the allowlist from 1 to 0, and the refused cross-provider
calls from 275 to 0. The execution job of the resolved policy was identical.

`AssetFilterDependencies` walks every group of every policy in the bundle each time
the list is built. It was not timed on a large bundle.

The second evaluation step adds one more execution of the filter graph when at least one
dependent filter applies.

## Consequences

**Positive**
- Filters of groups that do not match the asset are not evaluated. Existing policies get
  this without a change.
- Both directions of version skew keep today's behaviour: a client that does not know
  the field ignores it and evaluates every filter, and a service that does not send it
  leaves every filter unconditional. The same holds for a cached response from before
  the change.

**Negative**
- `DataLake.GetPolicyFilters` and `executor.ExecuteFilterQueries` change their Go
  signatures. Code that implements or calls them must follow.
- The matched filters, and with them the filters checksum of a resolved policy, change
  for an asset once its client uses dependencies. Filters that matched without effect
  are no longer in the list.

**Follow-up**
- Use dependencies in cnspec's local services, for scans without a platform.
- Time `AssetFilterDependencies` on a large bundle.

## Alternatives considered

- **Store the dependencies in the filter itself, in the unused `Filters` field of the
  filter `Mquery`.** This was the first version of this change, and it was dropped. A
  client sends the matched filters back for the resolution, unchanged, so the new data
  reached the resolver of every client, also of one that does not know about
  dependencies. The resolver tried to compile it and the scan failed. A list cached by
  one build and served by another failed the same way. A separate field keeps the filters
  as they are, so neither case exists.
- **A new RPC that returns the filters by group.** Rejected: it needs its own
  authorization and its own cache on the service, and a client needs a fallback. A new
  field on the existing response gives the same information.
- **Add the group's check to every query filter in the content.** Rejected: it fixes one
  policy at a time, it does not reach policies that customers wrote, and the next policy
  brings the shape back.
- **Combine the group filter and the query filter into one MQL expression.** Rejected:
  a filter can be several statements, so the text cannot simply be joined, and the
  resolver matches filters by code ID, so every combined filter would need a second
  identity.
- **Evaluate group filters first by sending the policy structure to the client.**
  Rejected: the client would need the whole bundle to evaluate filters. The dependency
  list carries the one fact that is needed.
- **Refuse provider starts through the legacy allowlist during filter evaluation.**
  Rejected for this problem: it treats one symptom, and a filter that legitimately needs
  such a provider would change its result.

## References

- `policy/cnspec_policy.proto` (`Mqueries`, `FilterDependency`), `policy/filter_dependencies.go`,
  `policy/executor/graph.go`
- `policy/resolved_policy_builder.go` (`isGroupMatching`, `addPolicy`, `addQuery`)
