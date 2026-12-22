// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mondoo.com/cnspec/cli/launcher/agent"
	"go.mondoo.com/cnspec/policy"
)

// A policy bundle over the limit is an error, not a bundle cut short.
func TestFetchBundleLimit(t *testing.T) {
	small := "policies:\n- uid: tiny\n  name: Tiny\n"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/big" {
			_, _ = w.Write([]byte(small + "# " + strings.Repeat("x", maxBundle) + "\n"))
			return
		}
		_, _ = w.Write([]byte(small))
	}))
	defer srv.Close()
	b, err := fetchBundle(t.Context(), srv.URL+"/small")
	require.NoError(t, err)
	require.Len(t, b.Policies, 1)
	_, err = fetchBundle(t.Context(), srv.URL+"/big")
	assert.ErrorContains(t, err, "is over 16 MB")
}

// A log line cut for length keeps its "…", so the user sees it was cut.
func TestScrubLinesKeepsCut(t *testing.T) {
	long := strings.Repeat("word ", 100)
	got := strings.Split(scrubLines("token=hunter2\n"+long), "\n")
	assert.Equal(t, "token= ••••", got[0])
	assert.True(t, strings.HasSuffix(got[1], "…"))
}

var testModes = map[string][]string{
	"vuln": {"local", "ssh", "container"}, "sbom": {"local", "ssh", "container"},
	"aibom": {"local", "aws"}, "discover": {"aws", "k8s", "local"},
}

// cliModel is a model with the modes, fake scans and shell, and fake
// cnspec commands that record their arguments and environment.
func cliModel(t *testing.T) (*model, *[][]string) {
	m, _ := slashModel(t)
	m.opts.Modes = testModes
	m.setAgent(m.agent)
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 45})
	fakeShell(t, m)
	fakeScans(t, m)
	var ran [][]string
	prev := runCLI
	runCLI = func(title string, args, env []string) tea.Cmd {
		return func() tea.Msg {
			ran = append(ran, append(append([]string{}, args...), env...))
			return cliDoneMsg{title: title, out: "ok: " + strings.Join(args, " ")}
		}
	}
	t.Cleanup(func() { runCLI = prev })
	m.agent.host.lookup = func(_ context.Context, req *policy.DefaultPoliciesReq) ([]string, error) {
		return []string{"https://registry.example/" + req.Platform + "/mondoo-linux-security.mql.yaml",
			"https://registry.example/" + req.Platform + "/mondoo-edr-policy.mql.yaml"}, nil
	}
	return m, &ran
}

// finish ends the running scan with what it printed.
func finish(m *model, printed string) {
	m.scan.out = &runOutput{}
	_, _ = m.scan.out.Write([]byte(printed))
	m.Update(scanDoneMsg{run: m.scan})
}

func TestModeCommands(t *testing.T) {
	for _, mode := range []string{"vuln", "sbom", "aibom", "discover"} {
		t.Run(mode, func(t *testing.T) {
			m, _ := cliModel(t)
			m.screen = screenHome // the chip's target, this computer
			runLine(m, "/"+mode)
			require.Equal(t, screenForm, m.screen)
			assert.Contains(t, ansi.Strip(m.View()), modes[mode].button)
			_, cmd := m.Update(key("ctrl+r"))
			_, next := m.Update(cmd())
			m.Update(next())
			toProgress(t, m)
			assert.Equal(t, []string{mode, "local"}, m.scan.argv[:2])
			finish(m, "NAME     VERSION\nopenssl  3.0.13\n")
			require.Equal(t, screenOutput, m.screen)
			view := ansi.Strip(m.View())
			assert.Contains(t, view, "openssl  3.0.13")
			assert.Contains(t, view, modes[mode].title)

			// the agent reads it; the session lists it
			out, err := callTool(t, m, "findings", `{"action":"output"}`)
			require.NoError(t, err)
			assert.Contains(t, out, "openssl  3.0.13")
			assert.Contains(t, out, `"mode":"`+mode+`"`)
			m.Update(key("esc"))
			m.clearChat() // an empty chat lists the session's scans
			assert.Contains(t, ansi.Strip(m.View()), modes[mode].short+" · 2 lines")
		})
	}
}

