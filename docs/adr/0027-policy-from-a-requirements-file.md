# 0027. A policy from a file of requirements, in the chat

- **Status:** Proposed
- **Date:** 2026-12-30
- **Deciders:** @chris-rock
- **Consulted / Informed:** cnspec launcher owners, policy owners

Not implemented. It builds on [0026](0026-agent-drafts-policy-checks.md).

## Context

### The use case

A security or compliance team keeps its requirements in a spreadsheet: an
internal hardening standard, a customer's questionnaire, an auditor's control
list. A typical file has 50 to 300 rows, each with an ID, a sentence, and often
a severity or an owner. (The numbers are an assumption, not a measurement.)
The team wants a cnspec policy from it, and wants to know what the policy does
not cover.

> **User:** Turn `hardening.xlsx` into a policy for our Linux servers.
>
> **cnspec:** *Let the agent read /home/me/hardening.xlsx? (2 sheets, 148 rows)*
> [Read] [Don't read]
>
> **Agent:** The sheet "Controls" has 148 requirements. I take "Control ID" as
> the ID and "Description" as the text. I start with the 31 about SSH.
>
> … 24 are covered by checks cnspec ships, I wrote 5, and 2 are about training,
> which cnspec cannot test.
>
> **User:** Save them to policies/hardening.mql.yaml and go on.
>
> **cnspec:** *Save 5 checks to /home/me/policies/hardening.mql.yaml?*
> [Save] [Don't save]

What makes this work for the team:

1. They hand over the file as it is, and talk to the agent. They learn no
   command.
2. No requirement is lost. Each row ends as covered by a shipped check, as a
   new check, as not testable with a reason, or as open.
3. An auditor can go from a row to its check and back.
4. Nothing is saved that nobody approved.

### What exists

The agent has only cnspec's tools. It cannot open a file, and cnspec answers
the Agent Client Protocol's `fs/read_text_file` and `fs/write_text_file` with
"method not found". With 0026 a user can paste rows, and saves checks with
`/save [file]` or from the offer in the dock.

### How Claude and the protocol read spreadsheets

From their documentation, December 2026:

| | CSV | Excel |
|---|---|---|
| Claude Code, Read tool | not mentioned | `.xlsx` is refused as binary; the error points to a skill or a shell command |
| Claude API, as message content | sent as plain text | convert it to text first |
| Claude API, code execution | uploaded to a container with pandas | uploaded to a container with openpyxl |
| Agent Client Protocol, `fs/read_text_file` | text only | not possible |

The model never reads Excel itself. Something converts it to text: a script the
model runs, or the program around it. The agent in cnspec has no shell, so that
program is cnspec.

## Decision

1. **Files are read and checks are saved with tools, from the chat.** The user
   asks in their own words, and the agent calls the tool. There is no import
   command. `/save` stays as a shortcut that opens the same question without a
   model.
2. **`read_file` reads a document the user has.** It takes a path, and for
   tables a sheet and a range of rows. It reads `.csv`, `.tsv`, `.xlsx`, `.md`,
   `.txt` and policy files (`.mql.yaml`), and returns text; a table comes in
   pages with its size and header. Any other file is refused by its ending. For
   `.xls` the answer is to save it as `.xlsx` or CSV.
3. **The user allows each file once per session.** The question shows the full
   path after links are resolved, and the size. It is asked even when the user
   typed the path: a message can contain pasted text that the user did not
   write.
4. **`save_checks` asks the user to save drafts.** It takes the drafts' titles
   and a path, so "save them to policies/hardening.mql.yaml" works. This
   changes point 4 of 0026: the agent may now propose the file. The question
   shows the full path and whether the file is new. The tool saves checks that
   went through `draft_check` and nothing else, only to `.mql.yaml` files, and
   only adds. It is not a tool to write files.
5. **One question can save many checks.** It lists each title with its result
   on the target, and opens each check in full. A draft that did not run, or
   that ended in an error, still gets a question of its own.
6. **cnspec keeps the list of requirements, not the agent.** Once a table is
   read, a tool `requirements` tells cnspec which columns hold the ID and the
   text, sets the outcome of rows, and returns the rows that are open.
   `draft_check` takes the IDs a check covers. cnspec counts, so the number of
   open rows does not depend on what the model remembers.
7. **The policy carries the link.** A check gets the IDs of its requirements as
   a tag. The full list with outcomes and reasons can be saved as CSV next to
   the policy.
8. **cnspec reads `.xlsx` with the standard library.** The format is XML in a
   zip file, and only cell text is needed. A formula gives the value Excel
   stored with it.

Order of work: `save_checks`; `read_file` for text and CSV; `.xlsx`; the list of
requirements. Each step is useful without the next.

### Open questions

- **Shipped checks that cover a row.** The new policy could refer to them, or
  the list could only name them. Whether a local bundle can refer to a single
  check of a policy in the registry has not been tried.
- **The name of the tag** for requirement IDs.
- **Without a person, for example in CI.** `--ask` cannot answer a question. A
  flag that names the file to read, and drafts returned in the transcript,
  would do. It is left for a later decision.

## Security implications

**Reading.** What the agent reads goes to its model provider. A prompt
injection could ask for a file with secrets. The question per file is the
control, and the list of endings keeps keys, `.env` files and shell history out
even if the user agrees by habit. A `.txt` or `.csv` file with secrets is not
kept out.

**The content is untrusted.** A spreadsheet from outside can hold instructions
to the agent. The agent's tools limit the effect: it can propose checks and
queries, and each keeps its own question or rule. The realistic harm is a check
that looks right and tests too little, as in 0026, and a question about 40
checks makes it easier to miss. That is why the question shows results, and
why untested checks are asked about one by one.

**Writing.** An agent that names the path could aim at a policy that is already
in use. The tool only adds checks, does not follow links, refuses a file that
does not parse, and shows that the file exists.

**Parsing.** A zip file can expand to far more than its size. The reader stops
at 16 MB per part. It does not run macros or load external links.

## Performance implications

Measured with a 36-line prototype of the reader on Linux, amd64: a sheet with
1,000 rows is read in 9 ms, and a 330 KB file that expands to 300 MB is refused
after 27 ms.

The model is the slow part. Each requirement needs at least a search and often
a schema lookup, a query and a draft. Two limits of today have to move:

- The agent for model servers stops after 10 rounds of tool calls in a row.
  Working in groups of rows, with a message to the user in between, stays
  within it only for small groups.
- The tool list is kept under 10,000 bytes for small models and is almost full.
  Three more tools need a higher limit, or a list that depends on the session.

## Consequences

### Positive

- The team's own file is the input, and the result says what is not covered.
- It works the same with each agent, since cnspec does the reading.

### Negative

- cnspec opens the agent's first way to the user's files, even if a narrow one.
- cnspec maintains a reader for a part of the `.xlsx` format. Dates come as
  numbers, because their display format is not read.
- Saving many checks with one answer means less attention per check than 0026
  asks for.

### Follow-up

- PDF and Word files, where the requirements first have to be found in the text.
- Google Sheets and other online sources.

## Alternatives considered

### Option A - A command, `/import file.xlsx`

It is explicit: the user named the file, so no question is needed. It has to be
learned, and it cannot take "only the SSH rows" or "the second sheet". Such
wishes come up in the conversation anyway, so the agent needs the tool too.

### Option B - The protocol's file methods

`fs/read_text_file` and `fs/write_text_file` exist for this. They carry text
only, so Excel is left out, and an agent may write any content to any path.
Agents differ in whether they use them; they all call MCP tools.

### Option C - Attach the file to the message

The protocol can embed a file in a prompt. All rows then go to the model at
once, support depends on the agent, and the agent cannot ask for one sheet or
the next rows.

### Option D - Let the agent run a script

This is how Claude reads Excel. It needs a shell, Python and its packages on the
user's computer, and gives the agent a way around every other rule in cnspec.

### Option E - The library excelize

It reads the whole format, including dates, under a BSD license. It is built to
write and calculate workbooks too. Its advisory page listed ten advisories from
September to December 2026 on the first of three pages; two of them affect
version 2.11.1, one through a function that cnspec would not call. That is a lot
to follow for cell text. It is the choice if more of the format is needed.

### Option F - `.xls` as well

Libraries for the old binary format exist. Excel has saved `.xlsx` by default
since 2007, and saving a copy takes the user a moment.

## References

- [0016](0016-launcher-agent-instructions.md), [0017](0017-launcher-ask-once.md),
  [0025](0025-launcher-query-modes.md), [0026](0026-agent-drafts-policy-checks.md)
- Claude Code tools: https://code.claude.com/docs/en/tools-reference
- Claude API files: https://platform.claude.com/docs/en/build-with-claude/files
- Agent Client Protocol: https://agentclientprotocol.com/protocol/file-system
- excelize advisories: https://github.com/qax-os/excelize/security/advisories
