# 0030. Signed in, the agent also searches Mondoo Platform for checks

- **Status:** Proposed
- **Date:** 2027-01-01
- **Deciders:** @chris-rock
- **Consulted / Informed:** cnspec launcher owners

## Context

The agent in `cnspec agent` looks for a shipped check before it writes one
([0026](0026-agent-drafts-policy-checks.md),
[0027](0027-policy-from-a-requirements-file.md)). `search` with searchType check
knows the policies the session's scans ran, those the user saved, and the
registry's defaults for the active target's platform. A check in a policy that is
not a default, or in a policy of the user's own space, is not found. The agent
then drafts a check that exists already.

Mondoo Platform has a search over the checks a space can use: those Mondoo
provides and the space's own, enabled or not. A result has a title, the start of
the description and the policies that have the check. It has no MQL and no
platform, and checks with the same title in several policies are one result.

## Decision

1. **Signed in, a check search asks Mondoo Platform too**, in addition to the
   policies cnspec has here. Without a sign-in nothing changes, and cnspec sends
   nothing. A search limited to one policy, or without words, does not ask it.
2. **cnspec reads the policies of the results** with the call that
   `cnspec policy download` uses. The bundle has the MQL, the variants, the
   properties and the filters, so a found check can cover a requirement and be
   copied into the draft like any shipped check.
3. **Only checks that fit the active target are offered.** cnspec runs the
   filters of the group, the check and its variants on the target, as a scan
   does, each filter once per search. Of several policies with the same title,
   the first that fits is taken, and the enabled ones come first.
4. **These filters ask the user nothing.** They are held to the same resource
   permissions as the agent's queries. One that would need the user's approval,
   because it runs a command or contacts the network, does not run, and its
   policy is named as unread.
5. **One ranking.** Found checks and those cnspec has here are ranked together by
   the words, with title, description and MQL. When both have a check with the
   same uid, the one cnspec has here is taken.
6. **The agent reads what was left out:** the number of results for other
   systems, and the policies cnspec could not read. Each found check says whether
   it is the space's own and whether it is enabled there.
7. **A failure falls back to the policies here, with the reason:** no permission,
   a Mondoo Platform without this search, no answer in time. The guide has the
   agent tell the user once.

Limits per search: 12 words and 500 bytes (the platform's own), 50 results, 20
policies to read, 16 checks that fit, 30 seconds. cnspec keeps the last 40
policies in memory for the session. Of a found check it keeps the check alone.

## Security implications

- **Data that leaves the computer.** Signed in, the words of a check search go to
  Mondoo Platform, with the space's MRN. The agent picks them, and with a
  requirements file they can come from the file. The file, the requirements list,
  the target and query results are not sent. Without a sign-in nothing is sent.
- **Access.** cnspec uses the login it has. The platform decides which checks and
  policies that login may read. cnspec adds no permission.
- **Text from others.** Titles, descriptions and filters of a space's own policies
  are written by people who may edit policies there. The agent reads such text
  from scans of the space already. A filter from a policy runs on the target
  without a click, which is why one that runs commands or contacts the network is
  refused here (point 4). The check's MQL runs only through `query`, with its
  rules.
- **Copies.** A check of the space's own policy can be copied into a local file.
  The user reviews and saves that file, as for other shipped checks.

## Performance implications

A search costs one request, and one per policy that is not in memory, four at a
time. The first searches of a session are the slow ones. The filters are local
queries: most read `asset` fields, which the connection has already. The time
against a real space has not been measured. The 30 seconds are the upper bound,
after which cnspec uses what it has.

## Consequences

### Positive

- The agent finds checks of all policies the space can use, and the space's own.
- It can say that a check exists and is not enabled.

### Negative

- The same question can have other results with and without a sign-in.
- The platform searches English words in titles and descriptions. The agent has to
  translate a requirement in another language.
- With more than 20 unread policies among the results, those of the lower results
  are named as unread.
- A login that may scan but not search gets the fallback.

### Follow-up

- Measure the time and the results against real spaces.
- A platform filter in the search would save reading policies for other systems.

## Alternatives considered

### Option A - Only Mondoo Platform when signed in

One source is simpler to explain. But the policies the user saved in this session
are files on this computer, and a failure would leave the agent without checks.

### Option B - Give the agent the results as they are

No policies to read and no filters to run. The agent would then have to guess from
a policy's name whether a check fits, would not see its MQL, and could not copy it.

### Option C - Read each check by itself instead of its policy

Smaller answers. The single check comes without its filters and its group's, which
decide whether it applies, and a copy without them runs on other systems too.

### Option D - Download all policies and search here

Works without a search on the platform. It reads every policy of the space at the
start of a session, for a few checks.

## References

- [0025](0025-launcher-query-modes.md): what the agent's queries ask for
- [0026](0026-agent-drafts-policy-checks.md), [0027](0027-policy-from-a-requirements-file.md), [0028](0028-agent-tool-registry.md)
- `cli/launcher/ui/platformchecks.go`, `cli/launcher/agent/catalog.go`, `upstream/querysearch.gql.go`
