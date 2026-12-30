# content/AGENTS.md

Authoring rules for the `*.mql.yaml` policies in this directory. Loads automatically when working under `content/`. Terse on purpose.

## Bundle structure

```yaml
policies:
  - uid: example-policy
    name: Example Policy
    version: 1.0.0
    summary: Secure the example service configuration and access controls
    groups:
      - title: Security Checks
        filters: asset.family.contains("linux")
        checks:
          - uid: example-check
            title: Example Check
            impact: 80
            mql: |
              users.where(name == "root").list {
                shell != "/bin/bash"
              }
```

The parts you can't infer from reading a policy file:

- **`checks:` score, `queries:` don't.** A `queries:` entry collects data. It never passes or fails.
- **`filters:` is asset selection, not logic.** A filter picks *which assets a check applies to* (`asset.platform == "aws"`). Predicates (`field != empty`, `flag == true`, a threshold) belong in `mql:`. Lifting a predicate into `filters:` doesn't make the check stricter, it drops the failing assets from scoring, so the policy reports compliant on assets it never evaluated.
- **Multi-line `filters:` join with an explicit `&&`.** Multi-line `mql:` uses newline-as-AND. One exception, and it's a trap: a filter compiles as a single MQL snippet, so its lines also join with newline-as-AND. When a later line is itself an `||` chain (`platform == "terraform-hcl"` on one line, `resources.contains(a) || resources.contains(b)` on the next), adding the `&&` regroups it, because `&&` binds tighter: `platform && a || b` means `(platform && a) || b`, which matches any platform. Put the chain in parentheses: `platform && (a || b)`.
- **A list of filters is an OR, not an AND.** `filters:` written as `- mql: a` / `- mql: b` applies the check when *either* item matches: the resolver takes the first hit (`policy.Filters.Supports`). It reads like "this asset type, and this condition", which is exactly how it gets misused, and then the broad item matches alone and the narrowing one never takes effect. Write an AND as one expression with a trailing `&&`, and a real OR with an explicit `||`. `content/validation/filters` rejects the list form outright.
- **A group filter reads only the asset. Each check under it carries the resource condition, together with the asset condition.** A group `filters:` uses only `asset.*` (`asset.platform`, `asset.family`, `asset.kind`). A group filter has no filter in front of it, so a client that runs the asset filters level by level runs it on every asset, and it installs every provider that the filter reads: a group filter with `gcp.project.gkeService...` makes a scan of a macOS host install the gcp provider. The filter of a check runs only after a filter of its group matched. So a condition on a resource goes on each check, query or variant of the group, in one `&&` expression with the asset condition first:

  ```yaml
  groups:
    - title: GKE Autopilot
      filters: asset.platform == "gcp-gke-cluster"
      checks:
        - uid: my-check
  queries:
    - uid: my-check
      filters: asset.platform == "gcp-gke-cluster" && gcp.project.gkeService.cluster.autopilotEnabled == true
  ```

  Keep the asset condition in the check filter: the filter then says by itself which assets it is for. Write it with `&&`, not on separate lines: `&&` stops after a false left side, and separate lines all run. Put a resource condition that has `||` at its top level in parentheses: `asset.platform == "x" && (a || b)`.
- **A check that can only read its data as root runs only in a root scan.** Some sources are closed to other users: `/etc/sudoers`, a 0600 config file, `systemsetup`, `profiles`. In a non-root scan the check can't reach a verdict and scores `error`. Filter it with `os.base.elevated == true`, after the asset condition, so a non-root scan skips it instead. Don't filter on the file existing: it exists, it just isn't readable.
- **A check's `mql:` can hold several top-level statements.** Each is scored as its own datapoint and the check passes only if all of them pass. It is *not* "last expression wins". Use it when you want each assertion to surface separately in scan output; collapse to one `&&`-joined expression if you want a single datapoint.
- **`summary:` is required, 130 chars max.** See below.
- **`version:` follows semver, judged by what the change does to the policy.** One PR gets one bump, at the highest level that applies:

  | Change | Bump | Example |
  |---|---|---|
  | Bug fix or minor improvement: query logic, prose, refs, remediation, compliance tags | PATCH | `1.4.2` → `1.4.3` |
  | New check, or new variants on existing checks | MINOR | `1.4.2` → `1.5.0` |
  | A new policy | MINOR | starts at `1.0.0`, matching the template above |
  | Breaking change, such as a removed or renamed check UID, or significant new additions | MAJOR | `1.4.2` → `2.0.0` |

  A PR that adds checks and also fixes existing ones is a MINOR bump, not a PATCH.
- **Every policy names its console icon with `mondoo.com/icon`** (ADR 0042), next to `mondoo.com/category` and `mondoo.com/platform`. The value is a Mondoo GraphQL API icon key (an `iconKey` value) written in lowercase kebab-case, such as `aws`, `postgresql`, `hetzner`, `traefik` (`PALO_ALTO_NETWORKS` becomes `palo-alto-networks`). Every `ICON_IDS` enum value is an icon key, and newer marks exist only as icon keys. Use a key that exists; do not derive one from a product name or an SVG file. Name the product's mark where there is one and the vendor's otherwise. Use `policy` when neither has one, and for a policy that covers no single product. The key goes on the policy only; a variant's mark is `mondoo.com/filter-icon`. `content/validation/icons` rejects a policy without the tag and the key anywhere below the policy.

## Formatting requirements