func TestModeNotSupported(t *testing.T) {
	m, _ := cliModel(t)
	runLine(m, "/sbom k8s")
	assert.Equal(t, screenHome, m.screen)
	assert.Regexp(t, "sbom does not run on Kubernetes[^;]*; it runs on local, ssh, container", dockText(m))
	_, err := callTool(t, m, "scan", `{"connector":"k8s","mode":"sbom"}`)
	assert.ErrorContains(t, err, "sbom cannot run on k8s; it runs on: local, ssh, container")
	runLine(m, "/vuln nope")
	assert.Contains(t, dockText(m), `no target "nope"`)
}

// The agent's policies narrow a scan to their bundles.
func TestScanWithPolicies(t *testing.T) {
	m, _ := cliModel(t)
	out, err := callTool(t, m, "search", `{"searchType":"policy"}`)
	require.NoError(t, err)
	assert.Contains(t, out, `"uid":"mondoo-edr-policy","source":"default for ubuntu 24.04"`)
	assert.NotContains(t, dockText(m), "asset {", "cnspec's own query stays out of the dock")

	_, err = callTool(t, m, "scan", `{"connector":"local","policies":["mondoo-edr-policy"]}`)
	require.NoError(t, err)
	openOffer(t, m)
	require.Equal(t, screenForm, m.screen)
	_, next := m.Update(m.form.submit()())
	m.Update(next())
	toProgress(t, m)
	assert.Equal(t, []string{"scan", "local", "--policy-bundle", "https://registry.example/ubuntu/mondoo-edr-policy.mql.yaml"}, m.scan.argv[:4])
	_, err = callTool(t, m, "scan", `{"connector":"local","policies":["nope"]}`)
	assert.ErrorContains(t, err, `no policy "nope"`)

	m.Update(policiesMsg{refs: []agent.PolicyRef{{UID: "mondoo-edr-policy", Source: "default for ubuntu 24.04"}}})
	assert.Contains(t, dockText(m), "a scan of This computer runs (default for ubuntu 24.04):\n  mondoo-edr-policy")
}

func TestProvidersCommand(t *testing.T) {
	m, ran := cliModel(t)
	runLine(m, "/providers")
	assert.Contains(t, dockText(m), "installed providers:")

	runLine(m, "/providers install aws")
	assert.Regexp(t, `Install the aws provider\?[\s\S]*› Cancel ‹`, ansi.Strip(m.View()), "Cancel is focused")
	assert.Empty(t, *ran, "nothing before a tap")
	m.agent.expanded = true
	tap(t, m, "ask-yes")
	assert.Empty(t, *ran, "a tap right as it shows does nothing")
	later()
	drive(m, tap(t, m, "ask-yes"))
	require.Len(t, *ran, 1)
	assert.Equal(t, []string{"providers", "install", "aws"}, (*ran)[0])
	assert.Contains(t, dockText(m), "cnspec providers install aws:\nok: providers install aws")

	// esc cancels; enter presses the focused button, Cancel unless moved
	runLine(m, "/providers update")
	m.Update(key("esc"))
	assert.Contains(t, dockText(m), "Update all providers? · kept as is")
	runLine(m, "/providers update os")
	runLine(m, "")
	assert.Len(t, *ran, 1, "an empty enter never confirms")
	later()
	m.Update(key("y"))
	assert.Len(t, *ran, 1, "no letter confirms")
	m.Update(key("left"))
	_, cmd := m.Update(key("enter"))
	drive(m, cmd)
	require.Len(t, *ran, 2)
	assert.Equal(t, []string{"providers", "update", "os"}, (*ran)[1])

	runLine(m, "/providers install --evil")
	assert.Contains(t, dockText(m), "which provider?")
	require.Len(t, *ran, 2)
}

func TestStatusVersion(t *testing.T) {
	m, ran := cliModel(t)
	runLine(m, "/version")
	assert.Regexp(t, `cnspec \S+ · not signed in · \d+ providers`, dockText(m))
	runLine(m, "/status")
	assert.Equal(t, [][]string{{"status"}}, *ran)
	assert.Contains(t, dockText(m), "cnspec status:\nok: status")
	runLine(m, "/frameworks")
	assert.Contains(t, dockText(m), "frameworks come from Mondoo Platform: the user signs in with /login")
}

