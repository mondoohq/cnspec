# 0020. ACP adapters for agent CLIs as an importable package

- **Status:** Proposed
- **Date:** 2026-12-07
- **Deciders:** _open_
- **Consulted / Informed:** cnspec launcher owners

## Context

`cnspec agent` talks to coding agents over the Agent Client Protocol (ACP).
Claude Code, Codex and pi have no ACP mode, so the launcher drove each one
through an in-process adapter in `cli/launcher/agent`: Claude Code's
stream-json print mode, `codex app-server` and `pi --mode rpc`. Those
adapters were written for one use: no built-in tools, cnspec's MCP server
pre-approved, nothing saved. They could not be imported, they implemented
only the five ACP methods the launcher calls, and they had one session per
adapter, no session lifetimes, no resume and no token usage.

Other programs that run coding agents need the same translation with a
different restriction: the CLI's file, search and shell tools on, but every
call asked of the ACP client first. Two copies of three protocol adapters
would drift; each CLI changes its wire format between releases.

## Decision

1. **A package, `go.mondoo.com/cnspec/acp/adapter`.** One type per CLI
   (`Claude`, `Codex`, `Pi`) implements `acp.Agent` in full: sessions keyed
   by id with their own lifetime, `session/close`, `session/list`,
   `session/resume` (unless ephemeral), cancel, and one CLI process per
   session. `New(cli, Options)` picks one.
2. **Two ways to run it.** In-process, the caller gives the adapter a
   `Client` (session updates and permission requests) with `SetClient` and
   calls its methods; `cnspec agent` does this with its session as the client.
   On a pair of streams, `Serve` runs it as an ACP agent until the client
   hangs up. `go.mondoo.com/cnspec/acp/acpconn` builds the SDK's connections
   with their input held back until the connection is stored, which removes a
   data race in acp-go-sdk v0.20.0's constructors. It is public so that a
   program on either end of ACP (an ACP client, or one that serves these
   adapters) can use the same fix; the launcher's native-agent client uses it
   too.
3. **The restriction is two options.** `Options.Tools` is `NoTools` (the
   zero value: every built-in tool off) or `GatedTools` (file, search and
   shell tools on). The MCP servers passed in `session/new` are the only ones
   the CLI loads, from a private file or a generated extension, never the
   command line where possible. Every tool call goes through
   `session/request_permission`, except the tools of those MCP servers when
   `Options.TrustMCP` says the client gates them itself. Claude Code asks
   through `--permission-prompt-tool stdio` and a `PreToolUse` hook that
   answers "ask" for every tool, since the CLI approves some shell commands
   on its own otherwise. pi asks through a generated extension whose
   `tool_call` handler waits for the adapter's answer; the adapter refuses
   a session whose pi did not load it. Codex asks before commands and file
   changes under approval policy `untrusted`.
4. **An optional agent definition** in `session/new`'s `_meta`
   (`mondoo.com/agent`): name, prompt, tool list, model, turn limit, output
   schema, skills. It only narrows. A refusal's reason can come back in the
   permission answer's `_meta` (`mondoo.com/reason`), and a turn's timings
   go out in the prompt answer's `_meta` (`mondoo.com/run`).
5. **Token usage in buckets that do not overlap**: uncached input, cache
   reads, cache writes, output including reasoning, reasoning as a subset of
   output, and a total that is the sum of the first four. Codex counts
   cached input inside its input, so the adapter takes it out.
6. **Streaming.** Text, thinking and tool calls are reported as the CLI
   streams them; the complete message the CLI repeats afterwards adds only
   what was not streamed (a tool call's input).
7. **cnspec agent uses `NoTools`, `TrustMCP`, `Ephemeral` and
   `ReplaceSystemPrompt`**, with its private directory as `TempDir`. pi gets
   the launcher's instructions as an agent definition whose prompt replaces
   pi's system prompt, as before. The launcher's adapter files are deleted.

## Security implications

The restriction a session runs under is now stated by two options instead
of being implied by each adapter's flags, and the default is the narrower
one (no built-in tools, MCP calls asked). For `cnspec agent` the result is at
least as narrow as before, and narrower in three places:

- Claude Code now also runs with the gate hook and `--permission-prompt-tool
  stdio`: a tool outside cnspec's MCP server that the CLI would offer
  despite `--tools ""` is refused by the adapter instead of by the CLI's
  `dontAsk` mode.
- pi now loads the gate extension, and the adapter checks with
  `get_commands` that it loaded and that nothing else did but pi's MCP
  support. A user's `APPEND_SYSTEM.md` no longer reaches the session.
- Codex now also has its browser and computer use features off, and the
  shell tools are turned off by name as well as by the read-only sandbox.

Codex switches off the user's MCP servers and adds the session's in one
`-c mcp_servers={...}` override whose inline table quotes every server name.
Codex splits a `-c` key at every dot, quoted or not (`-c
'mcp_servers."a.b".enabled=false'` fails to load with "invalid transport"), so
a name cannot go into the key; the value is parsed as TOML and merged into the
configuration key by key, so a quoted key there reaches any name. Measured on
codex-cli 0.174.0: with servers named `a.b`, `sp ace`, `q"uote`,
`back\slash` and `e=q` in `config.toml`, `codex mcp list --json` lists every
one with `enabled: false` and the same command, and `codex app-server` starts
none of them on `thread/start`.

Codex sends no approval request for an MCP tool call that the adapter could
forward. An adapter without `TrustMCP` therefore refuses a Codex session
with MCP servers rather than running their tools unasked.

The MCP servers' environment (for `cnspec agent`, the path of the bridge's
token file) is in a 0600 file in a 0700 directory for Claude Code and pi.
Codex takes MCP servers only as `-c` overrides, so their environment is on
its command line, as it was before.

