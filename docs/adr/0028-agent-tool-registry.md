# 0028. The agent's tools are declared in a registry

- **Status:** Proposed
- **Date:** 2026-12-30
- **Deciders:** @chris-rock
- **Consulted / Informed:** cnspec launcher owners

## Context

The agent in `cnspec agent` acts only through cnspec's tools. They were a list
in one function, and a tool was a name, a description, a schema and a function.
What else cnspec has to know about a tool was in the code that needs it, by the
tool's name: its words in the chat, what a run without a user (`--ask`) answers,
which arguments are secret, and its kind in the Agent Client Protocol. Someone
who adds a tool has to know all these places, and nothing reports a missing one.

The MCP server that offers the tools ran one call at a time. A query that waits
for the user's approval held up every other call, and a cancelled call went on.

More tools are planned ([0027](0027-policy-from-a-requirements-file.md)), and
later ones may come from outside cnspec: from Mondoo Platform, whose MCP tools
have the names cnspec's tools already use, or from servers the user configures.

## Decision

1. **A tool declares what cnspec has to know about it** (`Info` in
   `cli/launcher/agent/registry.go`): its effect, its words in the chat, what the
   agent hears in a run without a user, and which arguments to hide.
2. **There are four effects.**

   | Effect | The call | Tools |
   |---|---|---|
   | `Reads` | reads what cnspec knows | search, findings, guide, `mql-*` and others |
   | `Runs` | runs MQL on the target, under the user's rules (0025) | query, draft_check |
   | `Asks` | puts something to the user; only the answer has an effect | scan, save_policy |
   | `Changes` | changes the session at once | show, close_cnspec |

3. **A session's tools are a `Registry`.** `Add` takes tools from any package.
   It refuses a name that is taken, a tool without an effect or words, and a
   tool that asks the user without saying what happens when there is none.
4. **Other code uses the declaration, not the name.** The transcript of `--ask`
   is the exception: it has fields of its own for queries and scans.
5. **The effect decides what may run together.** Reads run at once. All other
   calls run one after the other, in the order they came. A cancelled call ends
   and gets no answer.
6. **Agents get the MCP hint `readOnlyHint` for tools that read.** cnspec does
   not depend on what an agent does with it.

### Where new abilities go

| Source | How |
|---|---|
| Data from a system | A resource in an mql provider. `query` reaches it without a new tool. |
| Something cnspec does | A built-in tool, added to the registry. |
| Mondoo Platform | Later: a source that calls `Add` with the platform's tools when the user is signed in. Not implemented. |
| MCP servers of the user | Later, and only if the user configures them. Not implemented. |

For the last two, these rules follow from how the session works today:

- **They are added to the registry, and cnspec forwards the call.** They are
  not given to the agent as servers of their own. cnspec has the agents trust
  the session's servers, so such a server's tools would run without a question.
- **The registry decides the effect, not the server.** An external tool counts
  as `Asks` until cnspec or the user says that it only reads. A server's own
  hints are a claim.
- **A name that is taken is refused.** An external tool cannot stand in for
  `query` or `scan`. How to tell apart two tools that do the same locally and on
  the platform is open.
- **Data can leave.** An agent that reads the target and calls an external tool
  can carry data from one to the other. The question has to show the arguments.

## Security implications

No new ability: the tools and their approvals are the same. A tool that asks the
user cannot be added without an answer for the case that nobody is there, and
the values that a transcript must hide are declared next to the schema that
takes them.

A wrong effect is the residual risk. A tool that acts but says `Reads` would run
next to others and be announced as read-only. A test lists every tool that does
not only read, so that a change shows in review.

## Performance implications

Reads no longer wait for a query or for the user. What the model reads about the
tools is unchanged: 10.4 KB for 17 tools, tested against a limit of 10.5 KB. The
hint adds about 35 bytes per tool on the way to the agent's program. Whether an
agent passes it on to its model was not checked.

More sources need more than the limit allows. Tools would then have to be
offered by need, which is left for the first source that brings many.

## Consequences

### Positive

- A new tool is written in one place, and a missing part is an error when the
  registry is built. A test builds it.
- A source outside the package can add tools without changes to the chat, the
  server or `--ask`.

### Negative

- A tool's author has to pick an effect, and `Runs` and `Asks` can both wait for
  the user.
- Tools that read must be safe to call at the same time.

### Follow-up

- Mondoo Platform as a source.
- `read_file` from [0027](0027-policy-from-a-requirements-file.md). It reads,
  but asks first, so it is `Asks`.

## Alternatives considered

### Option A - Keep the list and add a check for each place

It needs a check per place, and a tool from outside the package would still need
changes in all of them.

### Option B - Packages register their tools in `init`

Common in Go. The tools need the session's host and catalog, which do not exist
then, and what an agent can do would depend on imports.

### Option C - Give external MCP servers to the agent directly

The least work, since agents speak MCP. cnspec would not see the calls, could not
ask before one, and could not record them for `--ask`.

### Option D - Tools from mql providers

It would extend the provider protocol. What providers add is data, and `query`
already serves it.

## References

- [0015](0015-launcher-model-servers.md): the MCP client for model servers
- [0016](0016-launcher-agent-instructions.md): why the tool list stays small
- [0017](0017-launcher-ask-once.md): `--ask`
- [0025](0025-launcher-query-modes.md): what a query waits for
- MCP tool annotations: https://modelcontextprotocol.io/specification/2025-06-18/schema#toolannotations
