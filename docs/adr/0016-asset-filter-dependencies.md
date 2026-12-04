# 0016. Asset filters that depend on their group's filters

- **Status:** Proposed
- **Date:** 2026-12-03 (point 6, the known limits: 2026-12-04)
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

### The resolver uses a matched filter for more than the group

The resolver looks at a policy only when one of the policy's *computed filters* matched
(`addPolicy`). The computed filters of a policy are its own filters and those of the
policies it depends on. It also refuses an asset for which no filter matched at all.

So a filter that has no effect of its own, such as the filter of a check in a group that
did not match, can still make the resolver look at a policy, or accept an asset. This
matters for a check without filters. It adds nothing to the computed filters of its
parent, so it runs only when a filter of other content under that parent matched:

```yaml
policies:
  - uid: company-baseline
    groups:
      - policies:
          - uid: windows-security
          - uid: asset-inventory
  - uid: windows-security
    groups:
      - filters: asset.family.contains('windows')
        checks:
          - uid: x86-mitigations
            filters: asset.arch == "x86_64"
            mql: 1 == 1
  - uid: asset-inventory          # no filters anywhere
    groups:
      - checks:
          - uid: asset-has-name
            mql: asset.name != ""
```

The computed filters of `company-baseline` are the two filters of `windows-security`.
On a Linux host, `asset-has-name` runs when the host is x86_64 and does not run when it
is arm64: the arch filter of a Windows check decides. Nobody wrote that dependency.

In the policies that Mondoo ships, no policy has this shape: every check has filters of
its own or is in a group with filters (counted on 2026-12-04 from the YAML of 565
policies and query packs). A policy that a customer wrote can have it.

## Decision

A new RPC, `GetPolicyFiltersV2`, returns the asset filters of a policy together with the
dependencies between them. A scan evaluates a dependent filter only when a filter it
depends on matched. The resolver does not change.

1. **The RPC.** `GetPolicyFilters` and its response stay exactly as they are.

   ```proto
   rpc GetPolicyFiltersV2(GetPolicyFiltersV2Req) returns (GetPolicyFiltersV2Resp) {}

   message GetPolicyFiltersV2Req  { string mrn = 1; }
   message GetPolicyFiltersV2Resp {
     repeated Mquery filters = 1;                 // the same filters as GetPolicyFilters
     repeated FilterDependency dependencies = 2;
   }
   message FilterDependency {
     string code_id = 1;              // the dependent filter
     repeated string depends_on = 2;  // code IDs of its group's filters; one match is enough
   }
   ```

   A filter with no entry in `dependencies` is unconditional.
2. **Behind a server-controlled feature.** A scan calls `GetPolicyFiltersV2` only when the
   mql feature `PolicyFiltersV2` is active for it. The feature is off by default. A
   service sends it for a scope with the scan parameters, so it can be switched on for one
   space at a time, and switched off again. Without it, the scan calls `GetPolicyFilters`
   and evaluates every filter, exactly as before this change.
3. **No fallback.** `LocalServices.GetPolicyFiltersV2` works like the other methods of
   the hub: it calls the upstream when there is one, and the local data lake when there
   is none. An error of the upstream is returned as it is. A service sends the feature
   only when it has the method. A scan with the feature set by hand
   (`MONDOO_FEATURES`) against a service without the method fails.
   `GetPolicyFilters` can be retired when no supported client calls it.
4. **Who computes the dependencies.** `Bundle.AssetFilterDependencies` takes the computed
   filters of a policy and walks every policy in the bundle. The filter of a check or
   query (and of its variants) depends on the filters of its group.
5. **Who uses them.** `executor.ExecuteFilterQueriesWithDependencies` runs the
   unconditional filters first, then each dependent filter that has a matched dependency.
   `ExecuteFilterQueries` is not changed.
   `runPolicy` has the feature check. With the feature, it gets and evaluates the filters
   with `matchingFiltersV2`, which is in a file of its own. Without
   it, it uses `GetPolicyFilters` and `UpdateFilters` as before. The rest of `runPolicy`
   is the same for both.
