# 0027. A policy from a file of requirements, in the chat

- **Status:** Proposed
- **Date:** 2026-12-30 (point 9: 2026-12-31, point 7 changed: 2027-01-01)
- **Deciders:** @chris-rock
- **Consulted / Informed:** cnspec launcher owners, policy owners

All points are implemented, 4 and 5 with
[0026](0026-agent-drafts-policy-checks.md). [0029](0029-policy-draft-beside-the-chat.md)
changes point 5 and answers the open question about shipped checks.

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
> **cnspec:** *Let the agent read /home/me/hardening.xlsx? (38 KB)*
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
"method not found". With 0026 a user can paste rows, and save the checks from
the chat.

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
   pages, each with the number of rows and where the next page starts. Sheets that
   Excel hides are named as hidden, and are only read when asked for. Any other file is refused by its ending. For
   `.xls` the answer is to save it as `.xlsx` or CSV.
3. **The user allows each file once per session.** The question shows the full
   path after links are resolved, and the size. It is asked even when the user
   typed the path: a message can contain pasted text that the user did not
   write. A new conversation asks again. `--ask` has no user and reads no file.
4. **`save_policy` asks the user to save drafts.** It is part of
   [0026](0026-agent-drafts-policy-checks.md), which describes it. It takes the
   drafts' titles and a path, so "save them to policies/hardening.mql.yaml"
   works. It is not a tool to write files.
5. **One question can save many checks**, as long as each ran on the target.
   This is what makes a list of 50 requirements practical.
6. **cnspec keeps the list of requirements, not the agent**
   (`internal/requirements`). With the tool `requirements` the agent says which
   columns hold the ID and the text, gets the open rows ten at a time, and
   records what covers each. `draft_check` takes the IDs a check covers. cnspec
   counts, so the number of open rows does not depend on what the model
   remembers, and `/requirements` shows it to the user without a model.
   - A row is `open`, `shipped` (with the uids of the checks, which must be in a
     policy of the session), `drafted`, `saved` or `untestable` (with a reason).
   - The agent cannot set `drafted` or `saved`: they follow from the check and
     the user's answer. A check the user does not save leaves its rows open.
   - A row without an ID gets its row number as ID, and a repeated ID gets it
     added. Rows without a text are not taken; the agent is told which.
   - The list belongs to the conversation and is not kept after it.
7. **The coverage file carries the link.** After a question, the full list is
   saved as a CSV file: each row with its checks, or the reason it has none. It
   replaces an earlier coverage file, and no other file.
   - The policy has no link of its own. A tag on each check with the IDs of its
     rows was the first version. Nothing reads such a tag, and it says
     the same as the coverage file in a second place that an edit can make wrong.
   - The cost: the policy alone does not tell which row a check is for, and for
     requirements that are not in a table there is no coverage file.
   - Results per requirement are what a compliance framework is for. Making one
     from the list is not decided here.
8. **cnspec reads `.xlsx` with the standard library** (`internal/document`). The format is XML in a
   zip file, and only cell text is needed. A formula gives the value Excel
   stored with it.

9. **cnspec asks the user what the agent cannot decide** (`requirements`, action
   `ask`): what a requirement means, which systems it is for, or which of two
   holds when they contradict each other. The question shows the requirements in
   the words of the file, the agent's question, and the answer it recommends. The
   agent must give one. The user agrees, or leaves the rows open and may type
   another answer.
   - Until the answer, cnspec refuses a check for these rows. Without that rule a
     model can write the check for one side of a contradiction and leave only the
     other side open.
   - The agent can no longer set a row to open with a reason: a question that is
     only in the coverage file or in a long reply is easily missed.
   - A row left open keeps the question and the recommendation as its reason in
     the coverage file.
   - Rows are only refused when the agent asks. cnspec does not find
     contradictions itself.

Whether a check tests what its row says is still the model's judgement, and the
user's when they save. cnspec knows that a row has a check, not that it is the
right one.

### Open questions

- **Shipped checks that cover a row.** The coverage names them, and the new policy
  does not have them: the team runs the shipped policy as well. Whether a local bundle can refer to a single
  check of a policy in the registry has not been tried.
- **Going on in a later session.** The coverage file has what is needed to load
  the list again. Nothing reads it yet.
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

**A question can persuade.** Its text and the recommendation come from the model,
which read an untrusted file. The rows are shown from the file itself, "Leave it
open" has the focus, and agreeing saves nothing: the check still goes through the
draft and the question to save.

**Writing.** An agent that names the path could aim at a policy that is already
in use. The tool only adds checks, does not follow links, refuses a file that
does not parse, and shows that the file exists.

**The coverage file.** Its text comes from the table and from the model. A cell
that a spreadsheet would run as a formula gets a quote in front.

**Parsing.** A zip file can expand to far more than its size. The reader takes
files up to 16 MB, stops at 32 MB per part and at 500,000 cells, and returns at
most 200 rows and about 24 KB per call. It does not run macros or load external links.

## Performance implications

Measured on Linux, amd64: a sheet with 1,000 rows is read in 8 ms, one with
490,000 cells in 0.8 s with 106 MB of memory for the process, and a 330 KB file
that expands to 300 MB is refused after 0.3 s. Each page reads the file again.

The model is the slow part. Each requirement needs at least a search and often
a schema lookup, a query and a draft.

- The agent for model servers stopped after 10 rounds of tool calls in a row. It
  is 40 now, for a group of ten rows with a few calls each. A model that loops
  runs longer before it is stopped; the user can stop it at any time.
- The tool list is kept small for small models. `requirements` is about 1.2 KB.
  The other tools' texts were cut where they repeated the instructions, so the
  list stays within 11 KB. That worked once: the question of point 9 added 109
  bytes and moved the limit to 11.2 KB. The next tool needs a higher one, or a
  list that depends on the session. How the shorter texts do with
  small models was not measured.

## Consequences

### Positive

- The team's own file is the input, and the result says what is not covered.
- It works the same with each agent, since cnspec does the reading.

### Negative

- cnspec opens the agent's first way to the user's files, even if a narrow one.
- cnspec maintains a reader for a part of the `.xlsx` format. Dates come as
  numbers, because their display format is not read.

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
