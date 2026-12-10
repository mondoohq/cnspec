# 0023. A check filter names the group filters it depends on

- **Status:** Proposed
- **Date:** 2026-12-10
- **Deciders:** @preslavgerchev
- **Consulted / Informed:** cnspec policy owners; owners of the policy resolver

## Context

ADR 0021 makes the asset filters a hierarchy. The filter of a check or query
depends on the filters of its group, and a client runs it only when one of
them matched. A client also installs a provider only for the filters that it
runs (ADR 0022). So a filter that reads a provider costs nothing on an asset
where its group did not match.

The dependency is coarse. A check filter depends on every filter of its group.
Many groups hold checks for several platforms: a check for the cloud resource
and variants of it for Terraform HCL, plan and state. Such a group needs a
filter for each platform. On a GCP KMS key ring asset the group matches, so
the client runs every check filter of the group, also the Terraform ones:

```
asset.platform == "terraform-hcl" && terraform.resources.contains(nameLabel == "google_kms_crypto_key")
```

To run that filter, the client must install the terraform provider, only to
learn that the asset is not a Terraform asset.

A scan of one macOS host against a space with 1,583 asset filters installed
11 providers (1.2 GB). 548 of those filters start with a platform condition
that is false on macOS and read a provider in a second part.

## Decision

A filter can name, by `uid`, the filters of its group that it depends on.

1. A filter of a group can have a `uid`. A filter has this field already.
2. A filter of a check or query can have `depends_on`: a list of uids of the
   filters of its group.
3. A filter with `depends_on` depends only on the named group filters. A
   client runs it only when one of them matched. A filter without
   `depends_on`, or whose `depends_on` names no filter of its group, depends
   on every filter of its group, as today.
4. The author is responsible for one rule: a filter with `depends_on` must be
   false whenever all of the named filters are false. In practice its first
   part is the condition of a named filter. Then a client that skips the
   filter gets the same resolved policy as a client that runs every filter.

Example (the MQL of the two checks is illustrative):

```yaml
policies:
  - uid: gcp-kms
    groups:
      - title: Cloud KMS
        filters:
          - uid: gcp-kms-keyring
            mql: asset.platform == "gcp-kms-keyring"
          - uid: terraform-hcl
            mql: asset.platform == "terraform-hcl"
        checks:
          - uid: kms-key-rotation
queries:
  - uid: kms-key-rotation
    variants:
      - uid: kms-key-rotation-gcp
      - uid: kms-key-rotation-terraform-hcl
  - uid: kms-key-rotation-gcp
    filters:
      - mql: asset.platform == "gcp-kms-keyring"
        depends_on: [gcp-kms-keyring]
    mql: gcp.project.kmsService.keyrings.all(cryptokeys.all(rotationPeriod != empty))
  - uid: kms-key-rotation-terraform-hcl
    filters:
      - mql: asset.platform == "terraform-hcl" && terraform.resources.contains(nameLabel == "google_kms_crypto_key")
        depends_on: [terraform-hcl]
    mql: terraform.resources.where(nameLabel == "google_kms_crypto_key").all(arguments.rotation_period != empty)
```

On a GCP KMS key ring asset, the client runs the `terraform-hcl` group filter,
which is false, and so it does not run the Terraform check filter and does
not install the terraform provider.

The field is `depends_on` on `Mquery` (protobuf field 44). It is part of the
checksum of the filter only when it is set, so the checksums of all existing
content stay the same. `cnspec policy fmt` keeps the list form for a filter
that has a `uid` or `depends_on`.

## Security implications

None. The decision does not change the threat model. A dependency only lets a
client skip an asset filter. It does not change which data a check reads, and
a filter that is skipped is treated as a filter that did not match.

## Performance implications

A client runs fewer filters and installs fewer providers on assets where a
group matches for one platform. The size of the effect depends on how much
content uses the field. No content uses it yet, so this change alone has no
measurable effect.

The dependencies are computed when the server builds the filters response, in
the same walk over the policies as today. The extra work is one lookup of the
named uids in the filters of each group.

## Consequences

**Positive**

- The author states in the policy which platform a check filter belongs to.
  Nothing is inferred from the MQL.
- Content without the field behaves exactly as today, also on old clients.
- An old cnspec ignores the field when it parses a bundle, so the same content
  works with it. It runs the filter as before.

**Negative**

- Rule 4 is not checked. A filter that names a group filter it does not imply
  can make a client that skips it resolve a check that a client that runs it
  would resolve too, or the other way round.
- A uid that is renamed in a group, while a check filter still names the old
  uid, silently makes the check filter depend on every group filter again.

**Follow-up**

- A lint rule: `depends_on` must name a filter of the group, and the filter
  should start with the condition of a named filter (rule 4).
- Content: groups whose checks are for several platforms get one filter per
  platform with a uid, and their check filters name it.

## Alternatives considered

- **The server or the compiler splits each filter.** The first part of a
  filter (`asset.platform == "terraform-hcl" && ...`) would become a gate
  automatically. Rejected: the dependency would be inferred from the MQL text,
  not stated in the policy.
- **Statements on separate lines as the gate.** A filter would put the
  platform condition on its own line. Rejected: the runtime runs every
  statement of a query, also after a false one, while `&&` stops after a false
  left side. Separate lines would make the filters slower for every client
  that has the provider.
- **Only a group filter with `||`.** A group filter that lists every platform
  of its checks makes the group match, but every check filter still depends
  on that one filter, so the problem stays.

## References

- ADR 0021: asset filters that depend on their group's filters
- ADR 0022: providers of execution queries
- `policy/filter_dependencies.go`: `AssetFilterDependencies`