6. **The resolver does not change, and these limits are accepted.** A filter that the
   client skipped is not among the matched filters. The resolver uses the matched
   filters in three places, and the dependencies cover the first one only:

   | The resolver | With every filter evaluated | With dependencies |
   |---|---|---|
   | matches a group by its filters | the checks of a group that did not match are not added | the same: their filters were skipped without effect |
   | looks at a policy when one of its computed filters matched | a true check filter of a group that did not match is enough | that filter is skipped. When no other filter of the policy matched, the resolver does not look at the policy |
   | refuses an asset for which no filter matched | an asset on which only such a filter is true gets a policy, usually without checks | the asset is refused |

   The known limits that follow:
   - **A check without filters can be lost.** In the example of the Context, a scan
     with dependencies on a Linux x86_64 host does not run `asset-has-name`: the arch
     filter is skipped, and nothing else under `company-baseline` matched. This needs a
     check, query or risk factor without filters, in a group without filters, in a
     policy whose other filters do not match the asset. No policy that Mondoo ships has
     that shape.
   - **An asset on which only dependent filters are true is refused** with "asset
     doesn't support any policies". Before, it got a policy without checks.
   - **A policy that the resolver cannot drop**, such as the policy of a space, had a
     reporting job without checks when its only matched filter was a dependent one. It
     has none with dependencies.

   `TestAssetFilterDependencies_KnownLimits` pins the first two. A change of the
   resolver that removes these limits was written and taken out again (see
   Alternatives): it was a second walk over the policies, and there is no known policy
   that needs it.
7. **The list of dependencies is best effort.** A filter that runs without need costs
   time and gives the result of a scan without dependencies. A filter that is listed as dependent by mistake hides a
   policy from the asset. So `AssetFilterDependencies` lists a dependency only when it is
   certain:

   | Case | Result |
   |---|---|
   | A filter is used in several groups | It depends on the filters of all of them |
   | A filter is unconditional anywhere: a group filter, in a group without filters, or a filter of a risk factor or of its checks and queries | Unconditional |
   | A group filter has no code ID | The filters of that group's checks and queries are unconditional |
   | A filter it would depend on is not in the given list of computed filters. A service can build that list in another way than from the bundle. | Unconditional |
   | A variant of a query cannot be looked up, so not every use of its filters is known | No dependencies at all |

8. **The matched filters are sent back unchanged.** A client sends the matched filters
   back for the resolution. They are the filters the service sent, unchanged.

A service decides to implement `GetPolicyFiltersV2` with `AssetFilterDependencies`. cnspec's
own local services do the same for a scan without a platform: they compute the
dependencies from the bundle of the asset. Such a scan calls the method only when the
`PolicyFiltersV2` feature is set, and it has no server to set it.

## Security implications

The new method returns the same filters as `GetPolicyFilters` for the same policy, so a
service must put it behind the same authorization. Apart from that, this decision does
not change the threat model. A dependency can only stop a filter from running. A wrong
dependency could hide a policy from an asset, so the rules in the decision all fall back
to "unconditional".

A check that does not run is the risk of this change (point 6): a customer could miss
a finding. It needs a policy shape that is not in the content Mondoo ships, and a
service can find it before the feature is on by a comparison of the two results.

One effect is positive: a host scan no longer starts a cloud provider, with the
credentials found on that host, for a filter of a group that does not apply to the host.

## Performance implications

Positive on the client. In the measured scan the filters evaluated went from 759 to 369,
the provider starts through the allowlist from 1 to 0, and the refused cross-provider
calls from 275 to 0. The execution job of the resolved policy was identical.

`AssetFilterDependencies` walks every group of every policy in the bundle each time
the list is built. It was not timed on a large bundle.

The second evaluation step adds one more execution of the filter graph when at least one
dependent filter applies. With the feature off, a scan makes the same calls as before.

## Consequences

**Positive**
- Filters of groups that do not match the asset are not evaluated. Existing policies get
  this without a change.
