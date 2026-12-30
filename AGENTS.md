# AGENTS.md

Notes for Claude Code working in this repo. Terse on purpose.

## Overview

cnspec is built on mql (`go.mondoo.com/mql`). mql gives us the MQL query engine, the provider system, and the resource framework. cnspec adds policy evaluation, scoring, compliance frameworks, and security assessments.

## Where things live

- `apps/cnspec/cmd/` — CLI entry point and commands (scan, shell, bundle, ...).
- `policy/` — policy engine: resolution, execution, scoring. Engine internals, scanning flow, and protobuf/gRPC patterns are in `policy/AGENTS.md`.
- `content/` — the shipped security policies (`*.mql.yaml`). `querypacks/` holds data-collection bundles that don't score, with their own rules in `content/querypacks/AGENTS.md`. Authoring rules: `content/AGENTS.md`. User-facing catalog: `content/README.md`.
- `content/validation/` — every test and validator that runs against those policies, plus fixtures. Reference: `content/validation/README.md`.
- `cli/` — terminal components, plus the output formats still coupled to the CLI (compact, SARIF, JUnit, JSON, CSV). `cli/reporter` also owns `PrintConfig`, the format registry, and every format's output handler.
- `reports/` — report standards, none terminal-facing. `reports/ocsf` is the OCSF schema and imports no cnspec package on purpose, so it stays extractable as `go.mondoo.com/ocsf` (`docs/adr/0005-ocsf-type-generation.md`); the cnspec mapping onto it is in `reports/ocsf/convert`, and `reports/ocsf/tofex` maps OCSF findings onto fex (it imports `reports/ocsf` and no other cnspec package). `reports/hdf` is OHDF. `reports/reportdoc` is where every format reads a check's docs and outcome.
- `internal/bundle/`, `internal/datalakes/`, `internal/lsp/` — bundle loading, storage, LSP.
- `examples/`, `test/`, `docs/`.

## Commands

### Build

```bash
make cnspec/build              # build the binary
make cnspec/install            # install to $GOBIN
make cnspec/install/dev        # install a local build that self-update won't replace
make cnspec/build/linux        # cross-compile (also /linux/arm, /windows)
```

### Codegen

Run after changing `.proto` files, policy bundle structures, or reporter configs.

```bash
make prep                # install tools (first time only)
make prep/repos          # clone/verify mql (needed for proto compilation)
make prep/repos/update   # update mql
make cnspec/generate     # regenerate proto, policy, reporter code
```

### Tests

```bash
make test                # everything
make test/go             # Go only
make test/go/plain       # with coverage
make test/lint           # linter
make benchmark/go        # benchmarks
```

### Content validation

Lives in `content/validation/`. What each check proves, when CI runs it, how to run it manually: [`content/validation/README.md`](content/validation/README.md).

```bash
make test/content        # lint + bundle scans + compliance mappings
make test/content/lint   # cnspec policy lint over content/ and content/querypacks
make test/content/iac    # IaC fixture suites (slow; run when you touch a variant)
```

Most validators are allowlist-driven: a new policy is covered only once it's registered with them. Add a `*.mql.yaml` without wiring it into the variant suites and the remediation validators and the whole bundle ships unexamined, every gate green. See [Adding a policy: what to register](content/validation/README.md#adding-a-policy-what-to-register).

### Integration tests

A real cnspec binary against real targets (container images, the local system, a kind
cluster), asserting on the structured JSON report. Behind the `integration` build tag,
so it never runs in `go test ./...`. Manual trigger only. Full reference:
[`test/integration/README.md`](test/integration/README.md).

```bash
make test/integration           # every tier (~2 min)
make test/integration/docker    # container images
make test/integration/k8s       # needs: kind create cluster --name cnspec-integration
```

`CNSPEC_BINARY=/path/to/cnspec` exercises a release artifact instead of building the
working tree — that is how a release candidate is checked before it ships.

### Scanning and linting

```bash
cnspec scan local                      # local system
cnspec scan docker image ubuntu:22.04  # docker
cnspec scan aws                        # AWS (local AWS CLI config)
cnspec scan k8s                        # Kubernetes
cnspec scan ssh user@host              # SSH

cnspec policy lint ./content                                    # all policies
cnspec policy lint ./content/mondoo-linux-security.mql.yaml     # one policy
```

## Working in this repo

### Commits and PRs

