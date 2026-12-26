// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mondoo.com/cnspec/reports/reportdoc"
)

// scanPaneModel is home after a scan, with the pane open on its step.
func scanPaneModel(t *testing.T, w, h int) *model {
	t.Helper()
	m, _ := agentModel(t)
	m.Update(tea.WindowSizeMsg{Width: w, Height: h})
	homeScan(t, m, streamV1)
	endScan(t, m, doneWith(t, writeReport(t, m)))
	drive(m, tap(t, m, "step"))
	require.NotNil(t, m.details)
	m.View()
	require.NotNil(t, m.details.scan, "the pane reads the scan")
	return m
}

// toPane gives the pane the keys.
func toPane(m *model) {
	if !m.paneKeys() {
		m.Update(key("tab"))
	}
}

// framed checks the screen fits and its boxes line up.
func framed(t *testing.T, name string, m *model) {
	t.Helper()
	view := m.View()
	name = fmt.Sprintf("%s at %d×%d", name, m.width, m.height)
	ls := strings.Split(view, "\n")
	assert.LessOrEqual(t, len(ls), m.height, name)
	for i, l := range ls {
		assert.LessOrEqual(t, ansi.StringWidth(l), m.width, "%s: line %d %q", name, i, ansi.Strip(l))
	}
	for _, e := range boxErrors(view) {
		t.Errorf("%s: %s", name, e)
	}
}

// listed are the titles the pane's list shows.
func listed(m *model) []string {
	m.View()
	p := m.details
	var out []string
	for _, i := range p.scan.rows {
		if i >= 0 {
			out = append(out, p.scan.checks[i].Title())
		}
	}
	return out
}

// tagIndex is the index of the tag with key k.
func tagIndex(t *testing.T, sp *scanPane, k string) int {
	for i, tg := range sp.tags {
		if tg.key == k {
			return i
		}
	}
	t.Fatalf("no tag %s", k)
	return -1
}

func count(sp *scanPane, match func(c int) bool) int {
	n := 0
	for i := range sp.checks {
		if match(i) {
			n++
		}
	}
	return n
}

// The list: one for all policies, failed first and by severity, failed
// and errored at first; the tags filter it by policy, state and severity,
// and / by text.
func TestScanPaneTags(t *testing.T) {
	for _, w := range []int{200, 120, 49} {
		m := scanPaneModel(t, w, 45)
		sp := m.details.scan
		fails := count(sp, func(i int) bool { return sp.checks[i].Outcome == reportdoc.OutcomeFail })
		errs := count(sp, func(i int) bool { return sp.checks[i].Outcome == reportdoc.OutcomeError })
		require.Positive(t, fails)
		got := listed(m)
		assert.Len(t, got, fails+errs, "%d: failed and errored", w)
		assert.Equal(t, sp.checks[0].Title(), got[0], "%d: the worst first", w)
		view := ansi.Strip(m.View())
		assert.Contains(t, view, "State: Failed, Errored ▾", "%d: the state dropdown says what it shows", w)
		assert.Contains(t, view, "Severity: All ▾", "%d", w)
		assert.Contains(t, view, "Policy: All ▾", "%d", w)
		assert.Contains(t, view, "Export ▾", "%d", w)

		pickIn(t, m, "state", tagState+"errored")
		assert.Len(t, listed(m), fails, "%d: errored off", w)
		pickIn(t, m, "state", tagState+"passed")
		passed := count(sp, func(i int) bool { return sp.checks[i].Outcome == reportdoc.OutcomePass })
		assert.Len(t, listed(m), fails+passed, "%d: passed on", w)

		pickIn(t, m, "policy", tagPolicy+"Mondoo SSH Server Security")
		assert.Contains(t, ansi.Strip(m.View()), "Policy: SSH Server Security ▾", "%d", w)
		for _, title := range listed(m) {
			i := slicesIndexTitle(sp, title)
			assert.Contains(t, sp.checks[i].Policies, "Mondoo SSH Server Security", "%d: only the policy's checks", w)
		}
		pickIn(t, m, "policy", tagPolicy+"Mondoo SSH Server Security")

		pickIn(t, m, "sev", tagSev+"critical")
		assert.Contains(t, ansi.Strip(m.View()), "Severity: Critical ▾", "%d", w)
		for _, title := range listed(m) {
			c := sp.checks[slicesIndexTitle(sp, title)]
			assert.Equal(t, "critical", c.SeverityName(), "%d: a severity keeps only failed checks of it", w)
		}

		// text, with /
		toPane(m)
		m.Update(key("/"))
		typeText(m, "passwd")
		m.Update(key("enter"))
		got = listed(m)
		require.Len(t, got, 1, "%d", w)
		assert.Contains(t, got[0], "/etc/passwd-")
		assert.Contains(t, ansi.Strip(m.View()), "filter: passwd")
		framed(t, "scan pane", m)
	}
}

