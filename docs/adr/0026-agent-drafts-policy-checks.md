# 0026. The agent drafts policy checks, the user saves them

- **Status:** Proposed
- **Date:** 2026-12-30
- **Deciders:** @chris-rock
- **Consulted / Informed:** cnspec launcher owners, policy owners

How the user is asked to save (point 4) is changed by
[0029](0029-policy-draft-beside-the-chat.md).

## Context

Writing a policy check takes knowledge of MQL, of the provider schema and of
the bundle format. Many users can state what must hold ("only root may have
uid 0"), or have a document that does, but not write the check.

A language model can write the MQL. What it writes has typical faults: it does
not compile, or it compiles and tests nothing. `users.where(uid == 0)` is an
example. It lists users, a scan reports it as skipped, and the policy around it
passes.

`cnspec agent` already runs an agent that has no tools of its own, only
cnspec's. It can search the shipped checks, read the schema, and run MQL on the
connected target under the user's rules (ADR 0025). None of its tools writes a
file.

## Decision

1. **The session's agent writes the check. cnspec judges it.** cnspec starts no
   second model and holds no prompt for one. The tool `draft_check` takes a
   title, a description, MQL, a filter and an impact.
2. **A draft is checked before the user sees it.** Its MQL and its filter must
   compile, every statement must be a yes or no, and a bundle with only this
   check in it must pass `cnspec policy lint` without a warning. A fault goes
   back to the agent as the tool's error.
3. **Then it is tried on the current target**, the filter first and the check
   only where the filter is true, as in a scan. Both are the agent's queries:
   commands wait for the user's approval, and `permissions` in mondoo.yml
   apply. The result is read as a scan scores it: pass, fail, skip or error.
   It is called "passes on this target", not "verified": one target does not
   prove a check right.
4. **The user saves, from the chat.** Drafts wait as one offer. The user opens
   it, types `/save [file]`, or says so to the agent, which then calls
   `save_policy`. All three ask the same question, and only its answer writes
   the file. It shows the full path, whether the file exists, and every check
   in full; Save counts only after the end was on screen. One question covers
   all drafts that passed or failed on the target. A draft without such a
   result has its own.
   The agent may name the file, as the user asked for it, but only one that
   ends in `.mql.yaml` in a directory that exists. The default is
   `cnspec-checks.mql.yaml` in the current directory. Checks are added, never
   replaced, and the file's comments stay. The agent hears what was saved, and
   the policy's uid.
5. **What the user reads is what is written.** The text on screen is the text
   the bundle formatter produces, without control characters.
6. **Shipped checks come first.** The agent is told to search them before it
   writes one. When no check has all the words of a request, the search returns
   the closest by BM25 and says that they are only the closest.
7. **A saved file is a policy like any other.** cnspec offers a scan with it,
   and the search and scan tools know it for the rest of the session.
8. **`--ask` saves nothing.** It lists drafts as `check_drafts`, left out when
   empty, so the transcript stays version 1.

Drafts take no properties: a limit is written into the MQL.

## Security implications

The agent reads text from the target, from policies and from documents the user
pastes. Any of it can try to steer the agent into a check that looks right and
is not, for example one that is always true. cnspec cannot tell a weak check
from a good one; the review can, so it shows the full check and saves on an
explicit answer only. One answer for many checks makes it easier to miss a weak
one. The list with results at the top, and separate questions for drafts that
did not run, limit that; they do not remove it.

The agent can propose a file that is already in use as a policy. The question
says that the file exists and shows its path after links in the directory are
resolved, and checks can only be added to it.

The tool adds no way to write a file, start a process or reach the network
without the user. A saved check later runs in every scan that uses the file,
with the rights of that scan. A check that uses `command` is asked about when
it is tried, unless its filter leaves the target out; the review then shows it
as not tried.

An existing file that is a link, or that does not parse, is left as it is.

## Performance implications

A draft costs one compile, one lint of a single-check bundle and up to two
queries. Prepared on a Linux host with the os provider, a draft took 20 ms
including its queries. The agent's tool list grows from 9.2 KB to 10.4
KB, which every session sends to its model once. The closest-match search
builds its index per call, over the bundles already in memory.

## Consequences

### Positive

- One agent, one set of permissions and one place to review, whatever agent the
  user has.
- A check that would never score is found before it is saved.

### Negative

- There is no command that fills in a bundle's missing MQL without a person,
  for example in CI.
- The rule that every statement must be a yes or no is stricter than a scan. A
  check that prints a value next to its assertion has to drop the value. Two of the
  6,492 checks in `content/` that compile with the aws, github, network, os and
  terraform providers have such a shape.
- A check for another kind of target than the connected one is saved untried.

### Follow-up

- Properties in drafts.
- Changing a check that is already in a file.
- Requirements from a file: [0027](0027-policy-from-a-requirements-file.md).

## Alternatives considered

### Option A - A command that runs an agent for each check

`cnspec policy generate` would start an agent CLI per check and read MQL from
its output. It works without a terminal. It also needs its own prompt, grounding,
retries, environment filtering and process handling for each agent CLI, all of
which the session has, and the agent it starts has that CLI's own tools, which
cnspec does not control.

### Option B - A tool that writes the file by itself

One step less for the user. A prompt injection could then change a policy that
decides what a scan reports, and nobody would have read the change.
`save_policy` asks instead, and it takes titles of drafts, not content.

### Option C - Accept a draft that lint only warns about

Lint's warnings on a check name faults such as a filter for a platform that no
provider has, or a condition that never reads the list's items. The agent can
fix them at once, so they count as errors here.

## References

- [0017](0017-launcher-ask-once.md): the `--ask` transcript
- [0025](0025-launcher-query-modes.md): what the agent's queries wait for
- `internal/checkdraft`, `internal/bundle/append_check.go`,
  `cli/launcher/agent/draft.go`, `cli/launcher/ui/drafts.go`
