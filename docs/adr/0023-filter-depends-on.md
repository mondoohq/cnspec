# 0023. An asset filter can depend on another filter of its block

- **Status:** Proposed
- **Date:** 2026-12-10
- **Deciders:** @preslavgerchev
- **Consulted / Informed:** cnspec policy owners; owners of the policy resolver

## Context

ADR 0021 makes the asset filters a hierarchy: the filter of a check or query
depends on the filters of its group, and a client runs it only when one of
them matched. ADR 0022 lets a client install a provider only for the filters
that it runs.

Inside one filter, nothing is ordered. Many filters have the form `a && b`:
`a` reads only the asset, and `b` reads a provider:

```yaml
filters: asset.platform == "terraform-hcl" && terraform.resources.contains(nameLabel == "google_kms_crypto_key")
```

The filter compiles only with the terraform provider, so a client must install
that provider before it can run the filter, also on an asset where `a` is
false. At run time `&&` stops after a false left side, but the provider is
already installed by then.

A scan of one macOS host against a space with 1,583 asset filters installed
11 providers (1.2 GB). 548 of those filters have a first part that reads only
the asset and is false on macOS.

## Decision

A filter can depend on another filter of the same filters block. The policy
states the order:

```yaml
filters:
  - uid: is-terraform-hcl
    mql: asset.platform == "terraform-hcl"
  - mql: terraform.resources.contains(nameLabel == "google_kms_crypto_key")
    depends_on: is-terraform-hcl
```

1. A filter has a `uid` already. `depends_on` is new: the uid of another
   filter of the same block.
2. The two filters mean `a && b`: the block matches through `b` only when `a`
   matched too. A chain (`c` depends on `b`, `b` depends on `a`) means
   `a && b && c`.
3. A filter that another filter of the block depends on does not match the
   block by itself. Other filters of the block, without a link, match as
   before: the filters of a block are still alternatives.
4. The resolver applies rules 2 and 3. So the result is the same for every
   client, also for one that runs all filters at once.
5. `AssetFilterDependencies` reports `b` as dependent on `a`. A client that
   runs the filters level by level (ADR 0021) runs `a` first, and `b` only when
   `a` matched. It installs the provider of `b` only then. The client needs no
   change: it follows the dependencies that the service sends.
6. `a` keeps its place in the hierarchy: in a check, it depends on the group
   filters. `b` depends on `a` only.
7. A `depends_on` that names no filter of the block has no effect: the filter
   is a filter without a link.

The field is `depends_on` on `Mquery` (protobuf field 44). The `uid` and the
`depends_on` of a filter are part of the checksum of its block only when they
are set. No content has a filter with a `uid` today, so all checksums stay the
same. `cnspec policy fmt` keeps the list form for a filter with a `uid`, also
when it is the only filter of the block.

## Security implications

None. The decision does not change the threat model. A link only lets a
client skip an asset filter, and it lets the resolver match a block in fewer
cases. It does not change which data a check reads.

## Performance implications

A client runs fewer filters and installs fewer providers when content uses
links. No content uses them yet, so this change alone has no measurable
effect. The resolver follows the link of each matched filter in its block,
which is a lookup in a block of a few filters.

## Consequences

**Positive**

- The policy states which part of a filter runs first. Nothing is inferred
  from the MQL text.
- Content without links behaves exactly as today.
- A client needs no change. Clients that run all filters at once get the
  right result from the resolver.

**Negative**

- A service with an older cnspec ignores `depends_on`. It matches a block
  through `a` alone, so a check can apply to more assets than intended. Content
  with links must be published only after the services have this change.
- The same holds for a local scan with an older cnspec, for example an
  incognito scan of a bundle file.

**Follow-up**

- A lint rule: a `depends_on` must name a filter of the same block, and a chain
  must not be a cycle.
- Content: rewrite the `a && b` filters whose `b` reads a provider.

## Alternatives considered

- **The compiler or the service splits a filter at `&&`.** Rejected: the order
  would be inferred from the MQL text, not stated in the policy.
- **Statements on separate lines as the order.** Rejected: the runtime runs
  every statement of a query, also after a false one, while `&&` stops after a
  false left side. Separate lines would make the filters slower for every
  client that has the provider.
- **A check filter names the group filters it depends on.** This was the
  first version of this change. Rejected: it does not order the two parts of
  one filter, which is where the provider install happens.

## References

- ADR 0021: asset filters that depend on their group's filters
- ADR 0022: providers of execution queries
- `policy/explorer_filters.go`: `Filters.Supports`, `dependency`
- `policy/filter_dependencies.go`: `AssetFilterDependencies`