func slicesIndexTitle(sp *scanPane, title string) int {
	for i, c := range sp.checks {
		if c.Title() == title {
			return i
		}
	}
	return -1
}

// pickIn turns tag k on or off in dropdown menu with taps: its button,
// its line, then a tap outside closes it.
func pickIn(t *testing.T, m *model, menu, k string) {
	t.Helper()
	sp := m.details.scan
	if sp.menu != menu {
		paneTap(t, m, "scan-menu:"+menu)
	}
	require.Equal(t, menu, sp.menu)
	want := "scan-tag:" + strconv.Itoa(tagIndex(t, sp, k))
	i := slices.IndexFunc(sp.menuItems(), func(it menuItem) bool { return it.act == want })
	require.GreaterOrEqual(t, i, 0, k)
	was := sp.on[k]
	paneTap(t, m, "scan-pick:"+strconv.Itoa(i))
	assert.Equal(t, !was, sp.on[k], "%s toggled", k)
	assert.Equal(t, menu, sp.menu, "a multi-select stays open")
	m.View()
	h := hitNamed(t, m.details.hits, "details-close") // outside the dropdown
	m.Update(click(m.details.x0+h.x0-4, m.details.y0+h.y))
	assert.Empty(t, sp.menu, "a tap outside closes it")
}

// The controls take the keys from the list: ↑ at its top (or t), ←→
// move over the policy tags and the dropdowns, space turns a tag on or off
// or opens a dropdown; in it ↑↓ move, space toggles, esc closes; ↓ goes
// back to the list.
// A long asset name leaves room for the check it follows, on one line.
func TestScanPaneLongAssetName(t *testing.T) {
	m := scanPaneModel(t, 140, 45)
	sp := m.details.scan
	sp.assets = 2
	for i := range sp.checks {
		sp.checks[i].Asset = "web\n\x1b[31m" + strings.Repeat("x", 300)
	}
	m.details.built = "" // the list is drawn again
	framed(t, "long asset name", m)
	assert.Regexp(t, `│ ✗ CRITICAL Ensure[^│\n]* · web \[31mx+… *│`, ansi.Strip(m.View()))
	lines, _ := checkLines(sp.checks[0], 80)
	assert.Contains(t, ansi.Strip(strings.Join(lines, " ")), "web [31mxxx")
	assert.NotContains(t, strings.Join(lines, " "), "\x1b[31mxxx")
}

func TestScanPaneTagKeys(t *testing.T) {
	m := scanPaneModel(t, 200, 50)
	sp := m.details.scan
	toPane(m)
	m.Update(key("up"))
	require.True(t, sp.chips)
	assert.Contains(t, ansi.Strip(m.View()), "space open", "the footer says what the keys do")
	for range slices.Index(sp.controls(), "scan-menu:state") {
		m.Update(key("right"))
	}
	m.Update(key(" "))
	require.Equal(t, "state", sp.menu, "space opens the dropdown")
	view := ansi.Strip(m.View())
	assert.Contains(t, view, "[x] Failed")
	assert.Contains(t, view, "[ ] Passed")
	for i, it := range sp.menuItems() {
		if strings.Contains(it.label, "Passed") {
			for range i {
				m.Update(key("down"))
			}
		}
	}
	m.Update(key(" "))
	assert.True(t, sp.on[tagState+"passed"])
	assert.Contains(t, ansi.Strip(m.View()), "State: 3 of ", "more than two: a count")
	m.Update(key("esc"))
	assert.Empty(t, sp.menu, "esc closes the dropdown")
	assert.True(t, sp.chips, "and the keys stay on the controls")
	m.Update(key("down"))
	assert.False(t, sp.chips)
	m.Update(key("g"))
	assert.True(t, sp.group)
	assert.Contains(t, ansi.Strip(m.View()), "MONDOO LINUX SECURITY (", "grouped by policy")
}

