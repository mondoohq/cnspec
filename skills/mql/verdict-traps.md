# MQL Verdict Traps

These queries compile, most of them pass lint, and a scan returns a verdict. The verdict is wrong, or it is right and looks wrong. Read this before you write a check, and before you report a problem in one.

Two rules for a review:

- Check that the field exists and run the query before you say what it returns. See [Schema Discovery & Query Validation](SKILL.md#schema-discovery--query-validation).
- Name the input for which the query gets the verdict wrong. If there is none, it is not a bug.

`cnspec run` prints `[ok]` or `[failed]`. A check that asserts `x == false` prints `[ok] value: false` when it passes, so "value: false" is not a failure.

## Grouping and Precedence

`&&` binds tighter than `||` ([operators.go](https://github.com/mondoohq/mql/blob/main/mqlc/parser/operators.go#L11)), so `a || b && c` means `a || (b && c)`. Parentheses override that:

```mql
# Without the parentheses this would also match every debian asset, of any family
asset.family.contains("linux") && (asset.platform == "ubuntu" || asset.platform == "debian")

# They work inside list operations and in arithmetic too
users.where((name == "root" || name == "toor") && uid == 0)
(1 + 2) * 3 == 9
```

- Use parentheses only where they change the result. Don't add them, or ask for them in a review, "for clarity".
- Grouping needs cnspec 14. cnspec 13 fails with `expected operand, got token "("`. For a query that must run there, repeat the condition: `x && a || x && b`.
- There is no `!( ... )`. `!` exists only in `!=`. Write `value.contains("x") == false`.
- In a check, each line is its own statement, and all of them must pass. A later line does not replace an earlier one.
- A line that starts with `[` continues the line before it, as an index. Put the list in a variable first: `names = ["telnet", "rsh"]`.

## Guard Chains

A common shape: guards joined with `||` that exempt an asset, then the assertion as the last `&&` part.

```mql
aws.batch.jobDefinition.status != "ACTIVE" ||            # guard: not in scope
aws.batch.jobDefinition.container == null ||             # guard: nothing to check
aws.batch.jobDefinition.container.jobRole == null ||     # guard: no role attached
aws.batch.jobDefinition.container.jobRole.inlinePolicyDetails.length == 0 &&
aws.batch.jobDefinition.container.jobRole.attachedPolicies.all(...)
```

This parses as `guard || guard || guard || (D && E)`, which is what the author meant. It is often misread as "E only runs when D is true, so the check is skipped and passes". Short-circuiting decides what is evaluated, not the verdict. If `D` is false, `D && E` is false, and the check fails:

| `jobRole` present | No inline policies (`D`) | Attached policies clean (`E`) | Verdict |
|---|---|---|---|
| yes | **false** | true | **fails**, the inline policy is the violation |
| yes | true | false | fails |
| yes | true | true | passes |
| no | - | - | passes through the guard |

- Before you report a precedence bug, build this table and name the row that is wrong.
- Parentheses in the wrong place change the check. `(guard || D) && E` applies `E` to the assets that the guard exempts, so an asset with no role fails.
- A guard chain and a pure `&&` chain differ in what an absent field means. `role == null || ...` passes an asset with no role, and a pure `&&` chain fails it. That is a decision about absent data, so don't turn one into the other.

## Null, Empty and Verdicts

A field the provider could not read, or a map key that is absent, is `null`. With `m = {"a": 1}`:

| Query | Result |
|-------|--------|
| `m["b"] == "x"` | fails |
| `m["b"] != "x"` | **passes** |
| `m["b"] != ""` | **passes**, so this is no test for a value |
| `m["b"] != empty` | fails, use this one |
| `m["b"] == m["c"]` | **passes**, `null == null` is true |
| `m["b"] && m["c"]` | fails, null counts as false (cnspec 13: passes) |
| `m["b"] && true` | fails |
| `m["b"] \|\| false` | fails |
| `m["b"] \|\| true` | passes (cnspec 13: fails) |

So a check in the negative needs a presence test:

```mql
m = {"a": "on"}
m["mode"] != empty && m["mode"] != "off"
```

### List assertions on an empty list and on null

| Assertion | Empty list | Null |
|-----------|------------|------|
| `.all()`, `.none()` | **passes** | **skipped** |
| `.any()`, `.one()` | fails | **skipped** |
| `.contains()` | fails | fails |

On a null list the result is null. A scan reports a check with no other result as skipped, but `cnspec run` prints `[failed]`, so test a null case with a scan. Inside a larger expression, such as `a || list.all(...)`, the null counts as false.

`blocks.where(type == "x").all(y)` and `values["x"].all(y)` are therefore not the same check. If nothing matches, the first has an empty list and passes, and the second has null and is skipped. Don't replace one with the other.

Say which verdict you want when the list is absent:

```mql
list != empty && list.all(condition)    # absent or empty fails
list == empty || list.all(condition)    # absent or empty passes
```

`list != empty` fails for both an empty list and null. As a statement of its own it does the same as the first line:

```mql
users.where(uid == 0) != empty
users.where(uid == 0).all(name == "root")
```

### A query that only lists has no verdict

`users.where(uid == 0)` compiles and passes lint. As the only statement of a check it is data, not an assertion, and a scan reports the check as skipped. End a check in a comparison or in a list assertion.

## Dotted Paths That Are Also Resource Names

The compiler can read a dotted path as a longer resource name instead of a field. The query then builds a resource with no id, and every field on it reads `null`. With the null rules above, the check gives a wrong verdict instead of an error.

In cnspec 14 the path is read as a field when **all** of these hold ([mql#10349](https://github.com/mondoohq/mql/pull/10349)):

- the longer resource is `private`,
- the owner declares a field of that name, which is not one of the accessors that are generated for every `x.y` resource,
- and the type of that field is exactly that resource.

If one of them does not hold, the resource wins. cnspec 13 always takes the resource, so its `--ast` output can differ.

A path that is a resource name proves nothing by itself. Two schema reads decide it, and neither needs a cloud account:

```bash
# 1. Is the longer resource private?
cnspec providers resources aws aws.emr.cluster.encryptionConfiguration --json   # "private": true
# 2. Does the owner declare a field of that name, with exactly that type?
cnspec providers resources aws aws.emr.cluster --json
```

The list of a provider's resources leaves out private ones, so name the resource. Generated accessors are not in the field list of the owner.

These are field reads and correct: `aws.emr.cluster.encryptionConfiguration.*`, `azure.subscription.aksService.cluster.autoUpgradeProfile.*`, `gcp.project.gkeService.cluster.networkPolicy.*`, `cloudflare.zone.settings.*`.

In these the owner's field has another type, so the resource wins:

| Path | Owner's field of that name | Effect |
|---|---|---|
| `gitlab.user.email` | `string` | reads null, no error |
| `azure.subscription.sqlService.server.failoverGroup.readWriteEndpoint` | `dict`, deprecated for `readWriteListener` | reads null, no error |
| `azure.subscription.cacheService.redisInstance.redisConfiguration` | `dict` | reads null, no error |
| `ms365.exchangeonline.mailbox` | `[]dict` | reads null, no error |
| `arista.eos.portSecurity` | `[]arista.eos.portSecurity` | a list operation fails with `is not a list type` |
| `hetzner.server.privateNet` | `[]hetzner.server.privateNet` | a list operation fails with `is not a list type` |

To fix it, read the name inside a block or a list operation on the owner, where it is always a field. If the provider has the value under a name that is not a resource, use that name:

```mql
azure.subscription.sqlService.servers.all(
  failoverGroups.all(readWriteListener.failoverPolicy == "Automatic")
)
```

A query that starts at the private resource, such as `azure.subscription.sqlService.server.failoverGroup.readWriteListener.failoverPolicy`, compiles but reads nothing.

## More Traps

- **`files.find` matches its regex against the whole path**, not the file name. A pattern without a leading `.*` matches nothing, and `.all()` then passes.
- **`.one()` means exactly one.** For "at least one exists", use `.any()`, which also fails on an empty list. `files.one(name.in(["dependabot.yaml", "dependabot.yml"]))` fails a repository that has both.
- **Flatten with `.flat`, not `.flatten`**, and check first that the nested key is there.
- **Filter a `map[string][]string`, don't index it.** Use `keys`, `values`, `where(key ...)` or `flat`. A missing key gives `null`, which looks like an empty list.
- **Convert a string with `int(...)`.** `parse.int` does not exist. A string that is not one number, such as the port range `"80-90"`, is an error, so match those with an anchored regex.
- **`terraform.resources()` takes the type as a positional argument**: `terraform.resources("aws_s3_bucket")`. The named form does not compile.
- **GCP dict fields leave out defaults.** `false`, `0` and `""` are missing, and keys are in camelCase. Test for presence instead of `== false`.
- **Cloudflare returns an empty list on a 401 or 403**, not an error, so a scan without permission passes `.all()` and `.none()`.
