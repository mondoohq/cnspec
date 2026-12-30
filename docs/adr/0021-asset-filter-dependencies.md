# 0021. Asset filters that depend on their group's filters

- **Status:** Proposed
- **Date:** 2026-12-03 (the V2 filter rules of point 6: 2026-12-04)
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

### A second problem: content without filters

The resolver looks at a policy only when one of the policy's *computed filters* matched
(`addPolicy`). The computed filters of a policy are its own filters and those of the
policies it depends on. A policy without computed filters always passes
(`Filters.Supports`), so "no filters" means "every asset" for that policy.

That meaning is lost one level up. Content without filters adds nothing to the computed
filters of its parent:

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

This matters for the first problem. A scan that skips the arch filter, because the
windows group did not match, takes away the one match that let the resolver reach
`asset-has-name`. So the two problems have to be solved together.

In the policies that Mondoo ships, no policy has this shape: every check has filters of
its own or is in a group with filters (counted on 2026-12-04 from the YAML of 565
policies and query packs). A policy that a customer wrote can have it.

## Decision

A new RPC, `GetPolicyFiltersV2`, returns the asset filters of a policy together with the
dependencies between them. A scan evaluates a dependent filter only when a filter it
depends on matched. Its matched filters are resolved with the *V2 filter rules*, in which
"no filters" means "every asset" at each level.

1. **The RPC.** `GetPolicyFilters` and its response stay exactly as they are.

   ```proto
   rpc GetPolicyFiltersV2(GetPolicyFiltersV2Req) returns (GetPolicyFiltersV2Resp) {}

   message GetPolicyFiltersV2Req  { string mrn = 1; }
   message GetPolicyFiltersV2Resp {
     reserved 1;
     repeated Mquery filters = 2;                 // the same filters as GetPolicyFilters
     repeated FilterDependency dependencies = 3;
   }
   message FilterDependency {
     string code_id = 1;              // the dependent filter
     repeated string depends_on = 2;  // code IDs of its group's filters; one match is enough
   }
   ```

   A filter with no entry in `dependencies` is unconditional.

   `filters` has the field number of `Mqueries.items`, the response of `GetPolicyFilters`.
   So the bytes of a `GetPolicyFiltersV2Resp` are also a valid `Mqueries`: a reader of
   `Mqueries` gets the filters and does not see the dependencies. A service can keep one
   stored response for a policy and answer both calls with it. Until 2026-12-08 the
   numbers were 1 and 2, and a reader of `Mqueries` then read the dependencies as
   filters. No release had the message when the numbers changed.
   `TestGetPolicyFiltersV2Resp_IsAlsoAnMqueries` guards it.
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
   query (and of its variants) depends on the filters of its group. So the dependencies
   that it reports have two levels: a group filter is always unconditional.
