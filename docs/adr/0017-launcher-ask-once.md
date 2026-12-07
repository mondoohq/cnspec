# 0017. cnspec agent runs one request non-interactively, for scripting

- **Status:** Proposed
- **Date:** 2026-12-06
- **Deciders:** _open_
- **Consulted / Informed:** cnspec launcher owners

## Context

`cnspec agent` answers requests through an agent, with cnspec's tools and a
live MQL connection to This computer. Scripts need the same path without a
terminal: one request in, a machine-readable transcript out, with the same
agents, tools and connection a user gets, and nobody at the keys to approve
commands or start scans.

## Decision

1. **A hidden flag.** `cnspec agent --ask "<request>"` runs one request and
   prints the transcript as one JSON object on stdout; stderr carries logs
   only. `--with` picks the agent by id (`claude`, `codex`, `gemini`,
   `opencode`, `pi`, `ollama`, `ollama:<model>`, or `llm` for the
   `CNSPEC_LLM_*` server); the default is the UI's. `--timeout` caps the
   run (5m), `--commands deny|allow` answers the agent's queries that run
   commands (deny by default). The flags are hidden, like `agent`.
2. **The UI's code, driven headless.** `ui.Ask` runs the launcher's model
   without a screen: the same agent adapters, MCP tool server and mqlshell
   connection. It answers what the user would: a query that runs commands
   is declined (or approved with `allow`), the agent's own tool permissions
   are rejected, and a scan is never run. A scan call is recorded as an
   offer and the agent hears that the user cancelled it. `close_cnspec`
   ends the run.
3. **The transcript.** Version 1 holds the request, the agent and model,
   the answer, the time spent thinking, each cnspec tool call (input, the
   query's summary line or the error, duration), the scan offers, the
   declined commands, how the run stopped (`done`, `tool_limit`, `timeout`,
   `cancelled` or `error`) and its duration. Query results are left out; a
   script can run the MQL itself. A scan input's values are kept only for
   fields that are not secret.
4. **Exit codes.** 0 when the run finished, whatever the answer; 2 when it
   could not start (no such agent, the model server down, This computer not
   connected), with `stopped: error` and the reason in `error`.

## Alternatives considered

- **A second, simpler driver over the tools.** It would drift from what
  users get: approvals, target hints and tool wiring live in the UI.
- **Run scans too.** Slow and with side effects (uploads, sign-in); the
  offer says what the agent chose.
- **Stream events as JSON lines.** More to keep stable; one object per run
  is enough for scripts.

## Consequences

- The transcript is a contract: fields change only with a new `version`.
- `--timeout` shares its name with a provider flag; cnspec's early flag
  pass logs a warning on stderr, and the value is read correctly.
- Secrets never reach the transcript: scan forms are never opened, so
  nobody types any, and secret values an agent passes are masked.