// Enter (or a second tap) opens a check in the pane: what it found, why,
// the fix and its MQL; ‹ Back or esc goes back to the list where it was.
func TestScanPaneDrillDown(t *testing.T) {
	for _, w := range []int{200, 49} {
		m := scanPaneModel(t, w, 45)
		sp := m.details.scan
		toPane(m)
		m.Update(key("down"))
		m.Update(key("enter"))
		require.GreaterOrEqual(t, sp.check, 0, "%d", w)
		view := ansi.Strip(m.View())
		assert.Contains(t, view, "Findings › ", "%d: the check is the last crumb", w)
		assert.Contains(t, view, "DESCRIPTION", "%d", w)
		assert.Contains(t, view, sp.checks[sp.check].Title()[:20], "%d", w)
		// the MQL first, as a code block with Copy, then the result
		lines := plainLines(paneText(m))
		at := func(s string) int {
			return slices.IndexFunc(lines, func(l string) bool { return strings.Contains(l, s) })
		}
		assert.Less(t, at("MQL"), at("DESCRIPTION"), "%d", w)
		assert.Contains(t, lines[at("MQL")], "Copy", "%d", w)
		framed(t, "a check in the pane", m)
		m.Update(key("esc"))
		assert.Equal(t, -1, sp.check, "%d", w)
		assert.Equal(t, 1, m.details.cur, "%d: back where it was", w)

		paneTap(t, m, "details-line:0")
		paneTap(t, m, "details-line:0")
		require.Equal(t, 0, sp.check, "%d: a second tap opens it", w)
		paneTap(t, m, "scan-crumb:1")
		assert.Equal(t, -1, sp.check, "%d: the Findings crumb", w)

		// ask about the open check: it is the chat's finding
		toPane(m)
		m.Update(key("enter"))
		require.Equal(t, 0, sp.check, "%d", w)
		m.Update(key("a"))
		require.NotNil(t, m.agent.finding, "%d", w)
		assert.Equal(t, sp.checks[0].Title(), m.agent.finding.Title())
	}
}

// On a phone the pane is the whole screen and the tags wrap.
func TestScanPanePhone(t *testing.T) {
	m := scanPaneModel(t, 49, 45)
	assert.False(t, m.paneSplit())
	lines := plainLines(m.View())
	assert.Contains(t, lines[0]+lines[1], "‹ Back", "the pane's header first")
	filters := 0
	for _, l := range lines {
		if strings.Contains(l, "Policy: All ▾") || strings.Contains(l, "Severity: All ▾") || strings.Contains(l, "Export ▾") {
			filters++
		}
	}
	assert.GreaterOrEqual(t, filters, 2, "the filters wrap")
	framed(t, "phone", m)
}

// Every Results › opens the pane on its scan: the step, the session's
// list on home, /results, a finished scan's offer and ctrl+r. (The chip's
// menu and the agent's show are in progress_test and host_test.)
func TestResultsOpenThePane(t *testing.T) {
	m := scanPaneModel(t, 200, 50)
	id := m.details.scan.id
	require.NotZero(t, id, "the step")
	m.closeDetails()

	m.Update(m.homeAct("open-scan", id)())
	assert.Equal(t, id, shownResults(m), "the session's list on home")
	m.closeDetails()

	runLine(m, "/results")
	assert.Equal(t, id, shownResults(m), "/results")
	m.closeDetails()

	m.finished(id)
	require.NotEmpty(t, m.agent.offers)
	drive(m, m.takeOffer(0))
	assert.Equal(t, id, shownResults(m), "a finished scan's offer")
	m.closeDetails()

	m.focusPane(false)
	m.agent.input = ""
	m.Update(key("ctrl+r"))
	assert.Equal(t, id, shownResults(m), "ctrl+r")
}

// The dropdowns overlay the list, as the completion popup does: nothing
// under them moves, and the boxes line up at every width.
func TestScanPaneDropdowns(t *testing.T) {
	for _, w := range []int{200, 120, 80, 49} {
		m := scanPaneModel(t, w, 45)
		sp := m.details.scan
		before := plainLines(m.View())
		for _, menu := range []string{"state", "sev", "export"} {
			paneTap(t, m, "scan-menu:"+menu)
			require.Equal(t, menu, sp.menu, "%d", w)
			after := plainLines(m.View())
			require.Len(t, after, len(before))
			framed(t, "dropdown "+menu, m)
			// what is not under the dropdown stays where it was
			for _, y := range []int{0, 1, len(before) - 2} {
				assert.Equal(t, before[y], after[y], "%d %s: line %d", w, menu, y)
			}
			paneTap(t, m, "scan-menu:"+menu) // its button again closes it
			assert.Empty(t, sp.menu, "%d", w)
		}
		// Export ▾: a format is one pick, then the confirm
		paneTap(t, m, "scan-menu:export")
		paneTap(t, m, "scan-pick:1")
		assert.Empty(t, sp.menu)
		assert.Contains(t, ansi.Strip(m.View()), "CSV file", "%d", w)
	}
}

// The pane starts with what cnspec says about the scan, under its title.
func TestScanPaneSummary(t *testing.T) {
	m := scanPaneModel(t, 200, 50)
	e := m.agent.entry(m.details.entry)
	require.NotNil(t, e.scan)
	assert.Contains(t, e.scan.prose, "Grade F (0/100).")
	assert.Contains(t, e.scan.prose, "2 checks failed, all critical")
	assert.Contains(t, e.scan.prose, "Fix first: Ensure secure permissions")
	lines := plainLines(paneText(m))
	i := slices.IndexFunc(lines, func(l string) bool { return strings.Contains(l, "This computer › Findings") })
	require.GreaterOrEqual(t, i, 0)
	assert.Contains(t, lines[i+1], "Grade F (0/100).", "the summary right under the crumbs")
	assert.NotContains(t, paneText(m), "grade F (0) · 2 failed", "no second line of counts")
}