Titles are `<emoji> <scope>: <lowercase description>`. The emoji is part of the convention, not decoration. Counts over the last 200 commits on `main`: ✨ new capability or coverage (57), 🧹 cleanup/refactor/maintenance (47), 🐛 bug fix (40), 👷 CI and automation (8), 📝 docs (3). Use 🌟 instead of ✨ for a headline feature: one the monthly release announcement would list as a top-level item. Use it sparingly. Scope is the area, not the file: `validation`, `content`, `ci`, or a provider name like `aws` or `alibaba`.

**Public repo: never identify a customer.** No customer names in commit messages, PR titles or bodies, branch names, code comments or test fixtures. Never link to or cite an issue or repository that tracks a customer report, and leave out contact names, emails and hostnames from one. Describe the problem by its software, platform and symptom ("Debian hosts with ZFS installed"), not by who reported it.

### Stacked PRs

Squash-merging a base branch does not retarget the PRs stacked on it. The squash lands a new SHA on `main` and leaves the original branch commit orphaned but alive, so GitHub keeps the stacked PR pointed at a dead branch and will merge into it. The PR then reports `MERGED` with none of its work on `main`.

After a base branch merges, check every PR stacked on it:

```bash
git merge-base --is-ancestor <pr-merge-commit> origin/main && echo on-main || echo ORPHANED
```

Recover it: branch from `origin/main`, `git cherry-pick <pr-merge-commit>` (a squash commit has one parent, so it applies cleanly), confirm `git diff <pr-merge-commit> HEAD` is empty, open the replacement. Also diff the recovered tree against the merged one, since a base branch amended after its own squash merge strands those fixes too.

### Worktrees

Feature work happens in worktrees, and many branches are already checked out in one, which makes `git checkout <branch>` fail. Find the worktree with `git worktree list` and work on the branch in place with `git -C <worktree>`.

### Local mql development

A check often needs a provider field that doesn't exist yet. `make prep/repos` clones mql into `./mql`; `go.mod` has a commented `replace go.mondoo.com/mql => ../mql` for building against a sibling checkout. After changing a provider's `.lr` schema: regenerate, rebuild that provider, copy it into `~/.config/mondoo/providers/<name>/`. That installed copy, not the source, is what `cnspec policy lint` resolves against.

## Architecture decision records