## Performance implications

No measurable change expected for `cnspec agent`: each session still starts
one CLI process. Codex now runs one `codex mcp list` per session, as the
launcher did before. Claude Code's session start now waits for the CLI's
answer to the `initialize` control request (well under the launcher's 30 s
session timeout; not measured), which moves a CLI that fails to start from
the first prompt's error to the session's.

## Consequences

**Positive**

- One implementation of the three protocols, with tests that run each
  adapter against a fake CLI and replay transcripts recorded from the real
  ones (`acp/adapter/testdata`, recorded by
  `TestRecordTranscripts` in `cli/launcher/agent`).
- `cnspec agent` gains token usage and cost, plan updates from Codex, the
  turn's timings, and session lifetimes that end pending permission
  requests when a session closes.

**Negative**

- The package is a public API of cnspec; changes to `Options` or the
  `_meta` keys are breaking for importers.

**Follow-up**

- Programs that serve these adapters on stdio import the package and call
  `Serve` with `GatedTools`.

## Revisions

- 2026-12-07: `internal/acpconn` became the public `acp/acpconn`. Codex
  sessions no longer refuse to start while the user has an MCP server whose
  name a `-c` key cannot hold: one inline-table override switches every one
  off, whatever its name (see Security implications). The package states
  what a client may rely on when a CLI streams a tool call: the first update
  can lack the call's input, and every permission request describes the call
  in full; the tests check the latter for all three adapters.
- 2026-12-24: the values of an MCP server's environment are no longer on
  Codex's command line. The override names the variables (`env_vars`), and
  Codex passes them on from its own environment; the commands Codex runs get
  them blank. A variable that Codex itself reads, or that has another value in
  the adapter's environment or for another server, still has its value in the
  override. Codex sessions read no project `AGENTS.md`
  (`project_doc_max_bytes=0`), as pi sessions read no context files. For
  Claude Code, a skill's `SKILL.md` keeps only the frontmatter that describes
  it, the shell commands it embeds do not run, and a `NoTools` session does
  not read the files a prompt mentions as `@path`. Measured on codex-cli
  0.174.0 and Claude Code 2.1.357.
- 2026-12-24: with `GatedTools`, commands that Codex runs get no terminal
  (`features.unified_exec_tty=false`). Codex keeps the input of a command in a
  terminal open, and inside the sandbox it sends no approval request for what
  the model types into it: after an approved `python3 -i`, a line typed
  into it ran unasked. Without a terminal the input is closed: `python3 -i` or `bash`
  ends at once, a request for a terminal gets an error that says so, and text
  sent to a running command is refused. Commands are asked and run as before,
  and Codex can still wait for a long one or interrupt it. What is lost is
  interactive use: REPLs, debuggers, prompts for input and programs that need a
  terminal. `features.unified_exec=false` is no alternative: both tools stay
  and work as before. Measured on codex-cli 0.174.0 against a local model
  server, with models that call the tools directly (`gpt-5.5`) and through
  Codex's JavaScript tool (`gpt-6.2-sol`), and in a sub-agent. Codex before
  0.154 ignores the setting (checked on 0.140, 0.150 to 0.153), so the
  adapter refuses to open a `GatedTools` session with it, or with a Codex whose
  version it cannot read. The version comes from Codex's answer to
  `initialize`. `NoTools` sessions, which `cnspec agent` uses, still run with
  older releases.
- 2026-12-24: Codex sessions have no sub-agents (`agents.enabled=false` and
  `features.multi_agent_v2=false`, beside `features.multi_agent=false`). Most
  models in Codex's list ask for sub-agents themselves, which the features do
  not change, and `multi_agent_v2 = true` in the user's configuration wins over
  `agents.enabled`, so both are needed. A sub-agent had the session's tools,
  sandbox and approval policy, also with another model or with a role that asks
  for more, and its commands were asked. But the adapter did not report its
  tool calls, refused its file changes without a question, and after
  `session/cancel` the sub-agent went on and could start new calls until the
  session closed. Reporting and interrupting sub-agent threads would keep them;
  that is more to get right for each Codex release than the use so far
  justifies. Measured on codex-cli 0.174.0 with all 14 models of its list, and
  with some of them on releases up to 0.180.0. Codex before 0.145 does not
  start with `agents.enabled`, so the adapter leaves it out there; on 0.144 some
  models then keep sub-agents.

## Alternatives considered

- **Keep the launcher's adapters and add a second set elsewhere.** Two
  implementations of three wire formats that change with every CLI release;
  rejected for the maintenance cost.
- **Use the CLIs' own ACP bridges** (Node packages for Claude Code and
  Codex). They need a Node runtime, and their permission handling follows
  the CLI's own settings, which the user controls; rejected.
- **One adapter type with a per-CLI strategy.** The three protocols share
  little beyond the session table and the permission request; a shared
  base type for those and one type per CLI keeps each protocol readable.

## References

- Agent Client Protocol: https://agentclientprotocol.com
- ADR 0015 (model servers), ADR 0016 (agent instructions)