5. **Who uses them: a client runs the filters level by level, to any depth.**
   `executor.ExecuteFilterQueriesWithDependencies` runs the unconditional filters first.
   Then it runs, again and again, the filters that did not run yet and that depend on a
   filter that matched, until no filter is left that can run (`runLevelByLevel`). A
   filter runs once at most.

   Dependencies must not form a cycle. The ones of item 4 cannot: a group filter is
   always unconditional, so no filter depends on a dependent filter (a test has the
   shape that would give a cycle: two groups that use each other's filter). For a
   response of another service that has a cycle, the client removes the dependencies
   of each filter in it, so that the filter runs in the first level (`breakCycles`),
   and logs a warning. That is the safe direction of item 7: a filter that runs
   without need changes nothing, and a filter that never runs hides its checks.

   The client does not rely on the two levels of item 4. The policy model has more: the
   resolver looks at the policies of a group only after the group matched, so the group
   filters of a nested policy depend on the filters of the group above, and a variant
   has filters under its check. A service can report those dependencies later, with no
   change to the message and no new client. That is why the depth is open from the
   first client: a client with a fixed two levels would never run a filter of a third
   level, and the asset would lose checks.
   `ExecuteFilterQueries` is not changed.
   `runPolicy` has the feature check. With the feature, it gets and evaluates the filters
   with `matchingFiltersV2`, which is in a file of its own. Without
   it, it uses `GetPolicyFilters` and `UpdateFilters` as before. The rest of `runPolicy`
   is the same for both, also the resolve request.
6. **The V2 filter rules.** The resolver uses these rules when the mql feature
   `PolicyFiltersV2` is active in the context of the resolve call. Without it the
   resolver works as before (the V1 rules). There is no field on a request:
   - a scan without a platform has the feature in its context, and the local resolver
     reads it there;
   - a service knows the scope it switched the feature on for, and sets the feature in
     the context before it calls the resolver.

   So the rules are a property of the scope, not of one client. A client from before
   this change that scans in such a scope evaluates every filter and gets the V2
   result too, which is the same result as for a client that skipped filters.

   | | V1 rules | V2 rules |
   |---|---|---|
   | A group applies | it has no filters, or one of them matched | the same |
   | A check or query applies | it has no filters, or one of them matched; with variants, the first variant that applies | the same |
   | The resolver looks at a policy | one of its computed filters matched | **something in the policy applies** |
   | The resolver refuses the asset | no filter matched | no filter matched **and nothing applies** |
   | A filter matched and nothing applies | a policy without checks | the same |

   With the V2 rules the resolver does not use the computed filters. `addPolicy` looks
   at every policy and adds what applies, as it does with the V1 rules. At its end it
   takes a policy out again when nothing was connected to it: no check, query, risk
   factor or policy (`keepIfSomethingApplies`, `policy/filter_rules.go`). So there is one
   walk over the policies, and the rule cannot differ from what `addPolicy` adds. The
   root policy stays when a filter of the asset matched. So an asset to which nothing
   applies is handled as with the V1 rules: it is refused when no filter matched, and
   it gets a policy without checks when one did.

   So a check runs when its group applies and the check applies. Nothing else has an
   effect: not the filters of other checks, and not the policies around it. The filter
   of a check or query in a group that did not match has no effect at all, and the
   client can skip it. That is the only rule the dependencies need. A scan that skipped
   filters and a scan that ran every filter resolve to the same policy, so the
   best-effort list of dependencies cannot change the result (point 7).

   The two sets of rules give different results in these cases:
   - A check without filters, in a group without filters, now runs on an asset where
     no filter under its parent matched. Before, it did not run there, or the resolver
     refused the asset. No policy that Mondoo ships has this shape (see Context).
   - An asset whose only matched filters are ones that a scan with dependencies skips,
     such as the filter of a check in a group that did not match, has no matched
     filter in that scan. When nothing applies to it, it is refused. With the V1 rules
     it gets a policy without checks. A scan that ran every filter still gives it that
     policy, so this is the one case where the two kinds of scan differ: neither runs
     a check.
   - A policy that has a matched filter and nothing that applies no longer has a
     reporting job. With the V1 rules a policy that the resolver cannot drop, such as
     the policy of a space, got one.

   The resolved-policy cache has a key of its own for the V2 rules, because the same
   matched filters can resolve to another policy.
7. **The list of dependencies is best effort.** A filter that runs without need costs
   time and changes nothing. A filter that is listed as dependent by mistake hides a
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

The V2 rules make a check without filters run on more assets than before. That content
is in a policy that is assigned to the asset, and its author gave it no filters, so it
runs where the author said it runs. A client cannot choose the rules: a service decides
them for a scope.

One effect is positive: a host scan no longer starts a cloud provider, with the
credentials found on that host, for a filter of a group that does not apply to the host.

## Performance implications

Positive on the client. In the measured scan the filters evaluated went from 759 to 369,
the provider starts through the allowlist from 1 to 0, and the refused cross-provider
calls from 275 to 0. The execution job of the resolved policy was identical.

`AssetFilterDependencies` walks every group of every policy in the bundle each time
the list is built. It was not timed on a large bundle.

Each level after the first adds one more execution of the filter graph, when at least
one filter of that level can run. With the dependencies of item 4 that is one more
execution at most. With the feature off, a scan makes the same calls as before.

With the V2 rules `addPolicy` looks at every policy of the bundle, where the V1 rules
stop at a policy whose computed filters did not match. For such a policy it checks each
group, and for a group without filters each check: a map lookup for each filter. A
resolution that succeeds is cached, so this runs once for each set of matched filters. A
refusal is not cached: an asset with no matched filter stops at once with the V1 rules,
and is resolved on each scan with the V2 rules. This was not timed.

`addPolicy` takes the properties of a policy before it knows if the policy applies. A
property can set the property of a check in another policy, and the first one that is
taken wins. So with the V2 rules `addPolicy` keeps a copy of the properties before it
looks at a policy, and puts the copy back when it takes the policy out again
(`propsBeforePolicy`, `keepIfSomethingApplies`). That is one copy of all properties for
each policy of the bundle, in a resolution that is not from the cache. A review found
the case with a test: without the copy, a property of a policy that did not apply
changed a check of a policy that did (corrected 2026-12-04).

## Consequences

**Positive**
- Filters of groups that do not match the asset are not evaluated. Existing policies get
  this without a change.
- Nothing changes for a scan until a service switches the feature on for its scope. A
  client from before the change calls `GetPolicyFilters`, which is untouched, also in
  what a service has cached for it.

- With the feature on, content without filters runs on every asset its policy is
  assigned to, as its author wrote it.

**Negative**
- Every implementation of the `PolicyHub` interface needs the new method.
- A service that sends the feature to clients must also set it in the context of its
  resolver for the same scope. With dependencies and the V1 rules, a check without
  filters can be lost.
- A service decides the rules when it resolves, and a client got its feature at the
  start of the scan. When the feature is switched off for a scope between the two, that
  one scan skipped filters and is resolved with the V1 rules.
- With the feature on, the result changes for a policy with content without filters
  (point 6). A comparison of the two paths on a service must expect that.
- The matched filters, and with them the filters checksum of a resolved policy, change
  for an asset once its client uses dependencies. Filters that matched without effect
  are no longer in the list.

**Follow-up**
- Decide if a scan without a platform uses dependencies by default.
- Time `AssetFilterDependencies` on a large bundle.
- Count, on a service, the assets whose result differs between the V1 and V2 rules,
  before the feature is switched on for a scope.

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
- **Keep the V1 rules, and make every computed filter of a policy with content without
  filters unconditional.** This was in the change until 2026-12-04. It keeps every
  result as it is today. It was dropped: it gives up all dependencies under such a
  policy, also under a parent of it, and it keeps the behaviour of the second problem
  (see Context).
- **Keep the V1 rules, and run every dependent filter when no unconditional filter
  matched.** This went with the previous alternative, to keep the asset from being
  refused. Dropped for the same reason.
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
- [`policy/filter_rules.go`](../../policy/filter_rules.go): the V1 and V2 filter rules,
  `keepIfSomethingApplies`
- [`policy/filter_rules_test.go`](../../policy/filter_rules_test.go): the matrix of
  groups, checks and variants with and without filters
- [`policy/testdata/filter-rules`](../../policy/testdata/filter-rules): one policy file
  for each case, with what it resolves to with the V1 and the V2 rules in
  `TestFilterRulesV2_Testdata`
- mql `features.yaml`: `PolicyFiltersV2` (mondoohq/mql#13038)