// A finished scan gets a written summary in the chat: cnspec's without an
// agent, the agent's from what cnspec found with one.
func TestScanSummaryInChat(t *testing.T) {
	n := noAgentModel(t, 200, 50)
	fakeScans(t, n)
	homeScan(t, n, streamV1)
	endScan(t, n, doneWith(t, writeReport(t, n)))
	last := n.agent.entries[len(n.agent.entries)-1]
	assert.Equal(t, chatAgent, last.kind)
	assert.Contains(t, last.text, "Grade F (0/100). 2 checks failed, all critical")
	assert.Contains(t, ansi.Strip(n.View()), "Fix first:")

	m, fake := agentModel(t)
	m.Update(tea.WindowSizeMsg{Width: 200, Height: 50})
	fakeScans(t, m)
	homeScan(t, m, streamV1)
	endScan(t, m, doneWith(t, writeReport(t, m)))
	require.NotEmpty(t, fake.prompts)
	p := fake.prompts[len(fake.prompts)-1]
	assert.Contains(t, p, "[cnspec] The scan of This computer finished as scan 1")
	assert.Contains(t, p, "Write the user a short summary")
	assert.Contains(t, p, "Fix first:")
}

// The pane's title is a breadcrumb: the target, Findings, and an open check.
// Tapping a crumb (or backspace and esc) goes up one level; the check's MQL
// block copies by tap or c.
func TestScanPaneCrumbsAndCopy(t *testing.T) {
	for _, w := range []int{200, 49} {
		m := scanPaneModel(t, w, 45)
		sp := m.details.scan
		var copied string
		m.copyText = func(s string) { copied = s }
		toPane(m)
		view := ansi.Strip(m.View())
		for _, gone := range []string{"Scan again", "Output ›", "Ask about this ›", "Copy MQL"} {
			assert.NotContains(t, view, gone, "%d", w)
		}

		m.Update(key("enter"))
		require.GreaterOrEqual(t, sp.check, 0, "%d", w)
		c := sp.checks[sp.check]
		lines := plainLines(paneText(m))
		at := func(s string) int {
			return slices.IndexFunc(lines, func(l string) bool { return strings.Contains(l, s) })
		}
		assert.Less(t, at("MQL"), at("DESCRIPTION"), "%d: the MQL first", w)
		if r := at("RESULT"); r >= 0 {
			assert.Less(t, at("MQL"), r, "%d", w)
			assert.Less(t, r, at("DESCRIPTION"), "%d: the result before the description", w)
		}

		assert.NotContains(t, paneText(m), "[38;", "%d: the meta line's styles stay escapes", w)
		assert.Contains(t, paneText(m), "FAIL · CRITICAL", "%d: state and severity under the title", w)
		paneTap(t, m, "scan-copy")
		assert.Equal(t, strings.TrimSpace(reportdoc.QueryMql(c.Query)), copied, "%d: Copy on the block", w)
		assert.Contains(t, m.flash, "copied", "%d", w)
		copied = ""
		m.Update(key("c"))
		assert.NotEmpty(t, copied, "%d: c copies too", w)

		m.Update(key("backspace"))
		assert.Equal(t, -1, sp.check, "%d: backspace goes up to Findings", w)
		m.Update(key("enter"))
		paneTap(t, m, "scan-crumb:1")
		assert.Equal(t, -1, sp.check, "%d: the Findings crumb", w)
		paneTap(t, m, "scan-crumb:0")
		assert.Nil(t, m.details, "%d: the target crumb closes the pane", w)
	}
}

// Policies filter through a dropdown with counts, like State and Severity;
// Export ▾ sits on the same row, at the right.
func TestScanPanePolicyMenu(t *testing.T) {
	m := scanPaneModel(t, 200, 45)
	toPane(m)
	lines := plainLines(paneText(m))
	row := slices.IndexFunc(lines, func(l string) bool { return strings.Contains(l, "Policy: All ▾") })
	require.GreaterOrEqual(t, row, 0)
	for _, s := range []string{"State: ", "Severity: ", "Export ▾"} {
		assert.Contains(t, lines[row], s, "one filter row")
	}
	assert.Greater(t, strings.Index(lines[row], "Export ▾"), strings.Index(lines[row], "Severity: ")+20, "Export at the right")

	paneTap(t, m, "scan-menu:policy")
	view := ansi.Strip(m.View())
	assert.Regexp(t, `\[ \] Linux Security +\d+`, view, "each policy with its count")
	pickIn(t, m, "policy", tagPolicy+"Mondoo Linux Security")
	assert.Contains(t, ansi.Strip(m.View()), "Policy: Linux Security ▾")
}
