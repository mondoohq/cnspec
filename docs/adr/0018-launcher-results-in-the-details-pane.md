# 0018. cnspec agent shows a scan's results in the details pane

- **Status:** Proposed
- **Date:** 2026-12-06
- **Deciders:** _open_
- **Consulted / Informed:** cnspec launcher owners

## Context

`cnspec agent` is a chat: queries, scans and the agent's tools are steps in
one conversation, and a query's step opens a details pane beside the chat
(over it on a narrow screen). A scan's results had their own full-screen
screen instead, with a tree of assets → policies → checks, its own keys,
focus rules, splitter and footer. Going there left the conversation, and
the two places worked differently. Finding the failed checks took three
levels of navigation.

## Decision

1. **A scan's step reads like a query's.** When a scan finishes, its step
   shows a summary cnspec writes from the report: grade, failed checks by
   severity, passed, errored, policies and time, with Details ›, then the
   two worst failed checks and "… N more ›". Under it the chat always gets
   a written summary, as for a query: with an agent, cnspec hands the agent
   its summary and the agent writes one for the user; without one, cnspec
   writes a short, deterministic one (grade, failed by severity, where most
   failures are, the two or three checks to fix first). cnspec's summary
   also heads the pane.
2. **The results are the details pane.** Details ›, a tap or enter on the
   step, and every Results › (the chip's menu, /results, the session's
   scans, a finished scan's offer, ctrl+r, a finding card of the agent's
   show tool, see ADR-0019) open the
   same pane component as a query's details, with its keys, focus rules,
   splitter and layout. Its title is a breadcrumb: the target, Findings
   and, with a check open, the check ("This computer › Findings › …");
   each crumb is a link, and esc or backspace goes up one level. The pane
   lists every check in one list, worst first, under one filter row:
   Policy, State and Severity dropdowns (multi-select, with counts) and
   Export ▾ (JSON, CSV) at the right. There is no row of actions: the chat
   beside the pane scans again and asks. A text filter and a by-policy
   grouping stay on keys. A check opens with its title and meta, then its
   MQL as a code block with Copy, then the result, then the description
   and remediation. The dropdowns open over the list like the completion
   popup and never push it down, so the header stays short and more checks
   show.
3. **The results screen is removed**, with its tree, keys and splitter.
   Shared helpers (outcome and severity styles, boxes, key help, export)
   stay. The agent's findings tools are unchanged; what show asks for (tags,
   filter, open check) is where its finding card opens the pane
   (ADR-0019).
4. **A `--report` file's results stay apart.** They open in the pane, but
   are not a session scan: the agent's history does not list them, and
   there is nothing to scan again.
5. **The welcome does not return.** Once the chat has an entry, home's
   welcome block stays away; the session's scans remain reachable through
   the chip's menu and /results.

## Alternatives considered

- **Keep the results screen and link to it from the step.** Two places to
  learn, and the conversation is out of sight while reading results.
- **Show the checks inline in the chat.** A long list pushes the
  conversation away and cannot be filtered.
- **Keep the asset → policy → check tree in the pane.** Most scans have
  one asset; the Policy dropdown filters by policy without the extra
  levels.
- **Policy tags in the header and a row of actions (Scan again, Output,
  Ask).** Both cost lines above the list; the actions repeat what the chat
  next to the pane does.

## Consequences

- One component, one set of keys and one layout test for query and scan
  details; less code.
- The pane must stay usable on a phone: it covers the screen with ‹ Back
  before the crumbs, and its filter row wraps.
- Multi-asset scans show each check per asset in the one list; the text
  filter narrows by asset name.
