# 0025. cnspec agent has an auto mode and an approve mode

- **Status:** Proposed
- **Date:** 2026-12-29
- **Deciders:** @chris-rock
- **Consulted / Informed:** cnspec launcher owners

## Context

The agent in `cnspec agent` answers questions by running MQL. Most queries
read the connected target. Two kinds do more:

- `command`, `powershell`, `vsphere.host.command` and `esxi.command` run a
  command line or script the query contains;
- `http.get`, `tls`, `dns` and similar resources contact an address, or look
  up a name, the query contains.

The first kind waits for the user's approval. The second kind runs without
asking. That suits most sessions, since looking at a certificate or a DNS
record is an ordinary question, but some users want to see each address before
cnspec contacts it.

## Decision

1. **Two modes.** In `auto`, the default, only queries that run commands wait
   for approval. In `approve`, queries that contact the network wait too.
2. **Commands always ask.** No mode turns that off. The checks cnspec ships
   have typed resources to read what they need, so an agent rarely needs a
   command, and the agent's instructions say so.
3. **Reading the target never asks**, in either mode, including when the
   target is read through an API. The user connected it for that.
4. **The user picks the mode**: `--mode auto|approve`, `/mode`, or a tap on
   the mode's name in the chat's title. The agent has no tool that reads or
   changes it. The mode lasts for the session. A query that already waits
   keeps waiting when the mode changes.
5. **The lists are by resource**, in `cli/launcher/mqlshell/permissions.go`,
   matched on the compiled query like the approval of commands. A query that
   uses both kinds asks once and names both.
6. **`--ask` has nobody to ask.** In approve mode it declines queries that
   contact the network and lists them as `declined_network`.
   `--commands allow` covers commands only. The field is left out when empty,
   so the transcript stays version 1.

## Security implications

Auto mode lets the agent choose which addresses cnspec contacts, from the
network cnspec runs in, and put data it read into a URL or a host name.
Approve mode puts a person before each such query, who sees the whole query.

The network list is kept by hand. A new resource that contacts an address of
the query's choosing runs without asking until it is added.
`permissions.deny` in mondoo.yml turns a resource off completely, in both
modes.

## Performance implications

None. The query is compiled before it runs in either mode; approve mode checks
one more short list against the result.

## Consequences

- **Positive:** the default behaves as before, and users who want to approve
  network access can.
- **Negative:** approve mode asks for a resource, not for what it does:
  `domainName("example.com").tld` only takes a name apart, and asks as well.
- **Follow-up:** mark such resources in the provider schema, so that the list
  need not be kept by hand; a setting in mondoo.yml for the default mode.

## Alternatives considered

- **Approve as the default.** Every question about a website or a domain would
  start with a prompt, and existing sessions would change.
- **A mode that never asks.** Commands change the target; typed resources
  cover the checks, so the gain is small.
- **Remember approved addresses.** The address is often computed when the query
  runs, so it is not known when cnspec asks.
- **`shift+tab` to switch**, as other agents do. It switches Ask and MQL on
  home already.

## References

- [0017](0017-launcher-ask-once.md): `--ask`
