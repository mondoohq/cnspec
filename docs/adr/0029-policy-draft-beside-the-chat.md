# 0029. The policy draft is shown beside the chat, and saved complete

- **Status:** Proposed
- **Date:** 2026-12-30
- **Deciders:** @chris-rock
- **Consulted / Informed:** cnspec launcher owners, policy owners

It changes point 4 of [0026](0026-agent-drafts-policy-checks.md) and point 5 of
[0027](0027-policy-from-a-requirements-file.md): how the user is asked to save.
It answers the open question of 0027 about shipped checks.

## Context

With 0026 the question to save shows every check in full, in the chat. A run
with 50 made-up Linux requirements and a real model led to 30 new checks in one
question of 351 lines. Text of that length is scrolled through, not read, and it
pushes the conversation off the screen.

In the same run 12 requirements were covered by shipped checks. The saved policy
did not have them, so it did not cover the list by itself.

A bundle cannot refer to a single check of another policy. It can only depend
on the whole policy. This was tested.

Each draft was linted alone. Whether the whole file still passes, with what it
had before, was not shown.

## Decision

1. **The draft is a file.** After each check, cnspec makes the whole policy as
   Save would write it: what the file has, the new checks, and copies of the
   shipped checks that cover a requirement.
2. **The chat has its summary, in one card** that changes in place: how many
   checks are new, copied and in the file already, how the new ones did on the
   target, and the lint result. A check that is tried shows its title and
   result, not its MQL.
3. **The details pane has the file**, as YAML with colors, MQL included. It
   follows the agent's work until the user moves in it. In a file that exists,
   added lines have a `+`. The pane opens by itself once, and only beside the
   chat, from 120 columns on. It never takes the focus. On a narrower screen the
   user opens it, from the card or with `v` in the question. It is a view: the
   user changes the policy by asking the agent, or later in an editor.
4. **The whole policy is linted** with the rules of `cnspec policy lint`. A
   problem that the file did not have before is shown. An error blocks saving,
   and `save_policy` returns it to the agent. The file's own problems are
   counted and block nothing.
5. **One short question.** It has the summary and names what needs attention:
   lint warnings, checks that run commands, checks without a result, and
   comments in the file that the formatter does not keep. The policy is beside
   it.
6. **"Not now" keeps the draft.** A check leaves it when it is saved, replaced
   by one with the same title, or dropped. The agent drops with
   `save_policy(drop)`.
7. **What is shown is what is written, byte for byte.** While the question is
   open the view does not change. When the file on disk changed since, nothing
   is written, and the draft is made again.
8. **A shipped check is copied complete**: MQL, properties, variants, texts and
   tags. It goes into a group of its own with the filters of the group it is
   from, so it runs on the same assets. The tag `mondoo.com/copied-from` has the
   policy, uid and version, and `mondoo.com/requirements` the rows. The coverage
   file names both checks.
9. **The user's severity decides.** When the list has one, the copy gets it as
   its impact: the agent translates the user's words or numbers, as it does for
   new checks. A check for several requirements gets the highest of theirs. A
   check that is in the file already keeps the impact it has there, since the
   file's owner may have set it.
10. **A shipped check that asks for more than the requirement is not used.** Many
   shipped checks want a setting written out, also where the default is safe.
   Copied for a requirement about what the system does, such a check fails a
   system that meets it. The agent reads the check's MQL and writes its
   own in that case. This is an instruction to the model; cnspec cannot test it.

## Security implications

0026 counted Save only after the end of the text had been on screen, and asked
about each untried check by itself. This is given up. On a narrow screen a user
can save without having opened the policy, and a weak check is easier to miss
there. In return the question names the checks that nobody saw work and the ones
that run commands, which were lines among hundreds before. The safe button has
the focus, as before.

The agent still cannot write. It gives titles and uids; copies come from the
policies cnspec has loaded, not from the model.

The view removes control characters, as the file's text may come from others.

A copy does not get later fixes of the shipped check. The tag tells which
version it is, and nothing compares it yet.

## Performance implications

Making and linting the file takes 0.15 s with 30 checks (359 lines) and 0.8 s
for the shipped Linux policy (122 checks, 24,439 lines), measured on Linux,
amd64. It runs beside the interface, one at a time; checks that arrive meanwhile
share the next run. Drawing the screen takes 1 ms and 10 ms.

The agent is told not to repeat MQL that the user sees, which saves output.
The tool list stays within 11,000 bytes.

## Consequences

### Positive

- The saved policy covers the list by itself, and a scan needs one file.
- The user sees the policy grow, and the conversation stays readable.
- A problem that only shows in the whole file is found before it is saved.

### Negative

- Copies make the file long: the texts of a shipped check often have more lines
  than ten new checks.
- Copied checks keep the license of the shipped policies. A team that passes its
  policy on has to observe it.
- With the shipped policy active too, a copied check is reported twice.

### Follow-up

- Tell when a copied check has a newer version.
- Editing in the pane.

## Alternatives considered

### Option A - Depend on the shipped policies

The file stays small and gets fixes. It also brings in every other check of the
policy, so the result no longer answers "do we meet our list".

### Option B - Copy only MQL and title

The file is shorter. The remediation and audit texts, which people need when a
check fails, would be lost.

### Option C - An editor in the pane

The user could correct a check at once. The draft would then have two authors:
the agent's next change would have to be merged with the user's, and each edit
compiled and tried again. Asking the agent does the same without that.

### Option D - Write the file as a draft from the start

Any editor could show it. It writes to the user's disk before they agreed.

## References

- [0018](0018-launcher-results-in-the-details-pane.md): the details pane
- `internal/bundle/append_check.go`, `internal/bundle/copy_check.go`,
  `cli/launcher/ui/policydraft.go`, `cli/launcher/ui/drafts.go`