func TestLoginLogout(t *testing.T) {
	m, ran := cliModel(t)
	runLine(m, "/login")
	require.Equal(t, screenLogin, m.screen)
	view := ansi.Strip(m.View())
	assert.Contains(t, view, "Open the browser")
	assert.Contains(t, view, "registration token")
	const token = "not-a-real-registration-token"
	m.Update(key("tab"))
	for _, r := range token {
		m.Update(key(string(r)))
	}
	assert.NotContains(t, ansi.Strip(m.View()), token, "the field hides it")
	m.Update(key("tab"))
	_, cmd := m.Update(key("enter"))
	drive(m, cmd)
	require.Len(t, *ran, 1)
	assert.Equal(t, []string{"login", "MONDOO_REGISTRATION_TOKEN=" + token}, (*ran)[0], "the token goes in the environment")
	assert.NotEqual(t, screenLogin, m.screen)
	assert.NotContains(t, dockText(m), token)
	assert.NotContains(t, ansi.Strip(m.View()), token)
	assert.Empty(t, m.login.token.Value(), "nothing kept")

	prev := signedIn
	signedIn = func() bool { return true }
	t.Cleanup(func() { signedIn = prev })
	runLine(m, "/logout")
	assert.Contains(t, ansi.Strip(m.View()), "Sign out of Mondoo Platform?")
	runLine(m, "")
	require.Len(t, *ran, 1, "an empty enter never signs out")
	later()
	m.Update(key("right"))
	_, cmd = m.Update(key("enter"))
	drive(m, cmd)
	assert.Equal(t, []string{"logout", "--force"}, (*ran)[1])
}

// No agent tool signs in or out, installs providers or writes the config.
func TestAgentCannotChangeCnspec(t *testing.T) {
	m, _ := cliModel(t)
	for _, tl := range agentToolNames(m) {
		for _, bad := range []string{"login", "logout", "install", "provider_", "vault", "config"} {
			assert.NotContains(t, tl, bad)
		}
	}
	out, err := callTool(t, m, "version", `{}`)
	require.NoError(t, err)
	assert.Contains(t, out, `"signed_in":false`)
}

func agentToolNames(m *model) []string {
	var out []string
	for _, tl := range agent.Tools(m.agent.catalog, m.agent.host) {
		out = append(out, tl.Name)
	}
	return out
}

// On a phone the chat fills the screen: the agent's form waits as an offer
// in it, and shows over it once the user taps the offer.
func TestAgentFormOnPhone(t *testing.T) {
	m, _ := cliModel(t)
	m.Update(tea.WindowSizeMsg{Width: 49, Height: 45})
	m.agent.expanded, m.dockFocus = true, true
	_, err := callTool(t, m, "scan", `{"connector":"local","mode":"vuln"}`)
	require.NoError(t, err)
	assert.True(t, m.agent.expanded, "the agent changes nothing on screen")
	m.Update(tap(t, m, "offer")())
	assert.Equal(t, screenForm, m.screen)
	assert.False(t, m.agent.expanded)
	assert.Contains(t, ansi.Strip(m.View()), "▶ Vulnerabilities")
}

// A run that prints nothing keeps the end of its log, which says why.
func TestRunWithoutOutput(t *testing.T) {
	m, _ := cliModel(t)
	runLine(m, "/vuln")
	_, cmd := m.Update(key("ctrl+r"))
	_, next := m.Update(cmd())
	m.Update(next())
	toProgress(t, m)
	m.scan.add("FTL no Mondoo credentials found, so no vulnerabilities were analysed; run `cnspec login` or pass --config <path>")
	finish(m, "")
	require.Equal(t, screenOutput, m.screen)
	assert.Contains(t, ansi.Strip(m.View()), "cnspec printed no result. The end of its log:")
	out, err := callTool(t, m, "findings", `{"action":"output"}`)
	require.NoError(t, err)
	assert.Contains(t, out, "no Mondoo credentials found")
}

// A run the agent proposed tells it when it ends.
func TestAgentRunDone(t *testing.T) {
	m, _ := cliModel(t)
	_, err := callTool(t, m, "scan", `{"connector":"local","mode":"sbom"}`)
	require.NoError(t, err)
	openOffer(t, m)
	require.Equal(t, screenForm, m.screen)
	assert.Contains(t, ansi.Strip(m.View()), "▶ SBOM")
	_, next := m.Update(m.form.submit()())
	m.Update(next())
	toProgress(t, m)
	assert.True(t, m.agentRun)
	finish(m, "openssl 3.0.13\n")
	assert.False(t, m.agentRun)
	assert.Equal(t, screenOutput, m.screen)
	assert.Contains(t, ansi.Strip(m.View()), "Home › This computer › SBOM")
	m.dockFocus = false
	m.Update(key("tab"))
	assert.True(t, m.dockFocus, "tab reaches the dock")
	m.Update(key("r"))
	assert.Equal(t, screenOutput, m.screen, "typing in the dock runs nothing")
}