- Nothing changes for a scan until a service switches the feature on for its scope. A
  client from before the change calls `GetPolicyFilters`, which is untouched, also in
  what a service has cached for it.

**Negative**
- Every implementation of the `PolicyHub` interface needs the new method.
- With the feature on, the known limits of point 6 apply. A check without filters can
  be lost for a policy shape that customers can write.
- The matched filters, and with them the filters checksum of a resolved policy, change
  for an asset once its client uses dependencies. Filters that matched without effect
  are no longer in the list.

**Follow-up**
- Decide if a scan without a platform uses dependencies by default.
- Time `AssetFilterDependencies` on a large bundle.
- Count, on a service, the assets whose result differs with dependencies, before the
  feature is switched on for a scope. A lost check must be looked at.
- If a real policy needs it, make the resolver independent of filters without effect
  (see Alternatives).

## Alternatives considered

- **Store the dependencies in the filter itself, in the unused `Filters` field of the
  filter `Mquery`.** This was the first version of this change, and it was dropped. A
  client sends the matched filters back for the resolution, unchanged, so the new data
  reached the resolver of every client, also of one that does not know about
  dependencies. The resolver tried to compile it and the scan failed. A list cached by
  one build and served by another failed the same way.
- **A new field on `Mqueries`, the response of `GetPolicyFilters`.** This was the second
  version. It works on the wire, because an older client ignores an unknown field. It was
  dropped because `Mqueries` is a general list of queries that other code also uses, and
  the field has no meaning there. A response message of its own states what it is for.
- **Change the response of `GetPolicyFilters` to a new message that has the fields of
  `Mqueries` and the dependencies.** This was a later version. The two messages are the
  same on the wire, so it works with older clients and older services. It was dropped
  in favor of a method of its own: `GetPolicyFilters` and every caller of it stay as
  they are.
- **Change the resolver so that "no filters" means "every asset".** A field on the
  resolve request chose new rules: the resolver looked at a policy when something in it
  applied, without the computed filters, and refused an asset when the resolved policy
  had no query. That removed all three limits of point 6. It was written, reviewed
  twice, and taken out on 2026-12-04: it needed a second walk over the policies that
  mirrors `addPolicy`, a cache key of its own, and a change to how a service stores a
  resolved policy with no matched filter. No known policy needs it.
- **Make every computed filter of a policy with a check without filters unconditional.**
  This keeps the first limit away without a resolver change. It was dropped: it gives up
  all dependencies under such a policy, also under a parent of it.
- **Run every dependent filter when no unconditional filter matched.** This keeps the
  second limit away. It was dropped with the previous one, to keep one rule.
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

- [`policy/cnspec_policy.proto`](../../policy/cnspec_policy.proto): `GetPolicyFiltersV2`,
  `GetPolicyFiltersV2Req`, `GetPolicyFiltersV2Resp`, `FilterDependency`
- [`policy/hub.go`](../../policy/hub.go):
  `LocalServices.GetPolicyFiltersV2`
- [`policy/filter_dependencies.go`](../../policy/filter_dependencies.go):
  `Bundle.AssetFilterDependencies`
- [`policy/executor/filters_v2.go`](../../policy/executor/filters_v2.go):
  `ExecuteFilterQueriesWithDependencies`
- [`policy/scan/policy_filters_v2.go`](../../policy/scan/policy_filters_v2.go):
  `matchingFiltersV2`. The feature check that uses it is in `runPolicy`,
  [`policy/scan/local_scanner.go`](../../policy/scan/local_scanner.go).
- [`policy/resolved_policy_builder.go`](../../policy/resolved_policy_builder.go):
  `isGroupMatching`, `addPolicy`, `addQuery`
- [`policy/filter_dependencies_limits_test.go`](../../policy/filter_dependencies_limits_test.go):
  the same checks when every check needs a filter, and the known limits
- mql `features.yaml`: `PolicyFiltersV2` (mondoohq/mql#13038)
