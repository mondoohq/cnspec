# 0015. cnspec agent talks to model servers through their OpenAI-compatible API

- **Status:** Proposed
- **Date:** 2026-12-06
- **Deciders:** _open_
- **Consulted / Informed:** cnspec launcher owners

## Context

`cnspec agent` lets a user ask about their systems through an AI coding agent on
the same machine (Claude Code, Codex, Gemini CLI). The agent reaches cnspec's
tools through the stdio MCP bridge (`cli/launcher/agent/bridge.go`). Users
without one of those agents, or who want their data to stay on the machine,
run local model servers instead: Ollama, LM Studio, llama.cpp. These have no
agent loop of their own. They answer chat requests and leave the tool calls
to the caller.

Most of them speak the OpenAI chat completions API with streaming and tool
calls. Ollama has that API, and its own chat API too. Ollama's default context
is often too small for cnspec's instructions and tool schemas. Only Ollama's
own API lets a request set the context size (`options.num_ctx`).

## Decision

1. **One adapter, one loop.** `cli/launcher/agent/adapter_openai.go` presents a
   model server as an ACP agent, as the Claude Code and Codex adapters do. It
   runs the conversation:
   - streams the answer;
   - collects the tool calls, whose arguments arrive in pieces;
   - runs the calls and sends the results back;
   - stops when the model answers without a call, after ten rounds, or on
     cancel.

   Two small implementations of one interface (`chatAPI`) speak the wire
   formats: `POST {base}/chat/completions`, and for Ollama `POST /api/chat`
   with `num_ctx` (the model's context, at most 32768).
2. **The same tools as every agent.** The adapter starts the stdio bridge that
   `session/new` names and speaks MCP to it (`mcpclient.go`). Tool schemas,
   secret rules, command approvals and form offers stay where they are; the
   model gets no other tool.
3. **Where data goes.** Presets on this machine are found by asking them:
   - Ollama at `127.0.0.1:11434`, or `OLLAMA_HOST` when it is this machine;
   - LM Studio at `:1234`;
   - llama.cpp at `:8080`.

   Any other server is used only when the user names it:
   - `CNSPEC_LLM_BASE_URL` names the server;
   - `CNSPEC_LLM_MODEL` names the model;
   - `CNSPEC_LLM_API_KEY_ENV` names the variable that holds the key.

   The agents panel then says which host receives questions and results.
4. **The API key.** It stays in the variable the user names. cnspec reads it
   for each request and sends it only to the configured host. A redirect to
   another host goes without it. A non-loopback server gets it only over
   https. The tools' server does not inherit the variable, and errors have the
   key replaced.
5. **Models.** For Ollama, cnspec lists only models whose `/api/show`
   capabilities include `tools`. It prefers one with at least 16k context,
   then the newest: of one family the higher version from the name
   (`qwen3.5:4b` over `qwen3:4b`), else the one pulled last (`modified_at`
   in `/api/tags`), then the largest. `CNSPEC_LLM_MODEL` picks a model on a
   preset too, when the preset has it. The panel warns about a small
   context; the agents panel, the target menu and the slash menu name the
   model. `/agent <server> <model>` picks another.

## Alternatives considered

- **Ollama only.** It is the most common local server. LM Studio, llama.cpp
  and hosted gateways speak the same OpenAI API, so the generic adapter costs
  little more.
- **Only the OpenAI API for Ollama.** Simpler, but the context size can then
  be set only on the server (`OLLAMA_CONTEXT_LENGTH`). With the default
  context, the tools do not fit.
- **The tools in-process instead of through the bridge.** It saves a process.
  But the model would then get a second path to the tools, with its own
  checks.
- **Detecting servers on the network.** Rejected: data would leave the machine
  without the user choosing a destination.

## Consequences

- With a local model server, cnspec agent works without a coding agent, and data
  stays on the machine.
- Small models call tools less reliably than coding agents. The round cap
  bounds a model that loops, and invalid arguments come back to the model as a
  tool error.
- cnspec now has its own agent loop to maintain, and the stdio MCP client
  beside the server.

## Revisions

- 2026-12-24: the server named in `CNSPEC_LLM_BASE_URL` comes before the
  presets, so it is the default. On Linux, a preset whose port another regular
  user of the machine listens on is not offered and gets no requests; naming it
  in `CNSPEC_LLM_BASE_URL` still works. An answer is limited to 64 MB and 64
  tool calls.