ADRs live in `docs/adr/`, one numbered Markdown file per significant decision.
New ones follow the org-wide template in
[mondoohq/.github](https://github.com/mondoohq/.github/blob/main/docs/adr/adr-template.md):

```
# NNNN. Short title of the decision

- **Status:** Proposed | Accepted | Rejected | Deprecated | Superseded by ...
- **Date:** YYYY-MM-DD
- **Deciders:** @handle
- **Consulted / Informed:**

## Context
## Decision
## Security implications      <- required, never deleted
## Performance implications   <- required, never deleted
## Consequences               (Positive / Negative / Follow-up)
## Alternatives considered
## References
```

Security and Performance sections are **required**. If a decision genuinely
does not touch either, write "None — this decision does not change the threat
model" (or "no measurable impact expected") and say why. Deleting the section
is not an option.

**The log is append-only.** A superseded decision gets a new ADR that
references it; existing ADRs are not rewritten. `docs/adr/0001` through `0006`
here predate the org template and use an older `# ADR-NNNN:` heading — leave
them as they are rather than retrofitting.

Content rules: no secrets, internal hostnames, customer names, or details of an
unpatched vulnerability. ADRs are proposed and discussed in a pull request, so
the decision has a review trail.

## Writing: facts, and the reasoning behind the decision

This applies to ADRs, commit messages, pull request descriptions and code
comments alike.

**State facts, not anecdotes.** "Installing one release candidate over another
returns exit code 0 and leaves the installed ProductCode unchanged" is a fact a
reader can act on. "This bit us last week" is not. Where a number, an exit
code, a version or a measurement is available, give it; where the source is an
estimate or a reading of documentation rather than a measurement, say which.

**Describe the system, not the episode.** Records are read by people who were
not present. Write what the system does and why it is built that way, not the
story of how it came to be written. A defect is worth naming when it explains a
constraint that still holds; it is not worth narrating.

**Give the reasoning, not just the outcome.** The valuable part of a decision
record is why the alternatives were rejected, because that is the part that
cannot be recovered from the code. An option rejected for a real
reason — a cost, a constraint, a measured result — is worth more than three
options listed without one.

**Separate what was verified from what was reasoned.** "Tested on Windows 11
ARM64, both architectures" and "follows from the WiX documentation" are
different claims and should not read the same. A behaviour that has not been
observed is reported as not observed.

**Prefer the smallest correct change,** and say what it costs. Every real
decision has a downside; a record without one has not been thought through.

**This repository is public. Write for a reader outside the company.**

Everything here — commit messages, PR descriptions, ADRs, READMEs, code
comments — is world-readable and permanent. Two rules follow.

*Never reference a private repository, service, or internal system.* Not by
name, not by URL, and not by description detailed enough to identify it. That
includes its contents: its CI configuration, its secret names, its issue
numbers, the tenants or accounts it touched. A reader outside the company
cannot follow the pointer, and a reader inside does not need it in a public
artifact. cnspec and mql are public; almost everything else is not. If a piece
of internal context is genuinely load-bearing, state the technical fact it
implies and drop the source: "policy resolution reaches the production
registry" rather than naming the service that serves it.

*Do not disparage earlier work, in public or at all.* No "the old suite was
useless", no dormancy dates, no counts of what someone failed to assert. It
reads as blaming colleagues, it ages badly, and it is not the reason anyone
opens the file. Write what the new thing does and why it is built that way.
Where a contrast genuinely carries the reasoning, make it a statement about the
system rather than about the work it replaces: "exit code 0 does not imply a
useful scan, because the default risk threshold is unreachable" is a fact a
reader can act on. "The previous tests only checked the exit code" is a
complaint. The first one also happens to be the one that stays true.

## Development rules

### Dependencies

- Banned: `github.com/pkg/errors` (use `github.com/cockroachdb/errors` and `errors.Wrap`) and `github.com/mitchellh/mapstructure` (use `github.com/go-viper/mapstructure/v2`).
- Proto files referencing mql types need the mql repo present: `make prep/repos`.

### Generated code

Never hand-edit. Regenerate with `make cnspec/generate`:

- `*.pb.go` — from proto files
- `*.ranger.go` — ranger-rpc
- `*.vtproto.pb.go` — vtproto marshaling
- `*_gen.go` — `go generate`

## Reviewing PRs (bots and automated reviewers)

For automated reviewers (mondoo-code-review, Claude) commenting on PRs here. Most false positives come from guessing how MQL behaves instead of verifying it. Before claiming a query is wrong, a field is missing, or precedence is off, check the references below. Can't verify it? Ask a question ("Does `x` exist on this resource?") instead of filing a defect.

### Verify first

Resource and field existence — don't assume something is missing, check what the provider exposes:

- [Resources by Provider](https://mondoo.com/docs/mql/resources) — resources and fields, grouped by provider (aws-pack, azure-pack, gcp-pack, core-pack, ...).
- [Built-in Functions](https://mondoo.com/docs/mql/functions) — `parse.json`, `parse.date`, `regex`, list ops (`all`, `any`, `where`, `contains`, `none`, `map`).
- [llms-full.txt](https://mondoo.com/docs/llms-full.txt) — raw dump of all docs; grep it to confirm a field or function fast.
- Locally, the *installed* schema is what lint resolves against: `~/.config/mondoo/providers/<name>/<name>.resources.json`. Source of truth in code: `providers/<name>/resources/<name>.lr` in the [mql repo](https://github.com/mondoohq/mql).
- End to end: `cnspec run <provider> -c '<mql>'` (no TTY needed) or `cnspec policy lint ./content/<file>.mql.yaml`. Run the query before claiming it returns the wrong thing.

Operator precedence is fixed; see [`mqlc/parser/operators.go`](https://github.com/mondoohq/mql/blob/main/mqlc/parser/operators.go#L11). `&&` binds tighter than `||`, so `a || b && c` already parses as `a || (b && c)`. That's usually intentional. Parentheses override it: `(a || b) && c`. cnspec 13.x has no parentheses and reads null differently, so check a claim about either with a binary built from this repo (`make cnspec/build`).

### Don't flag these, they're correct MQL

All verified against the compiler and explained in full in [`content/AGENTS.md`](content/AGENTS.md). Repeated here so a reviewer that never opens that file still doesn't file the false positive.

| Pattern | Why it's not a bug |
|---|---|
| `a == 1 \|\| b > 0 && b <= 5`, unparenthesized | `&&` binds tighter than `\|\|`, so the grouping is already what the author meant. MQL accepts parentheses, but here they change nothing. Ask for them only when they change the verdict, and name the input for which they do. |
| `platform && (a \|\| b)`, called a syntax error | Parentheses group since mql v14. Only cnspec 13.x rejects them. |
| `guard \|\| guard \|\| D && E` called "skipped", "short-circuited past", or "silently passes" | This is the guard chain, the dominant shape in `content/`. Short-circuiting decides what is *evaluated*, never the *verdict*: if `D` is false, `D && E` is false, the disjunction is false, the check fails. Build the truth table and name the row where the current form passes and a parenthesized form fails. There isn't one. Most-filed false positive on this repo. |
| A literal flagged on character count from the diff (ARN colons, missing path segment) | Rendered diffs distort spacing; don't count characters in one. Resolve the literal against its oracle and quote the output (`aws iam get-policy`, `cfn-lint`, the provider schema). AWS-managed policy ARNs have an empty account field, so `arn:aws:iam::aws:policy/...` with two colons is canonical. |
| `blocks.where(type == 'x').all(y)` where `values['x'].all(y)` looks simpler | Not equivalent. `.all()` passes vacuously on an empty list and fails on `null`, and an absent key is `null`. The rewrite flips the absent-block verdict. |
| `field != empty` rather than `field != ""` | `null != ""` is true, so `!= ""` isn't a non-empty test. `!= empty` is the null-safe form. |
| A predicate in `mql:` that "could" live in `filters:` | `filters:` is asset selection. Moving a predicate there drops assets from scoring instead of failing them. |
| Several lines in one `mql:` block | Newline is an implicit AND. A later line isn't ignoring an earlier one. |
| A `-terraform-hcl` variant stricter than its `-plan`/`-state` sibling | Usually deliberate: HCL sees author intent, plan/state see resolved values. Don't unify them by copying one body into another. |
| A `compliance/*` tag unlike a neighbouring check's | Neighbours map different control objectives. Check the framework text before flagging *or* endorsing. |
| A dotted sub-resource path called a bare resource because the schema lists it as a resource | Since [mql#10349](https://github.com/mondoohq/mql/pull/10349) the walk stops at the owner when the sub-resource is `private` **and** the owner declares a non-implicit field of that name with exactly that type. `aws.emr.cluster.encryptionConfiguration.*`, `cloudflare.zone.settings.*`, `gcp.project.gkeService.cluster.networkPolicy.*` and `azure.subscription.aksService.cluster.autoUpgradeProfile.*` all compile as field reads now. Check both halves in the schema; the path being a resource name proves nothing by itself. |

### Three real bugs that are easy to miss

A negative comparison passes when the field is absent, because `null != "insecure"` is `true`:

```
m["absent"] != "insecure"                          -> [ok]
m["absent"] != empty && m["absent"] != "insecure"  -> [failed]
m["absent"] == "secure"                            -> [failed]
```

Flag `field != "insecure"` with no presence test, unless the absent value is known to be the safe default. Do *not* flag bare fields joined with `&&` or `||`: a null operand is falsy there, so `m["absent"] && m["also_absent"]` fails. cnspec 13.x passes that one form.

A statement that only lists gives no verdict. `users.where(uid == 0)` compiles, lints, and a check with nothing else in it is reported as skipped. It needs an assertion: `users.where(uid == 0).all(name == "root")`.

A dotted path that is also a resource name is not *always* a field read. The compiler extends the resource path greedily, and where the longer resource wins the query builds a bare sub-resource whose accessor never runs; every field reads `null` and the check answers confidently wrong. [mql#10349](https://github.com/mondoohq/mql/pull/10349) narrowed this: the walk now stops at the owner when the sub-resource is `private`, the owner declares a field of that name, that field is not an implicit resource, and its type is exactly that resource. Miss any one and the resource still wins. The live shape is the type mismatch, where the owner's field of that name is a `dict`, a list, or a scalar: `gitlab.user.email` reads as a string field and compiles to the resource. Confirm from the schema, not from a hunch: `cnspec providers resources <provider> <full.dotted.path> --json` for `"private"`, then the same command on the owner for a field of that name and type. Note that a released `cnspec` 13.x binary still has the old compiler, so a local `--ast` run can disagree with CI. Full treatment, the current example list, and the fix are in `content/AGENTS.md`.

## Links

- [cnspec docs](https://mondoo.com/docs/cnspec)
- [Policy authoring guide](https://mondoo.com/docs/cnspec/write-policies/write-intro)

MQL references (resource lists, functions, precedence, `llms-full.txt`) are linked in "Verify first" above.
