# 0016. cnspec agent gives agents short rules and a guide tool

- **Status:** Proposed
- **Date:** 2026-12-06
- **Deciders:** _open_
- **Consulted / Informed:** cnspec launcher owners

## Context

`cnspec agent` answers questions through an agent: a coding agent (Claude
Code, Codex, pi, Gemini CLI) or a small local model on a model server
(ADR-0015). With the earlier instructions, small models often answered
without running a query ("no scan has been started"), wrote MQL that did
not compile, and did not offer a scan when asked to check another system.
The earlier instructions described the tools at length and sent the agent
to the Mondoo Secure Stack skills, which small models do not have.

## Decision

1. **One function, short.** `agent.Instructions` is the only prompt. It
   holds hard rules (answer live questions from a query that ran, an empty
   list means none, null means not set, never query this computer for
   another system, call scan to check something, secrets only in forms),
   ten MQL examples checked against a live host, and one line per tool. It
   stays under 3 kB. Coding agents get it with the first request; pi and
   model servers get it as the system prompt.
2. **A guide tool.** `guide` returns a topic, embedded in the binary:
   `mql` (syntax and pitfalls, from the repository's mql skill), `hosts`
   (MQL for questions on macOS, Linux and Windows) and `targets` (which
   connector and policies fit a request, distilled from the Secure Stack
   skills, with credit and a link; the skills are not copied).
3. **Examples are tested.** A test compiles every example of the prompt and
   the guides against the installed providers; it skips where there are
   none.

## Alternatives considered

- **Vendor the Secure Stack skills.** Large, and a second copy to keep in
  step; small models would not read them anyway.
- **Put everything in the prompt.** Small models read the prompt with every
  request; a long one costs time and context and buries the rules.
- **MCP resources or prompts instead of a tool.** Not every agent reads
  them; a tool works with all of them.

## Consequences

- The rules apply the same way to every agent.
- The guide is a little more for the tool list (15 tools, under 9 kB).
- New examples must compile, or the test fails on a developer machine.
