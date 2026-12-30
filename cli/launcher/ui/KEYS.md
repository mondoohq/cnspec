# cnspec agent: keys and taps

How the interactive UI (`cnspec agent`) is driven from the keyboard and by
tapping. `keys.go` holds the bindings that `/help` lists, and
`keys_test.go` presses them on every screen. Keep this file, `keys.go`
and the tests in step.

## The scheme

- **Home is the chat.** It is the bottom of the stack: everything else opens
  over it, and `esc` comes back to it. Its header has the cnspec badge and,
  on the right, the chip with the current target and the state of its
  connection (◉ connected, connecting or failed). Ask, MQL, ▶ Scan and the
  commands without a target act on the chip's target. A tap on the chip,
  `ctrl+k` or `/connect` opens the connection menu.
- **Letters are text.** On home, a scan's progress and a run's output
  every letter is text for the chat, so a question that starts with s
  starts no scan; a run's output keeps `j` `k` `g` `G` to scroll. Letters
  are actions only in the details pane once it has the focus (below). In
  the catalog, letters go to its search, and only `/` opens the commands.
- **Global keys.**

  | Key | Does |
  |---|---|
  | `esc` | goes back one level; the key help says where |
  | `ctrl+c` | one step per press, as in Claude Code: it stops what runs (the agent's answer, "Interrupted · what should cnspec do instead?", keeping what was typed; a scan on its screen); else it clears the input (↑ brings it back); else the footer says "Press ctrl+c again to quit" for 2s and only a second `ctrl+c` then quits. A press that stopped something never counts. Quitting asks first when a scan, an edited form, a kept draft or the agent's answer would be lost; a `ctrl+c` while it asks quits. `esc` in the input stops the agent's answer too |
  | `tab` / `shift+tab` | next / previous pane, then the chat ("tab next"). On home `tab` goes input → quick actions → chip, and `shift+tab` switches Ask and MQL |
  | `ctrl+k` | opens the connection menu (closes it again), wherever the chip's target matters |
  | `ctrl+e` | expands or collapses the chat docked under a screen |
  | `ctrl+o` | opens what waits to be opened: a form the agent proposed, a scan that finished |
  | `ctrl+t` | switches the chat between asking and MQL (with an agent); on home `shift+tab` too |
  | `ctrl+r` | from home with nothing typed, the running scan or the last results |
  | `ctrl+←` / `ctrl+→` | moves the border between the panes in focus (Browse and the catalog, the chat and the details pane) |
  | `ctrl+↑` / `ctrl+↓` | makes the docked chat taller or shorter; up opens a collapsed chat |

- **Details.** A query's step reads "⏺ query", then under ⎿ its summary
  ("3 users · name, shell", "✓ passed", "✗ compile error: …") with
  Details ›, then two rows or lines of the result. `alt+↑`/`alt+↓` select a
  step (a query, a scan, a finding, a connection, the agent's tools; the gutter marks
  it) and `enter` opens the details pane on it; a tap on the query or
  Details › does too. On home at 120 columns and more the pane sits right
  of the chat, its border draggable (`ctrl+←→` with the pane focused,
  `tab` between the two); narrower, or under another screen, it covers the
  screen with ‹ Back. Opening it beside the chat keeps the focus where it
  was: the pane takes the keys only after `tab` or a tap in it, and then
  the input shows no cursor, the pane's border is the accent and the
  footer shows its keys. While the input has the focus every letter types,
  and `esc` on an empty input closes the pane. Confirmations ("copied the
  MQL", "wrote …") show in the footer for two seconds, never in the
  transcript. The pane follows the selection. In it: `↑↓`/`j k`,
  `pgup`/`pgdn`, `g`/`G` move; `/` filters; `v` switches the table (or
  tree) and the raw JSON; `s` sorts the table by the next column; `enter`
  folds a tree node; `c` copies the MQL, `r` runs it again, `a` asks the
  agent about it; Export JSON or CSV writes a new file after asking; `esc`
  clears the filter, then closes.
- **Findings.** When the agent points at a check (its show tool), the
  chat gets a card at that point of the conversation: "⏺ Finding ✗ HIGH
  <title>  <policy>", then under ⎿ the agent's reason why it matters here
  and Details ›. For the results as a whole the card is "⏺ Results
  <target>", the reason, and the scan's summary line with Details ›. A tap
  on the card or Details ›, or `alt+↑↓` and `enter`, opens the details
  pane at the check (This computer › Findings › <check>). A card never
  opens by itself and never takes the focus; each show adds one more.
- **Policy draft.** The checks the agent writes, and the shipped checks it
  picks for requirements, are one card in the chat: "◌ Policy draft
  <file>", then under ⎿ its counts, how the new checks did, and the lint
  result with Details ›. The card changes in place; "⏺ Policy saved" after
  Save. Details show the file as YAML, `+` at the lines Save adds to a file
  that exists. Beside the chat the pane opens by itself with the first check,
  once, without the focus, and follows the newest check until the user moves
  in it. `s` asks to save, `c` copies the file, `a` asks the agent about it.
  In the question to save, `pgup`/`pgdn` scroll the policy beside it. On a
  narrow screen `v` opens it over the question, and `v`, `esc` or `enter`
  go back without an answer.
- **Quit** is `ctrl+c` twice on an idle, empty input, or `/quit` at once,
  both through the same guard. `q` is not bound.
- **Enter presses the focused button.** Every screen with buttons focuses
  the primary one first (▶ Scan in the menu and in a form). Asks keep the
  safe button focused.

## Screens

**Home.** The chat fills the screen, the prompt boxed at the bottom. With
an agent it asks ("Ask about This computer…"); without one it runs MQL
("Query This computer with MQL, e.g. packages { name }"), and the title
has "Connect an agent ›". Typed MQL runs as MQL either way. Before anything
was said, home asks what to know about the target and offers ▶ Scan this
computer · ⌕ Query with MQL · + Connect a target… and the session's scans;
once the chat has an entry, this welcome does not come back: the session's
scans stay a tap away in the chip's menu and with /results. `pgup`/`pgdown` scroll, `ctrl+k` opens the menu, `ctrl+r` (with
nothing typed) goes to the running scan or the last results. With nothing
typed, `←→` move a highlight over the quick actions and `enter` runs the
highlighted one; typing clears it and edits as usual (with text, `←→` move
the cursor). `tab` goes input → quick actions → the chip → input; `esc`
returns to the input. `shift+tab` switches Ask and MQL (as does `ctrl+t`,
or a tap on the title); the key help names `shift+tab` on home.

**Connection menu.** Drops down from the chip (the whole screen, with
‹ Back, on a phone): the target's state, ▶ Scan · MQL · Results › ·
Disconnect, its assets, details (platform, version, architecture,
hostname, IPs, kernel) and the session's scans of it, then the other open
connections (one tap switches) and + Connect a target…. `↑↓`/`tab` move,
`enter` presses, `esc` or `ctrl+k` closes, and a tap beside it closes it.
No letter starts anything here (`j` `k` `g` `G` only move), so a scan is
never one stray key away. Only the user switches the target: the agent's
tools never open the menu or change the chip.

**Catalog (+ Connect a target…).** The whole screen, over home or the
menu. Type to search, `↑↓←→` move, `enter` opens the form, `esc` clears
the search and then goes back; `tab` moves between Browse and the catalog.
`/connect <target>` opens it searched for that target, or the target's form
at once when the words name one connector.

**Form.** `↑↓`/`tab` move through the fields and the buttons (▶ Scan ·
Connect · Cancel). `enter` moves to the next field and presses the primary
button on the last one: ▶ Scan, or Connect in a form opened from + Connect a
target… or by an agent that asked to connect. A form that needs nothing
more opens on that button. `space` toggles,
`←→` pick in a select field. In a text field with suggestions, `←→` move the
cursor and `↑↓` (or `alt+←→`) cycle the suggestions, which also show as
chips to tap. `ctrl+r` scans, `ctrl+t` connects. `esc` goes back and keeps
an edited form as a draft in memory (secrets included, never on disk); the
form opens with it again. Cancel throws the values away.

**Scan.** A scan started on home runs in the chat, as one entry that
updates in place (■ Stop · Details ›); the input keeps the keys meanwhile.
Details › opens the progress screen: `ctrl+c` stops a running scan.
Buttons: ■ Stop, then Results › · Scan again. Letters type into the chat.
A finished scan's step reads like a query's: under ⎿ the grade, the failed
checks by severity, passed, errored, policies and time, with Details ›,
then the two worst failed checks and "… N more ›". Under the step the
chat gets a written summary: with an agent, the agent writes it from what
cnspec found; without one, cnspec writes a short one (the grade, what
failed by severity, where most failures are, what to fix first).

**Results.** A scan's results are the details pane on its step: Details ›,
a tap or `enter` on the step, and every Results › (the chip's menu,
/results, the session's scans, a finished scan's offer, `ctrl+r`) open it.
Its title is a breadcrumb, "This computer › Findings", and with a check
open "This computer › Findings › <check>": a tap on a crumb goes there,
and `esc` or `backspace` goes up one level (from Findings, back to the
chat). Under it, cnspec's written summary, then one filter row: Policy
(each policy with its count; "Policy: All ▾" at first), State (Failed ·
Errored · Passed · Skipped; "State: Failed, Errored ▾" at first) and
Severity (Critical · High · Medium · Low; "Severity: All ▾"), with
Export ▾ (JSON, CSV) at the right; on a narrow screen the row wraps.
There is no row of actions: the chat beside the pane scans again and asks.
In a group with choices on, a check shows when it matches one of them.
The dropdowns open over the list, like the completion popup, and never
push it down: `↑↓` move, `space` (or `enter`) toggles a choice or picks a
format, `esc` or a tap outside closes. The list is every check, failed
first, then by severity: icon, severity, title and policy. `↑` at the top
of the list (or `t`) goes to the filter row: `←→` move, `space` opens a
dropdown, `↓` or `esc` back to the list; a tap does the same. `/` filters
by text, `g` groups by policy, `e` opens Export ▾, `r` scans again, `a`
asks about the scan. `enter` (or a second tap) opens a check in the pane:
its title, state, severity, asset and policies; its MQL as a code block
with Copy on it (a tap or `c` copies it); the result (the actual values
when the scan has them); then the description, audit and remediation.
`a` asks about it. On a phone the pane is the whole screen, with ‹ Back
before the crumbs.

**A run's output.** `↑↓`, `pgup`/`pgdown`, `g`/`G` scroll; other letters
type into the chat.

**The chat input.** `←→` move the cursor; `alt+←→` or `ctrl+←→` jump
by word (ctrl+←→ resize panes only when the chat does not have the
focus); `home`/`ctrl+a` and `end` go to the start and end; `ctrl+e` goes to
the end, and at the end expands or collapses the chat; `backspace`,
`delete`, `ctrl+w` (the word before), `ctrl+u` (to the start); `ctrl+k`
opens the connection menu, not kill-to-end. `alt+enter` or `ctrl+j` adds a line. `↑↓` move between lines,
and on the first or last line bring back what was sent this session
(memory only). `pgup`/`pgdown` scroll the conversation.

**MQL completion.** In MQL mode a popup above the prompt lists the
resources and fields the connected asset's providers know for the name
being typed, with the top one dim after the cursor. `↑↓` pick, `tab` or
`enter` put it in, `esc` closes it; a tap on a row puts it in.

**Agents, sign-in.** `tab` and `←→` move between the buttons, `enter`
presses, `esc` goes back. `/` opens the commands. Without an agent, the
agents panel lists what to do directly: scan a remote host, scan this
computer, MQL.

## Slash commands for actions without a key

`/mode auto|approve` (what the agent asks for; `/mode` alone says which is
on, and a tap on its name in the chat's title switches it), `/export json|yaml`, `/save [file]` (save the policy draft: the checks the agent wrote and the shipped ones it picked), `/requirements [file]` (what covers the requirements the agent works on; with a file, save it as CSV), `/disconnect [n|name]`, `/stop` (the agent's answer,
or the scan), `/results`, `/scan` (the chip's target; `/scan name` finds
another), `/mql`, `/connect` (the menu; `/connect n|name` switches),
`/quit`, `/help` and the rest that `/` lists.

## cnspec shell → cnspec agent

What `cnspec shell` does, and how the dock's MQL mode (ctrl+t) does it.
✓ is the same; otherwise the row says what differs and why.

| cnspec shell | cnspec agent | |
|---|---|---|
| `help` lists the resources | `/help mql` (or `/help resources`); `/help` itself lists the commands and keys and points to it | ✓ as a command: a bare word could be MQL |
| `help <resource>` | `/help <resource>`, also a path such as `/help users.groups`: fields with their types and titles, and methods; from the target's schema, in Ask and MQL mode, without an agent; resource names complete after `/help ` | ✓ |
| `help`, `clear`, `exit`, `quit` typed as a query | a one-line hint, "Use /help, /clear, /quit", not a compile error | ✓ |
| `?` | `?` on an empty input opens the menu at /help | ✓ |
| `clear`, ctrl+l | `/clear`, ctrl+l: clear the chat; an agent keeps its conversation | ✓ |
| `exit`, `quit`, ctrl+d on an empty line | `/quit`, ctrl+c: they ask first when a scan or an answer would be lost. ctrl+d deletes the character under the cursor and never quits: a stray ctrl+d should not end a session that holds scans | differs, on purpose |
| an open block (`users {`) and Enter: a new line, indented | the same: Enter adds a line with the parser's indent and does not send; Enter on the closed query sends it | ✓ |
| ctrl+j: a new line | ctrl+j, alt+enter | ✓ |
| ↑↓: history | ↑↓ on the first or last line | ✓ |
| ctrl+r: reverse history search | ctrl+r with text typed finds the newest query sent with that text, older ones on each press; on home with an empty input ctrl+r still goes to the running scan or the last results. In a form ctrl+r runs the scan: the dock has no focus there | ✓ with text typed |
| history in `~/.mondoo_history`, kept across sessions | this session only, in memory: cnspec agent writes nothing to disk. Reading `~/.mondoo_history` as seed history is possible, not done | differs, open question |
| tab, shift+tab, ↓↑ cycle completions; enter or tab takes one; esc closes | the same, in a popup in the dock | ✓ |
| ctrl+←/→: a word left or right | ctrl+←/→, alt+←/→, alt+b/f | ✓ |
| ctrl+o: asset info | the chip and its menu (ctrl+k): platform, version, arch, status. ctrl+o opens what the agent offers | differs: ctrl+o was taken |
| syntax colors | the same colors (keywords, resources, fields, strings, numbers, operators, brackets, comments) in the input and in the echoed query | ✓ |
| scalars: `asset.platform: "macos"` | the shell's printout under the query | ✓ |
| lists of objects: `users { name uid shell }` | a table, with "… N more rows ›" past the first rows; a tap shows all | differs: a table reads better than a list of blocks |
| nested blocks: `users { groups { name } }` | the shell's printout, nested | ✓ |
| maps and dicts: `parse.json(...)`, `os.env` | the shell's printout | ✓ |
| assertions: `[ok] value: true`, `[failed] …` with expected and actual | ✓ and ✗ for [ok] and [failed], then the shell's lines with expected and actual | ✓ |
| deprecation notices: `deprecated: os.env has migrated to env` | the same line, above the result | ✓ |
| compile errors: `failed to compile: …` and suggestions | `failed to compile MQL: …` under the query; completion offers what the suggestions would | ✓ |
| runtime errors | the error under the query | ✓ |
| long results: 1024 lines at most | 1024 lines at most; the chat shows the first lines and "… N more lines ›" | ✓ |
| the agent | the agent reads results as JSON, never the printout: its tools stay the same | — |

## Mouse and phones

- A tap on any button, crumb, footer entry or link does what its key does.
  Every breadcrumb starts at Home; a tap on a crumb goes there.
- The wheel scrolls the pane under the pointer. It never changes the
  selection or the focus. Wheel up on the collapsed chat opens its history.
- Drag a splitter to resize: the border between Browse and the catalog,
  between the chat and the details pane, and the top border of the chat
  docked under a screen (dragging a collapsed chat up opens it). Home has
  no chat splitter: the chat is the screen. The borders turn the accent while dragged; a
  double-click puts a splitter back. Sizes are shares of the screen, so a
  resized terminal keeps them, and they last for the session only. Drags
  elsewhere do nothing; shift+drag selects text.
- On a small screen (a phone), home's header is one line with the chip
  truncated; the menu and the catalog take the whole screen with ‹ Back.
  Other headers have ‹ Back (the form too), and
  the key help lists only entries a tap can press: actions first, `esc`
  last, never quit. Long lines in a run's output wrap.

## Names

- Home is **Home** everywhere; the catalog is **+ Connect a target…**.
- The local target is **This computer**. Other targets take the title of
  their card ("Remote host (SSH)").
- **Back** navigates; **Cancel** throws input away; agent permission asks
  are **Allow once / Deny**. Confirmations ask with the action's name and
  Cancel.
