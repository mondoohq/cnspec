// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"os"
	"os/exec"
	"strings"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
)

// /login signs in to Mondoo Platform: in the browser, where cnspec login
// takes over the terminal until it is done, or with a registration token
// typed into a secret field. The token goes to cnspec login in its
// environment, never on a command line, in the dock or to the agent.

// loginState is the sign-in screen.
type loginState struct {
	from  screen
	focus int // 0 browser, 1 token, 2 sign in, 3 cancel
	token textinput.Model
	hits  []hit
	err   string
}

func (m *model) openLogin() tea.Cmd {
	ti := textinput.New()
	ti.EchoMode, ti.EchoCharacter = textinput.EchoPassword, '•'
	ti.Placeholder = "paste a registration token"
	ti.Prompt = ""
	from := m.screen
	if from == screenForm || from == screenLogin || from == screenConn {
		from = screenHome
	}
	m.login = loginState{from: from, token: ti}
	m.screen, m.dockFocus = screenLogin, false
	m.agent.expanded = false
	return nil
}

func (m *model) closeLogin() {
	m.login.token.SetValue("")
	m.screen = m.login.from
}

// loginBrowser hands the terminal to cnspec login and comes back when it
// is done.
func (m *model) loginBrowser() tea.Cmd {
	self, err := os.Executable()
	if err != nil {
		self = os.Args[0]
	}
	m.closeLogin()
	c := exec.Command(self, "login")
	c.Env = append(os.Environ(), "MONDOO_AUTO_UPDATE=false")
	return tea.ExecProcess(c, func(err error) tea.Msg {
		out := "not signed in"
		if signedIn() {
			out = "signed in to " + scope()
		}
		return cliDoneMsg{title: "cnspec login", out: out, err: err}
	})
}

// loginToken registers cnspec with the typed token.
func (m *model) loginToken() tea.Cmd {
	token := strings.TrimSpace(m.login.token.Value())
	if token == "" {
		m.login.err = "paste a registration token, or open the browser"
		m.login.focus = 1
		return nil
	}
	m.closeLogin()
	m.note("signing in with the registration token…")
	return runCLI("cnspec login", []string{"login"}, []string{"MONDOO_REGISTRATION_TOKEN=" + token})
}

func (m *model) loginScreen() string {
	w, h := m.frameSize()
	m.sizeFlags()
	compact := small(w, h)
	head := m.header(w, compact, "Sign in", []string{homeCrumb, "Sign in"},
		styleDim.Render("Mondoo Platform keeps your results and runs your space's policies"))
	p := newPanel(w)
	p.wrap("Sign in to Mondoo Platform", styleTitle.Render, "")
	p.add("")
	p.wrap("In the browser: cnspec opens it and you approve the sign-in there.", styleStrong.Render, "")
	p.buttons(m.login.focus, true, []struct{ label, act string }{{"Open the browser", "browser"}})
	p.add("")
	p.wrap("Or register this machine with a registration token (Space › Settings › Registration Token):", styleStrong.Render, "")
	m.login.token.Width = max(min(p.inner-4, 60), 10)
	mark := styleDim.Render("› ")
	if m.login.focus == 1 {
		mark = styleAccent.Render("› ")
	}
	p.tap(0, p.inner, "token")
	p.add(mark + m.login.token.View())
	if m.login.err != "" {
		p.wrap(m.login.err, styleWarn.Render, "")
	}
	p.add("")
	p.buttons(m.login.focus-2, false, []struct{ label, act string }{{"Sign in", "sign"}, {"Cancel", "cancel"}})
	keys := []keyHelp{{"tab", "next", 10}, {"enter", "choose", 9}, {"esc", "cancel", 8}}
	lines, hits := p.draw(head, w, h, "Sign in", true, footerShown(h), compact, keys, 0)
	m.login.hits = hits
	return strings.Join(lines, "\n")
}

func (m *model) loginFocus(i int) {
	m.login.focus = (i + 4) % 4
	if m.login.focus == 1 {
		m.login.token.Focus()
	} else {
		m.login.token.Blur()
	}
}

func (m *model) loginKey(k tea.KeyMsg) tea.Cmd {
	m.login.err = ""
	switch k.String() {
	case "tab", "down":
		m.loginFocus(m.login.focus + 1)
		return nil
	case "shift+tab", "up":
		m.loginFocus(m.login.focus - 1)
		return nil
	case "enter":
		switch m.login.focus {
		case 0:
			return m.loginBrowser()
		case 1, 2:
			return m.loginToken()
		default:
			m.closeLogin()
			return nil
		}
	}
	if m.login.focus == 1 {
		var cmd tea.Cmd
		m.login.token, cmd = m.login.token.Update(k)
		return cmd
	}
	if k.String() == "/" { // the commands, from the screen under it
		m.closeLogin()
		return m.typeInDock("/")
	}
	return nil
}

func (m *model) loginMouse(msg tea.MouseMsg) tea.Cmd {
	if !isClick(msg) {
		return nil
	}
	h, _ := hitAt(m.login.hits, msg.X, msg.Y)
	switch h.act {
	case "browser":
		return m.loginBrowser()
	case "token":
		m.loginFocus(1)
	case "sign":
		return m.loginToken()
	case "cancel":
		m.closeLogin()
	}
	return nil
}