- **`summary:`** is required on every policy, 130 chars or fewer. It's the one-liner shown in policy listings and the marketplace. Verb-first (`Secure`, `Enforce`, `Validate`, `Detect`, `Harden`) plus the concrete scope, matching existing policies.
- **No `—`, `–`, or `--` anywhere in policy prose.** Not in `summary`, `desc`, `audit`, or `remediation`. Same for parenthetical asides: don't bolt a clarification onto a sentence with `(...)`. Restructure the sentence or drop the aside. Don't trade one for the other.
- **`desc` and `remediation` must be valid Markdown** (they render in the UI): headings, lists, code blocks, links.
- **Write about the check, not the bundle.** Policy prose sits next to a single finding, so it must not name variant UIDs or the `variants:` mechanism. Say "the Terraform version of this check", never "the `-terraform-hcl` variant". Don't reference "this policy", the MQL query, or Mondoo tooling.
- **Containers aren't patched.** Images get rebuilt and redeployed. Container remediation says that, rather than describing an in-place package upgrade that the next deploy wipes.
- **Call out every git branch name a snippet hardcodes.** Repositories do not all use `main`, and a pasted snippet that names it protects, audits, or deploys the wrong branch, often without an error: a Terraform branch-protection rule applied with the wrong `pattern` protects a branch nobody merges to, and a `production_branch` value moves production deploys. Any `audit:` or `remediation:` block whose code names `main` or `master` as a branch says so in prose outside the fence, as "Replace `main` with the name of your default branch." or "Set `pattern` to the name of your default branch." This applies to every method, Terraform included, not only the CLI.
- **No inline linter suppressions in remediation snippets.** A shipped snippet is example code someone will paste. If shellcheck, cfn-lint, or PSScriptAnalyzer flags it, fix the snippet or add the rule to the validator's exclude list. Never `# shellcheck disable=...` inside the fence.
- **Spelling exceptions go in `typos.toml`** under `[default.extend-words]`, which is case-insensitive, so one lowercase entry covers every casing. There is no `expect.txt`. If the flagged word is a deliberate misspelling in an example, reword the example instead of allowlisting it.
- **`title` must match what the `mql` asserts and what `desc` explains.** "Ensure X is enabled" means the query asserts X is enabled. Titles drift: a title about encryption at rest paired with a query inspecting TLS is the classic case.
- **Every check's `docs:` needs all three of `desc:`, `audit:`, `remediation:`.** None optional. `desc` = what and why, `audit` = how to verify by hand, `remediation` = how to fix.
- **`audit:` uses the vendor's own tooling**, the cloud console or vendor CLI (`aws`, `az`, `gcloud`, `oci`, `doctl`, `kubectl`, `gh`, ...). Never `cnspec`, `mql`, or the Mondoo console. Prefer the CLI; fall back to console click-through where no CLI exists. The point is to let an auditor reproduce the finding without trusting Mondoo's output.
- **`remediation:` covers every method the platform supports**, not one or two. Use `- id: <method>` entries:
  - **AWS**: `console`, `cli`, `terraform`, `cloudformation`
  - **Azure**: `portal`, `cli`, `terraform`, `bicep` (Azure's web UI is called the portal, so `portal`, not `console`)
  - **GCP / OCI / DigitalOcean / Cloudflare / Hetzner / other clouds**: `console`, `cli`, `terraform`
  - **Windows / macOS**: `gui`, `cli`, `ansible`, `script` (PowerShell on Windows, bash on macOS). Plus `chef` in `mondoo-windows-security`.
  - **Linux / FreeBSD**: `cli`, `script` (bash or sh), `ansible`. Plus `chef` in `mondoo-linux-security` and `mondoo-freebsd-security`.
  - **Kubernetes**: `kubectl`, `manifest` (YAML), and `helm` where applicable
  - **Microsoft 365** (`mondoo-m365-security`): `console`, `powershell`, and `terraform` where a real resource exists.
    - `console` is the relevant Microsoft admin center (Entra, Microsoft 365, Defender, Exchange, SharePoint, Intune). Always applies.
    - `powershell` is Microsoft Graph PowerShell for Entra/identity, Exchange Online PowerShell for Exchange, SharePoint Online Management Shell for SharePoint. Always applies, except DNS-record controls (SPF), which use `cli` (`az network dns ...`).
    - `terraform` only where the `azuread` provider (or a DNS provider such as `azurerm` for DNS records) has a genuine resource. Conditional Access (`azuread_conditional_access_policy`) and role assignments (`azuread_directory_role_assignment`) qualify. Exchange Online, SharePoint Online, Intune device config, the tenant authorization policy, the security-defaults toggle, and per-domain password validity have none: use a `# No Terraform remediation:` comment, never a `null_resource` + `local-exec` shell-out or an `azapi` block faking one.

  A `chef` entry is a Chef Infra recipe, matching the ones in the two Chef Infra policies. Add one wherever Chef Infra Client runs on the asset and the fix changes state on that host. Prefer a purpose-built resource over a shell-out: `registry_key`, `windows_security_policy`, `windows_audit_policy`, and `windows_user_privilege` cover most of the Windows policy; `sysctl`, `kernel_module`, `systemd_unit`, `user_ulimit`, and `sudo` cover most of the Linux one. On FreeBSD the `sysctl` resource writes `/etc/sysctl.d`, which the base system doesn't read, so kernel parameters go in `/etc/sysctl.conf`; the `service` provider there edits `/etc/rc.conf` directly, so `action :disable` is the `sysrc` equivalent for a service enabled in `/etc/rc.conf`. It reads only that file, so a service enabled by default in `/etc/defaults/rc.conf`, such as `savecore`, reports as already disabled and is left running; set those with `sysrc <name>_enable=NO` in an `execute` resource.

  Omit a method only when it genuinely doesn't apply, with a YAML comment above the check saying why.
- **Verify CLI commands in remediation with the validator** before committing (see Validation).

## Impact scoring

`impact:` drives prioritization in scan output and dashboards. The rows are **bands**, not single values. Pick the band that matches the risk, then any value inside it (`75` is a fine 70-79).

| Impact | When to use |
|--------|-------------|
| 90-100 | Direct path to data loss, account compromise, or full takeover. Public exposure of customer data, unauthenticated admin endpoints, plaintext secrets in shared storage, disabled audit logging on production. |
| 80-89 | High-confidence misconfiguration with a realistic exploit chain. Encryption disabled on sensitive resources, overly permissive IAM, network-wide ingress on management ports, missing MFA on privileged identities. |
| 70-79 | Hardening that meaningfully reduces blast radius. CMK instead of vendor-managed keys, private endpoints over public, log retention/aggregation, disabling remote management shells left reachable by vendor defaults. |
| 60-69 | Recommended hardening, moderate risk reduction. Tag/label hygiene that gates other controls, non-default versions of managed services, password complexity above vendor defaults. |
| 30-59 | Best practices and informational. Defense in depth that rarely changes outcomes alone: resource labeling, optional telemetry, naming conventions. |

Anchor to a sibling check in the same policy where you can. Adding an encryption-at-rest check next to five others at `impact: 70`? Use 70 unless you can say why this one differs, and cite the sibling UID in the PR description.

## Lifecycle checks

A check that asks whether a runtime, engine, or product release still receives security fixes carries a version table, and every such table goes stale. Write it so it goes stale in the direction someone notices.

- **Allowlist the supported versions, each with its end-of-life date.** One clause per version, joined with `||`, and a version with no announced end of life gets a clause without a date:

  ```
  vercel.project.nodeVersion == "20.x" && time.now < parse.date("2026-04-30") ||
    vercel.project.nodeVersion == "22.x" && time.now < parse.date("2027-04-30") ||
    vercel.project.nodeVersion == "24.x" && time.now < parse.date("2028-04-30")
  ```

  The check starts failing on the published date without anyone editing it, and a version missing from the table fails. A new release then shows up as a false failure that gets reported and fixed, not as a pass nobody questions.
- **Never a denylist or a floor.** `["14.x", "16.x"].contains(v) == false` and `/^1\.(3[4-9]|[4-9][0-9])\./` both keep passing a version from the day it reaches end of life until someone edits the query, which is exactly when the check should start firing. A bare allowlist has the same gap, so every entry that has a date carries it.
- **Read the date from the asset when the provider exposes one.** `asset.eol.date` covers operating systems. Before hardcoding a table, check the provider schema for an end-of-life or end-of-support field, and when the vendor API returns one that mql does not expose yet, file that against mql rather than hardcoding around it for good.
- **Take the earlier of the upstream date and the operator's date.** A managed service publishes its own dates and they can run past upstream: DigitalOcean keeps MySQL 8.0 clusters running into late 2026, after Oracle has stopped shipping fixes for it. Put the source pages in `refs:` and in a comment above the variants, with the date the table was last checked against them.
- **Keep the table in the query, not in props.** Props look like the place for it, but a map prop can't be indexed from inside a block, which every Terraform variant is (`cannot find field or resource 'arguments' in block`), and a prop per version is not something a user tunes. When a check has several variants, each carries the same clauses, so edit them together.
- **Prose names the source, not the list.** `desc:` and `audit:` say the check compares against the vendor's published end-of-life dates and link them. Which versions are end of life, or when the next one expires, is a second table in prose that nothing updates. Remediation may name a target version.
- **Fixtures:** the pass fixture uses the newest version in the table, so it stays passing longest; the fail fixture uses a version whose date has passed. A fixture on a version absent from the table proves the check fails closed.

## UID and naming

Pattern: `mondoo-<provider>-security-<resource>-<rule>`

- `<provider>` is the policy's cloud or platform: `aws`, `azure`, `gcp`, `oci`, `digitalocean`, `hetzner`, `linux`, `windows`, `macos`, `kubernetes`, `github`, `gitlab`, ...
- `<resource>` is the service or object: `eks-cluster`, `s3-bucket`, `cloud-sql-mysql`, `network-security-group`. Use the vendor's naming, don't invent terminology.
- `<rule>` describes the assertion in active voice: `cmks-in-kms`, `private-controlplane`, `logging-enabled`, `restrict-public-access`. Short and concrete, no `-misconfigured` or `-check` suffixes.

Variant suffixes (parent UID + suffix, see Terraform variants below):

- `-<cloud>` for the runtime variant (`-aws`, `-azure`, `-gcp`), matching the parent's cloud
- `-terraform-hcl` / `-terraform-plan` / `-terraform-state`
- `-cloudformation` / `-bicep` for AWS / Azure where applicable

The parent carries `title`, `impact`, `tags`, and `docs:`. Variants carry the platform-specific `mql:` plus a `mondoo.com/filter-title` and `mondoo.com/filter-icon` tag pair. Don't repeat compliance tags on variants.

Before adding a UID, grep for an existing check on the same control objective: `grep -i "<resource>-<rule>" content/mondoo-<provider>-security.mql.yaml`. Duplicates fragment compliance mappings and confuse scan output.

## `docs:` body structure

Match the existing shape so new checks are indistinguishable from their neighbours.

**`desc:`** is what the check verifies, then why it matters.

```markdown
This check verifies that <capability> is <required state>.

<What that capability is and what it does, a sentence or two.> <Where the reader administers it, and the value the check requires.>

**Why this matters**

<What an attacker concretely does without it, or what concretely breaks. Two to four short paragraphs.>

<When this legitimately shouldn't be applied, or what to pair it with.>
```

Four rules, in priority order.

**1. The first sentence says what is being verified.** It starts with the literal string `This check` and names the capability a reader would recognize as a security property, not the resource, the config key, or a paraphrase of the title. Someone who stops after one sentence should know what was assessed.

**2. The capability leads; the setting is how it's measured.** The setting is the instrument, never the subject:

```markdown
This check verifies that Address Space Layout Randomization is fully enabled.

ASLR places a program's stack, heap, shared libraries, and executable at different memory addresses every time it runs, so an attacker cannot know in advance where anything is. The check reads the kernel parameter `kernel.randomize_va_space`, which must be `2`. A value of `1` randomizes everything except the `brk` heap, and `0` turns randomization off entirely.
```

Not "This check verifies that `kernel.randomize_va_space` is set to 2", which says what the scanner did rather than what's true about the system.

**3. Name the setting where the reader administers it, not where the scanner reads it.** On an OS these are the same: `kernel.randomize_va_space` *is* the sysctl, `/etc/ssh/sshd_config` *is* the file. On SaaS, cloud, and API-driven policies they diverge, and naming the MQL accessor is useless to the reader:

| Wrong | Right |
|---|---|
| the organization's `twoFactorRequirementEnabled` setting | GitHub calls this **Require two-factor authentication for everyone in your organization**, under Organization Settings, Authentication security |
| `github.organization.defaultRepositoryPermission` must be `read` | GitHub calls this **Base permissions**, under Organization Settings, Member privileges. It offers None, Read, Write, and Admin |
| the response header names from a GET request | the server must send `X-Content-Type-Options: nosniff` |

Backticks are still right for anything the reader types or sees: a filename, an HTTP header, a Terraform argument, a manifest field like `securityContext.readOnlyRootFilesystem`, a literal value. What never appears is the provider path the query walks.

**4. Say what an attacker does, not that risk is reduced.** "Reduces the attack surface", "improves the security posture", and "adheres to the principle of least functionality" are true of every check in the repo, so they tell the reader nothing. Name the mechanism, and name a real technique or advisory where you're confident it's accurate.

Also: don't close with a paragraph restating the opener. Don't write "compliance with security standards may be compromised" without naming the control. Don't reference the MQL query, variant UIDs, or "this policy", because the reader sees the check in isolation.

Use exactly one `**Why this matters**` heading. Older policies carry a second `**Risk mitigation**` heading. Don't add it to new checks, and drop it when you rewrite one. Roughly 2,000 descriptions still have it and will converge as policies are revisited.

**`audit:`** is vendor-native verification steps. Use H3 headers (`### Audit via Console`, `### Audit via CLI`) when both a console and a CLI path exist. Each path is a short numbered list ending with what pass and fail look like. Never reference `cnspec`, `mql`, or the Mondoo console.

The audit command must observe what the query observes. A vendor command that reports the *effective* config contradicts a check that reads a *file*, and the auditor concludes the scanner is wrong. Worked example, `sshd -T`: `sshd.config.params`, `.ciphers`, `.macs`, and `.kexs` parse `/etc/ssh/sshd_config` and its `Include` files and never shell out. So for a directive whose OpenSSH default is already secure (`X11Forwarding`, `IgnoreRhosts`, `HostbasedAuthentication`, `PermitRootLogin`, `PermitEmptyPasswords`, `PermitUserEnvironment`, `LogLevel`), `sshd -T` prints the passing value on a host where the directive is absent and the check fails. Grep the config file instead, and say in the audit text that an absent directive fails.

**`remediation:`** is a list of `- id: <method>` entries, one per supported management surface. Each entry's `desc:` follows this shape:

```markdown
To <restate the fix in active voice> using <method>:

1. <step>
2. <step>
3. <step>

```<lang>
<example code or command>
```
```

Order the list the same way every time: `console`/`portal` -> `cli` -> `terraform` -> `cloudformation`/`bicep` for clouds; `gui` -> `cli` -> `script` -> `ansible` for OS targets. Reviewers read in that order.

## Compliance tags (`compliance/<framework>: <control-uid>`)

**Never copy compliance tags from a neighbouring check.** That check was mapped for a different control objective; reusing its tags propagates a wrong mapping and misleads auditors. Two checks that both "relate to identity" can map to different controls.

**A new check isn't done until it carries compliance tags.** A check added to a policy whose existing checks have `compliance/*` tags ships with its own verified tags, or with the user's explicit approval to skip them. Don't open a PR that adds untagged checks next to tagged siblings and note the omission in the PR body; that ships a half-finished policy. An empty `find` for the `cnspec-enterprise-policies` repo means **ask the user where the clone lives**, it does not authorize proceeding without tags.

For **each** framework the policy already tags:

1. **Read the control text.** Open `cnspec-enterprise-policies/frameworks/<framework>.mql.yaml` (`iso-27001-2022.mql.yaml`, `soc2-2017.mql.yaml`, `nist-sp-800-53-rev5.mql.yaml`, ...). Each control has a `uid`, `title`, and usually `docs.desc`. Ask the user where their clone is if you don't know. If the files aren't available, stop and say so. Don't guess.
2. **Say in one sentence what the check actually enforces.** Identity proofing? Encryption at rest? Read the MQL; don't let the title mislead you.
3. **Find the single best-matching control** by scanning control titles and descriptions. Strict fit only: MFA, password policy, and session-timeout controls are not stand-ins for identity proofing, encryption, network isolation, etc.
4. **If no control fits, tag the YAML boolean `false`**, unquoted: `compliance/soc2-2017: false`. Not `"false"`, not `false-fit`, not `n/a`, not omitting the key. The unquoted boolean is the repo convention (`grep -rho 'compliance/[a-z0-9-]*: false' content/*.mql.yaml | wc -l` counts over 5,000) and is what downstream tooling expects. A missing mapping beats a wrong one; wrong mappings surface in compliance audits and create trust debt.
5. **Cite the control you picked.** Include the control title and a short quote from its description so the user can verify.

**The `<framework>` key must match the framework's `uid:` field**, the value declared inside the framework YAML, not the file name. They differ: `frameworks/bsi-grundschutz-sys15.mql.yaml` declares `uid: bsi-sys-1-5`, so the tag is `compliance/bsi-sys-1-5`. A key matching no real framework `uid` generates a framework map with a dangling `framework_owner`, which fails bundle migration in `cnspec-enterprise-policies` with `cannot find framework owner`. The `<control-uid>` likewise has to exist under that framework's `controls:`.

### Which frameworks a check has to resolve

In practice the list is the same nearly everywhere. Fourteen frameworks are applied to essentially every tagged check in `content/`, so a new check resolves all fourteen, to a control uid or to `false`:

`bsi-sys-1-5`, `csa-cloud-controls-matrix-4`, `dora`, `hipaa`, `iso-27001-2022`, `nis-2`, `nist-csf-1`, `nist-csf-2`, `nist-sp-800-171`, `nist-sp-800-53-rev5`, `owasp-top-10-2025`, `pci-dss-4`, `soc2-2017`, `vda-isa-5`

Four more are subject-scoped and only added when the subject matter is genuinely in scope, not as part of the standard sweep: `owasp-llm-top-10-2025` and `nist-ai-100-1` (AI/LLM), `owasp-asvs-5` (appsec verification), `mitre-attack` (checks mapping to a specific adversary technique).

The list moves as frameworks are added, so confirm it rather than trusting this one:

```bash
grep -rho "compliance/[a-z0-9-]*:" content/*.mql.yaml | sort | uniq -c | sort -rn
```

The standard set appears on nearly every tagged check; subject-scoped ones on a few dozen to a few hundred. A policy missing one of the standard fourteen entirely is drift, not a decision. The fourteen currently report identical counts, so a framework whose count falls out of line with the other thirteen points at the policy that skipped it.

**The control uid is not derived from the framework key.** Several frameworks prefix their controls differently from the key you tag them under, so a constructed uid compiles and maps to nothing:

| Tag key | A real control uid under it |
|---|---|
| `compliance/pci-dss-4` | `pcidss-requirement-10-2-1` (no hyphens in `pcidss`) |
| `compliance/soc2-2017` | `soc2-control-cc6-8-1` (`-control-` infix) |
| `compliance/csa-cloud-controls-matrix-4` | `cloud-controls-matrix-4-log-08` (drops `csa-`) |
| `compliance/nist-sp-800-171` | `nist-sp-800-171--3-4-8` (**double** hyphen) |
| `compliance/hipaa` | `hipaa-security-ss164-312-b-audit-controls` |

Read the control uid out of the framework YAML. Don't construct it from the framework name.

### OWASP Top 10 parity (enforced by test)

The security policies map to OWASP Top 10:2025 (application) and, for AI/LLM assets, OWASP Top 10:2025 for LLM Applications. `content/validation/compliance/owasp_mapping_test.go` enforces a parity invariant: a check carrying `compliance/pci-dss-4:` (the marker for a framework-mapped check) must also carry `compliance/owasp-top-10-2025:`, and vice versa. A policy is fully mapped or not mapped.

So if you add a check to a policy whose siblings are framework-mapped, add its `compliance/owasp-top-10-2025:` tag in the same PR. Omit it and `main` goes red on the next run, because the new check inherits a `pci-dss-4` tag from the mapping convention without its OWASP partner. Pick the category from what the check enforces:

- `a01` broken access control (anonymous/bypass, exposure, least privilege)
- `a02` security misconfiguration (surface area, dangerous defaults)
- `a04` cryptographic failures (encryption in transit and at rest, password storage)
- `a07` authentication failures (login/identity, password policy, MFA)
- `a08` software/data integrity
- `a09` logging and monitoring failures

`a03` (supply chain) applies to build-time checks. `a05` (injection), `a06` (insecure design), and `a10` (mishandling exceptional conditions) belong to source-level SAST, not posture scanning: never map a cnspec posture check to them, and the test rejects all three. Tag `false` (unquoted) only where no framework control fits. The OWASP tag isn't optional for a mapped check.

## Terraform variants and remediation for cloud policies

Add or modify a check in a cloud policy (`mondoo-aws-security`, `mondoo-azure-security`, `mondoo-gcp-security`, `mondoo-oci-security`, `mondoo-hetzner-security`, `mondoo-digitalocean-security`, ...) and two things ship together:

1. A `variants:` block so the check runs against the live cloud runtime *and* Terraform HCL/plan/state assets.
2. A `- id: terraform` entry in `remediation:` with HCL that fixes the issue.

Don't ship one without the other.

### Variants

Up to four children:

- `<uid>-<cloud>` — runtime (`asset.platform == 'aws'`, `'azure'`, `'gcp-project'`, `'oci'`, ...)
- `<uid>-terraform-hcl` — `terraform.resources(...)` against HCL source
- `<uid>-terraform-plan` — `terraform.plan.resourceChanges` against `terraform plan` JSON
- `<uid>-terraform-state` — `terraform.state.resources` against `terraform.tfstate`

**The runtime platform name comes from the provider's catalog, not the cloud's short name.** A filter naming a platform the provider never emits compiles, lints, and passes CI. It just never matches an asset, so the check silently never runs. Check the name against `providers/<cloud>/connection/platforms.go` (or `providers/<cloud>/resources/platforms.go`) in the mql repo, or the `Platforms` array in the installed `~/.config/mondoo/providers/<cloud>/<cloud>.json`. AWS, Azure, and OCI have an account-level platform named for the cloud (`aws`, `azure`, `oci`). **GCP does not**: use `gcp-project`, `gcp-org`, `gcp-folder`, or a per-resource platform such as `gcp-storage-bucket`.

Reference patterns here:

- GCP: `mondoo-gcp-security-memorystore-iam-auth-enabled` in `mondoo-gcp-security.mql.yaml`
- HCL nested-block fanout: `mondoo-gcp-security-cloud-sql-mysql-skip-show-database-enabled-terraform-*` (database_flags)
- Plan/state list-of-objects shape: `mondoo-gcp-security-cloud-storage-bucket-retention-policy-locked-terraform-*`

### Fixtures for new IaC variants

Every `-terraform-hcl`, `-cloudformation`, and `-bicep` variant ships pass **and** fail fixtures under `content/validation/scans/fixtures/iac-variants/<policy>/<variant-uid>/{pass,fail}/<scenario>/`.

Coverage is 100% and the gate holds it there: a variant without fixtures fails CI, and there's no debt budget to grow. Where a variant asserts exactly what its own `filters:` require, no failing input exists; record that with a `fail/IMPOSSIBLE.md` marker explaining why and it counts as covered. That marker is the only sanctioned way to ship a variant without a real fail fixture.

```bash
make test/content/iac/coverage
```

### The remediation has to satisfy the check

The closed-loop suite scans each IaC variant's own remediation snippet and requires the check that recommends it to pass. Linters can't answer that: cfn-lint, tflint, and `bicep build` prove a snippet is well-formed, not that it's right. A snippet can name every property correctly and still demonstrate the exact misconfiguration the check forbids.

```bash
make test/content/iac/remediation
```

Every variant in the corpus satisfies its own remediation, so this is a flat assertion with no debt list. A snippet that stops closing its check fails here.

Two shapes cause nearly every failure. A snippet documenting only the fixing resource never triggers a check whose `filters:` select on the resource being protected, so it has to declare that resource too. And a value the HCL parser can't resolve statically (a `jsonencode` body containing a resource reference, or a policy supplied through an `aws_iam_policy_document` data source) reads as absent rather than as what it becomes at apply time.

[validation/README.md](validation/README.md) covers how the snippet is materialized and what each of the three failure modes means.

### Terraform remediation

Every parent check with Terraform variants documents the Terraform fix too. Add `- id: terraform` to `remediation:` alongside `id: console`, `id: cli`, `id: cloudformation`, `id: bicep`. The block holds a short Markdown intro and a fenced ```hcl``` example that resolves the violation.

Canonical structure: `mondoo-aws-security-eks-cluster-cmks-in-kms` in `mondoo-aws-security.mql.yaml`.

### When you can't write a variant or remediation, leave a YAML comment

So the next pass doesn't re-investigate. Common reasons:

- The runtime check reads operational telemetry (job state, latest execution status, observed traffic) with no configuration analog.
- The resource is managed only via SDK/CLI/console and has no Terraform resource (short-lived imperative API calls like Vertex AI custom jobs).
- The runtime check depends on cross-resource correlation ("every cluster has a backup plan pointing at it") that the runtime check itself doesn't implement correctly yet. Fix the runtime first.
- The runtime check inspects a field whose Terraform analog is a different feature. Don't paper over that with a vacuous variant.

`# No Terraform variants:` goes on the line before `- uid:`:

```yaml
# No Terraform variants: <one-sentence reason>. <Optional: when this could be revisited>.
- uid: mondoo-<cloud>-security-...
```

`# No Terraform remediation:` goes inside the `remediation:` list as its last line, indented level with the `- id:` entries, where an `- id: terraform` would sit:

```yaml
remediation:
  - id: console
    desc: ...
  # No Terraform remediation: <one-sentence reason>. <Optional: when this could be revisited>.
```

When neither is possible (the usual case, since no variant usually means no Terraform remediation either), include both comments. Each explains the technical limitation, not just "skip".

### Terraform variants read a different shape than the runtime check

HCL, plan, and state variants of one check are not interchangeable. The usual bug is assuming they are:

- **A default-true attribute is asserted as `!= false`, not `== true`.** An omitted attribute is `null`, and `null == true` fails, so `== true` flags every correct config that relied on the default.
- **An absent block is not neutral.** Whether a missing block means pass or fail depends on the vendor's API default for that setting, which you have to look up. Two attributes in the same block can go opposite ways.
- **In plan and state JSON, nested blocks serialize as arrays**, and an omitted optional block is `[]`, not `null`. A missing block usually means the insecure default, so guard with `!= empty &&` rather than letting the empty list pass vacuously.
- **The HCL variant is often legitimately stricter than plan/state**, because HCL sees author intent and plan/state see a resolved value. Don't "unify" variants by copying one body into another; that silently weakens the strict one.
- **Verify every attribute name against the provider's real schema** (`terraform providers schema -json`), not from memory.

## MQL traps that produce a confidently wrong verdict

Most of these don't fail lint and don't error at scan time. They return a verdict and the verdict is wrong, which is worse than a broken check because nothing signals it. Read this before writing a query.

Check the field exists first. The installed provider schema is what lint resolves against: `~/.config/mondoo/providers/<name>/<name>.resources.json`. Source of truth: `providers/<name>/resources/<name>.lr` in the [mql repo](https://github.com/mondoohq/mql). Prove the query end to end with `cnspec run <provider> -c '<mql>'` and read the verdict as `[ok]` / `[failed]`. A check asserting `x == false` prints `[ok] value: false` when it passes, so "value: false" in the output is not a failure.

### Group with parentheses only where they change the result

`&&` binds tighter than `||`, so `a || b && c` already parses as `a || (b && c)`. Parentheses override that, in assertions, in filters and inside `.where()` / `.all()`:

```coffee
asset.platform == "terraform-hcl" && (a || b)                     # both alternatives need the platform
users.where((name == "root" || name == "toor") && uid == 0)
```

Without them the first line reads `(platform && a) || b`, which matches any platform. Don't add them where precedence already says the same, and decline review suggestions that ask for them "for clarity".

Two limits:

- **There is no `!( ... )`.** `!` exists only in `!=`. Negate the comparison, or write `x.contains("y") == false`.
- **cnspec 13.x can't parse grouping parentheses.** Its compiler reports `expected operand, got token "("`. Test with a binary built from this repo.

### A guard chain is not a skipped check

The dominant shape in this directory: `||`-joined guards that exempt an asset, then the assertion as the final `&&` conjunct.

```coffee
aws.batch.jobDefinition.status != "ACTIVE" ||            # guard: not in scope
aws.batch.jobDefinition.container == null ||             # guard: nothing to check
aws.batch.jobDefinition.container.jobRole == null ||     # guard: no role attached
aws.batch.jobDefinition.container.jobRole.inlinePolicyDetails.length == 0 &&
aws.batch.jobDefinition.container.jobRole.attachedPolicies.all(...)
```

`&&` binds tighter, so that parses as `guard || guard || guard || (D && E)`, which is the intended semantics. Reviewers, human and automated, keep misreading the `D && E` tail as "E only runs when D is true, so the check is skipped and silently passes". That's wrong, and it's the most-filed false positive on this repo: short-circuiting decides what gets evaluated, never what the verdict is. In a disjunction a false conjunct makes the whole expression false, so the check fails:

| `jobRole` present | inline policies exist (`D`) | attached clean (`E`) | verdict |
|---|---|---|---|
| yes | **yes** (`D` false) | yes | **`[failed]`**, the inline policy *is* the violation |
| yes | no | no (`E` false) | `[failed]` |
| yes | no | yes | `[ok]` |
| no | - | - | `[ok]` via the guard |

No input makes the guard-chain form pass where `guard || guard || guard || (D && E)` would fail: they are the same query. Before claiming a precedence bug, build that table and name the differing row. No differing row, no bug.

Two corollaries:

- Parentheses in the wrong place do change it. `(guard || D) && E` applies `E` to the assets the guard exempts, so an asset with no role fails.
- A guard chain and a pure `&&` chain differ in what an **absent** field means, not in precedence. `role == null ||` *passes* an asset with no role; a pure `&&` chain *fails* it. That's a deliberate decision about absent data, so don't unify the two shapes.

### Don't verify a literal by eye in a rendered diff

Character-level claims about string literals (a colon count in an ARN, a missing path segment, a truncated prefix) aren't reliable from diff output, where proportional rendering and syntax highlighting distort spacing. One PR filed five findings against `arn:aws:iam::aws:policy/ReadOnlyAccess`, each proposing a different "correct" form, three retracting themselves mid-comment. The ARN was canonical throughout.

Resolve the literal against the system that owns it and quote the result:

```bash
aws iam get-policy --policy-arn arn:aws:iam::aws:policy/ReadOnlyAccess --query 'Policy.Arn' --output text
# arn:aws:iam::aws:policy/ReadOnlyAccess
```

AWS-managed policy ARNs have an empty account field, so `iam` is followed by exactly two colons. Same rule for any literal with an authoritative oracle: `cfn-lint` for CloudFormation resource types and property names, `az`/`gcloud`/`aws` for CLI grammar, the provider schema for field paths.

### Comparison against an unresolved field is asymmetric

A field the provider never populated is `null`, and null doesn't compare like a value. Against a missing map key (`m = {"a": 1}`):

| Written as | Verdict when the field is absent |
|---|---|
| `m["b"] == "x"` | **fails** |
| `m["b"] != "x"` | **passes** |
| `m["b"] != ""` | **passes**, so `!= ""` is not a non-empty test |
| `m["b"] != empty` | **fails**, this is the null-safe guard |

The trap is the second row. A check phrased in the negative (`setting != "insecure"`, `mode != "off"`) passes on every asset where the field never resolved. It should be inconclusive; it reports compliant. Assert presence first:

```coffee
setting != empty && setting != "insecure"
```

Prefer `!= empty` over `!= ""` for the same reason: `"" == empty` is true, but so is `null != ""`.

### A null operand of `&&` or `||` counts as false

Two fields that never resolved can't pass a check by themselves. With `m = {"a": 1}`:

| Written as | Verdict |
|---|---|
| `m["b"] && m["c"]` | **fails** |
| `m["b"] && true` | **fails** |
| `m["b"] \|\| false` | **fails** |
| `m["b"] \|\| true` | passes |
| `m["b"] == m["c"]` | **passes**, both are null and `null == null` is true |

cnspec 13.x differs in two rows: there `null && null` is true and `null || true` is false. Don't add a guard for those two in new content. The comparison traps above are the same in both.

### A query that only lists gives no verdict

`users.where(uid == 0)` compiles and passes lint. As the only statement of a check it's data, not an assertion, so the scan reports the check as skipped. End a check in a comparison or in `.all()`, `.any()`, `.none()`, `.one()` or `.contains()`:

```coffee
users.where(uid == 0).all(name == "root")
```

### `.all()` and `.none()` treat null and empty differently

An absent HCL or map key is `null`, not an empty list, and the two go opposite ways:

```coffee
[1,2].where(_ > 5).all(_ == 99)   # empty list  -> [ok] value: true   (vacuous pass)
m["missing"].all(_ == 1)          # null        -> [failed] actual: _
m["missing"] == empty || m["missing"].all(_ == 1)   # [ok] true      (null-safe form)
```

So `blocks.where(type == 'x').all(y)` and `values['x'].all(y)` are not equivalent rewrites: the first is vacuously true when nothing matches, the second fails outright. Don't swap them. The vacuous pass and the hard fail are both wrong answers for "the block is absent", and which one you want depends on the vendor default (see Terraform variants above).

### A dotted path that is also a resource name is not always a field read

The compiler extends the resource path greedily, so a longer resource name can win over a field of the same name on a shorter one. When it does, the query builds a bare sub-resource with no id and no fields: the owner's accessor never runs and every field reads `null`. With the asymmetry above, the check then returns a confident wrong answer instead of an error.

[mql#10349](https://github.com/mondoohq/mql/pull/10349) narrowed this on 2026-08-24, and the fix is in the mql revision this repo pins. The walk now stops at the owner, giving the field read the author meant, but only when **all four** of these hold:

- the longer resource is `private`, **and**
- the owner declares a field of that name, **and**
- that field is not an implicit resource, which is the singular accessor `lr` generates for every `x.y` resource, **and**
- the field's type is exactly that resource

Miss any one and the greedy walk still wins.

**Being a resource name settles nothing on its own.** Two schema reads decide it, and neither needs a cloud account:

```bash
# 1. is the longer resource private?
cnspec providers resources aws aws.emr.cluster.encryptionConfiguration --json   # "private": true
# 2. does the owner declare a field of that name, with exactly that type?
cnspec providers resources aws aws.emr.cluster --json                           # encryptionConfiguration, type aws.emr.cluster.encryptionConfiguration
```

Implicit accessors are not listed in a resource's field list, so "the owner declares a field of that name" in the second command already excludes them.

The four examples this section used to carry satisfy every condition and compile as field reads today: `azure.subscription.aksService.cluster.autoUpgradeProfile.*`, `gcp.project.gkeService.cluster.networkPolicy.*`, `aws.emr.cluster.encryptionConfiguration.*`, and `cloudflare.zone.settings.*`. Don't file against them. #3450 was filed against four GKE checks on a schema read alone and none of the four was broken.

**What still bites is the type mismatch**: the owner carries a field of that name with a *different* type, the redirect is declined, and the resource wins. Around a dozen paths in the released provider schemas are in this shape today. A sample:

| Path | Owner's field of that name | What you see |
|---|---|---|
| `gitlab.user.email` | `string` | compiles to the resource, silently |
| `azure.subscription.sqlService.server.failoverGroup.readWriteEndpoint` | `dict`, deprecated for the typed `readWriteListener` | compiles to the resource, silently |
| `azure.subscription.cacheService.redisInstance.redisConfiguration` | `dict` | compiles to the resource, silently |
| `ms365.exchangeonline.mailbox` | `[]dict` | compiles to the resource, silently |
| `arista.eos.portSecurity` | `[]arista.eos.portSecurity` | the resource wins; a list operation on it then fails to compile |
| `hetzner.server.privateNet` | `[]hetzner.server.privateNet` | the same |

A list-typed field at least fails loudly once a list operation is applied to it, with `failed to compile $whereNot: resource '<path>' is not a list type`. A `dict` or scalar field never does: the path compiles, it runs, and it answers with nulls.

Fix it by reaching the name from inside a block or list operation bound to the owner, where it resolves as a field and never as a resource path. Where the provider also exposes the value under a name that is not a resource, prefer that name: the typed replacements for deprecated dicts are usually shaped exactly this way, and `readWriteListener` sidesteps the collision that `readWriteEndpoint` walks into.

```coffee
azure.subscription.sqlService.servers.all(
  failoverGroups.all( readWriteListener.failoverPolicy == "Automatic" )
)
```

Starting the query at the private sub-resource is not a fix, however the value is named: `azure.subscription.sqlService.server.failoverGroup.readWriteListener.failoverPolicy` compiles, but its first chunk is still a bare `...server.failoverGroup` that no accessor ever filled.

Two things that will mislead you while checking this. A released `cnspec` 13.x binary still carries the old greedy compiler, because mql#10349 shipped on the v14 line and is not in mql v13.38.1, so a local `cnspec run <provider> --ast -c '<query>'` can disagree with what CI compiles. And `cnspec providers resources <provider> --json` lists only public resources, so a private sub-resource is absent from it; name the resource explicitly, as above, to see it.

Cloudflare adds a second, unrelated failure mode: a 401/403 degrades to an empty list rather than an error, so an unauthorized scan passes vacuously.

### Smaller ones that still flip a verdict

- **`files.find` regex matches the whole path**, not the basename. A pattern without a leading `.*` matches nothing, and the `.all()` around it then passes vacuously. There are 17 `files.find` regex usages in `content/` today; check yours against a real path.
- **Flatten with `.flat`, not `.flatten`**, and guard the nested key first.
- **`map[string][]string` is filtered, never indexed.** Use `keys` / `values` / `where(key ...)` / `flat`. Indexing a missing key returns `null`, which collides with a legitimately empty list.
- **`terraform.resources()` takes a positional type argument**: `terraform.resources("aws_s3_bucket")`. The named form doesn't compile.
- **Convert a string with `int(...)`, not `parse.int`**, which doesn't compile. `int("22") == 22` passes. A string that isn't one number, such as the port range `"80-90"`, is an error, so match those with an anchored regex.
- **GCP dict fields omit defaults.** `protoToDict` drops `false`, `0`, and `""` and camelCases keys, so assert presence rather than `== false`.
- **`.one()` means exactly one** and is almost never what a presence check wants. `files.one(name.in(["dependabot.yaml", "dependabot.yml"]))` fails a repo holding both. Use `.any()` for "at least one exists"; reserve `.one()` for genuine uniqueness.
- **`.any()` fails on an empty list**, which is usually the verdict you want. It's the right operation for "something must exist", precisely because `.all()` and `.none()` pass vacuously there. Verified: `[1,2,3].where(_ > 99).any(_ > 0)` fails, while the same filter with `.all()` returns `[ok] value: true`.

## Usage checks: unknown is never a pass

A usage check asks whether something granted is used: an admin role, a granted service, a key, a token, an OAuth grant. Its verdict depends on a last-used timestamp from a usage source the account may not have switched on, such as IAM Access Analyzer unused access, the GCP Recommender API, Entra sign-in reports, or a GitHub Enterprise Cloud plan. Written the obvious way, such a check passes on an account whose source is off: `aws.iam.accessAnalyzer.findings.none(type == /^Unused/)` is `[ok]` on an account with no unused-access analyzer, because the list is empty.

A usage check is any check whose uid carries `-security-usage-` after the provider, `mondoo-<provider>-security-usage-<resource>-<rule>`. Every one of them follows one rule: **a check whose source is off or refused never passes.** It is expressed in three layers, strongest first.

1. **Classified error.** Where the provider field that reads the source returns an error when the source is unavailable, read that field. The check scores `error` and is counted as not assessed, neither passed nor failed. MQL has no builtin that raises an error, so only the provider can produce this outcome.
2. **Source gate statement**, until the provider field errors. The check's **first** `mql:` statement asserts that the source is on, on a line of its own. When the source is off, the check fails on that datapoint, and `desc` and the remediation say how to enable the source. The gate is a separate statement, never a `||` guard: `gate || assertion` passes on the assertion alone when the gate is false. Remove the gate in a patch release once the provider field errors instead.
3. **Null-safe last-use comparison, always.** `lastUsedAt != empty && lastUsedAt > cutoff`, never `lastUsedAt == empty || ...`, which passes every principal whose source reported nothing. A principal younger than the window is taken out of the population with `.where(createdAt < cutoff)` before the comparison, so it is reported neither as unused nor as used.

Until a source reaches layer 1, "source off" shows up as a failed check rather than as a third state. That is deliberate: it is visible and it never passes. Putting the source predicate in `filters:` instead scores the check `skip`, which every report shows like a pass.

What the readers return today when their source is off, read in the mql provider code:

| Field | Source off or refused | Never used | Layer needed |
|---|---|---|---|
| `aws.iam.accessAnalyzer.findings` | an empty list, or a list without `Unused*` findings, when no unused-access analyzer is active; a denied region is logged and contributes nothing | n/a | 2 |
| `gcp.project.recommendations` | every `ListRecommendations` error is logged and dropped, so a disabled Recommender API or a denied call yields an empty list | n/a | 2 |
| `github.organization.personalAccessTokens`, `github.organization.oauthApps` | `null` on a 403 or 404, which is what an organization outside GitHub Enterprise Cloud gets | `lastUsedAt` / `lastAccessedAt` null | 2 |
| `aws.iam.role.lastUsedAt` | the `GetRole` error | null; IAM tracks about 400 days | 3 |
| `lastAccessedServices` on `aws.iam.role`, `user`, `group`, `policy` | an error when the report job fails or does not finish within 45 seconds | a record with a null `lastAuthenticatedAt` | 3 |
| `microsoft.serviceprincipal.lastSignInDateTime` | the sign-in report's error, for example without `AuditLog.Read.All` | null | 3 |

The gate expressions for the layer 2 sources, each the first statement of the check:

```coffee
aws.iam.accessAnalyzer.analyzers.where(status == "ACTIVE" && type == /UNUSED_ACCESS$/) != empty
gcp.project.enabledServices.contains(name == "recommender.googleapis.com")
github.organization.personalAccessTokens != null
github.organization.oauthApps != null
```

The GitHub gates use `!= null`, not `!= empty`: an organization with no tokens returns an empty list, which is a real answer and must reach the assertion. The GCP gate catches a disabled API but not a denied call, which the provider also drops; say so in `desc`.

Rules for every usage check:

- **The window is a prop**, `mondoo<Provider>SecurityUsageWindowDays`, default `90`, declared on the check (on the parent when it has variants) and read by its `mql:` as `time.now - props.<prop> * time.day`. Its title says what the number means; the default is provisional and a customer can raise it.
- **`filters:` reads only `asset.platform` or `asset.runtime`.** The source gate goes in `mql:`, never in `filters:`.
- **`desc` names the source, the window and what the check reports when the source is off**, and says so when the source is paid or plan-gated.
- **The failing datapoint names the principal.** Filter the population with `.where(...)` and assert with `.all(...)`, so the scan output lists each dormant principal.
- **Remediation** in console and CLI form, and Terraform where the change is expressible. Enabling an analyzer is; deleting a dormant role is not, and says `# No Terraform remediation:`. Usage telemetry has no configuration analog, so these checks carry `# No Terraform variants:`.

`content/validation/usage` enforces the window prop, the filter shape, the null-safe comparison and the gate statement for every check whose uid contains `-security-usage-`. When a layer 2 source gains a classified error in mql, remove its gate from the checks and its entry from `silentSources` in `usage_test.go` in the same change.

## Validation and testing

[`validation/README.md`](validation/README.md) is the reference for every gate that runs against this directory: what each proves, when CI runs it, how to scope a run to a single check, what a new policy or check has to be registered with. This file owns the authoring rules; that one owns the gates.

```bash
make test/content              # lint + bundle scans + compliance mappings
make test/content/lint         # cnspec policy lint (run first, fix first)
make test/content/iac          # every IaC fixture suite, slow; scope it, see the README
make test/content/remediation  # remediation code-block linters
make test/content/commands     # remediation CLI and API validators
```

`cnspec policy lint` has to pass before committing a policy change. One policy at a time:

```bash
cnspec policy lint content/mondoo-aws-security.mql.yaml
cnspec scan local -f content/your-policy.mql.yaml
```

Three consequences of how the gates are wired, all invisible while they're wrong:

- **A skipped check is a fixture bug, not a pass.** A variant whose filter never matches anything is indistinguishable from one that passes, in every report, forever. A group filter runs before the filter of a check or variant. So a group that holds variants names each variant platform in its group filter. See [Group filters in a policy with variants](validation/README.md#group-filters-in-a-policy-with-variants).
- **A new policy is visited by nothing until it's registered.** Most validators are allowlist-driven, so an unregistered `*.mql.yaml` ships with its variants untested and its remediation unverified, every gate green. Wire it up in the same change: [Adding a policy: what to register](validation/README.md#adding-a-policy-what-to-register).
- **A stale `KNOWN_BUG.md` marker fails the build.** Fixing a check means deleting its markers in the same change.

Never hand-edit the checked-in CLI grammars and OpenAPI specs in `validation/data/`. Re-run the relevant script in `validation/upstream/dump/`.

MQL resource links, built-in functions, and the authoring guide are in the repo-root [`AGENTS.md`](../AGENTS.md), which loads alongside this file.
