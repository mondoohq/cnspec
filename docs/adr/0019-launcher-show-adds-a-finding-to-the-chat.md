# 0019. The agent's show tool adds a finding card to the chat

- **Status:** Proposed
- **Date:** 2026-12-06
- **Deciders:** _open_
- **Consulted / Informed:** cnspec launcher owners

## Context

When the agent called `show` to point the user at a check, cnspec put an
offer line in the dock ("the agent wants to show a check ›", ctrl+o). The
line said neither which check nor why, sat apart from the agent's answer,
and the next show replaced it. Users found it confusing, and agents often
told them to "tap the offer", describing cnspec's screen instead of the
finding.

## Decision

1. **show adds a step to the chat**, at that point of the conversation,
   like a query's step. For a check it is a finding card:
   "⏺ Finding ✗ HIGH <title>  <policy>", then under ⎿ the agent's reason
   and Details ›. For results without a check it is "⏺ Results <target>",
   the reason, and the scan's summary line with Details ›.
2. **The card opens the details pane, only when the user asks.** A tap on
   the card or Details ›, or the step keys (`alt+↑↓`, `enter`), open the
   pane at the check, with the filters show asked for. show never opens
   anything and never moves the focus. Each call adds a card; none
   replaces another.
3. **show requires a `reason`**: one or two sentences on why the finding
   matters to the user's question on this system. A call without one is
   refused with an error asking for it, so the model retries; cnspec never
   writes a reason itself.
4. **The tool's description and the instructions** say show puts a
   finding in the chat with the reason, and that the agent must not tell
   the user to tap or click anything or describe cnspec's screen.
5. **The "show" offer kind is removed**, with its ctrl+o hint. Offers stay
   for forms and scans. Headless `--ask` records show calls in
   `tool_calls` with their input, reason included, as before.

## Alternatives considered

- **Keep the offer and name the check in it.** Still apart from the
  answer, still one at a time, and still no why.
- **Open the pane at once.** Takes the screen and the focus from a user
  who may be typing; the agent's tools never do that.
- **Let cnspec write the reason from the check's description.** Generic;
  the point is why it matters on this system for this question, which only
  the agent knows.

## Consequences

- The conversation carries the findings the agent talked about; they stay
  reachable by scrolling and step navigation.
- The tool list grows by one required property; its descriptions were
  shortened to stay within the size small models read with every request.
- Models that skip `reason` get one error and a retry.
