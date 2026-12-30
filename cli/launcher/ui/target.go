// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"context"
	"encoding/json"
	"fmt"
	"net/netip"
	"slices"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"go.mondoo.com/cnspec/cli/launcher/mqlshell"
)

// A target is an open connection: home's chip shows the one everything
// acts on, and the connection menu (connmenu.go) its details, the assets it
// discovered, and what to do with it: scan, MQL, its results, disconnect.
// MQL runs on the asset picked there.

type (
	// openTargetMsg makes a connection the chip's target.
	openTargetMsg struct{ conn *connection }
	// pickedMsg is the asset MQL runs on, after it connected.
	pickedMsg struct {
		conn *connection
		i    int
		err  error
	}
)

// openTarget makes c the chip's target, where everything acts, connects
// it and goes home.
func (m *model) openTarget(c *connection) tea.Cmd {
	c.open = true
	m.shell.active = c
	m.goHome()
	m.syncSession()
	return m.connectConn(c)
}

// connResults is the latest scan of the session made on a connection.
func (m *model) connResults(c *connection) *sessionScan {
	for i := len(m.scans) - 1; i >= 0; i-- {
		if m.scans[i].connID == c.id {
			return &m.scans[i]
		}
	}
	return nil
}

// connScans are the session's scans of a connection, newest first.
func (m *model) connScans(c *connection) []sessionScan {
	var out []sessionScan
	for _, s := range slices.Backward(m.scans) {
		if s.connID == c.id {
			out = append(out, s)
		}
	}
	return out
}

// scanOn tells whether the running scan is of a connection.
func (m *model) scanOn(c *connection) bool {
	return m.scanning() && m.scan.conn == c
}

// pickAsset makes asset i of c the one MQL runs on, connecting to it.
func (m *model) pickAsset(c *connection, i int) tea.Cmd {
	sess := c.session
	return func() tea.Msg {
		return pickedMsg{c, i, sess.Pick(context.Background(), i)}
	}
}

// disconnectMsg closes a connection the user agreed to close.
type disconnectMsg struct{ conn *connection }

// askDisconnect asks before it closes c: its queries and asset details go.
func (m *model) askDisconnect(c *connection) {
	m.confirm("Disconnect from "+c.name()+"?", "Disconnect", func() tea.Msg { return disconnectMsg{c} })
}

// disconnected closes c, and leaves its target view.
func (m *model) disconnected(c *connection) {
	if !slices.Contains(m.shell.conns, c) {
		return
	}
	m.disconnect(c)
	m.note("disconnected from " + c.name())
}

// disconnectCommand is /disconnect: the chip's target, or a connection by
// number or name.
func (m *model) disconnectCommand(args string) tea.Cmd {
	c := m.shell.active
	if args != "" {
		c = m.findConn(args)
	}
	if c == nil {
		m.note(fmt.Sprintf("no connection %q; open ones: %s", args, m.connList()))
		return nil
	}
	m.askDisconnect(c)
	return nil
}

// picked is the asset MQL runs on, once it connected.
func (m *model) picked(msg pickedMsg) tea.Cmd {
	if msg.err != nil {
		m.note(fmt.Sprintf("cannot connect to that asset: %v", msg.err))
		return nil
	}
	m.shell.active = msg.conn
	msg.conn.details = nil
	m.note("MQL runs on " + msg.conn.name())
	m.syncSession()
	if m.screen == screenConn {
		m.closeConnMenu()
	}
	return tea.Batch(m.fetchDetails(msg.conn), m.mqlOn(msg.conn))
}

// scanConn scans a connection's target with the values it was opened
// with, so the user never types them again.
func (m *model) scanConn(c *connection) tea.Cmd {
	cmd := c.cmd
	return func() tea.Msg { return startScanMsg{cmd: cmd} }
}

// detail is one fact about a connected asset, for the target view.
type detail struct{ label, value string }

// detailsMsg are the details of a connection's current asset.
type detailsMsg struct {
	conn    *connection
	asset   int
	details []detail
}

// detailQueries ask the open connection about its asset; a query the asset
// cannot answer is left out.
var detailQueries = []struct{ label, mql string }{
	{"Platform", "asset.title"},
	{"Version", "asset.version"},
	{"Architecture", "asset.arch"},
	{"Hostname", "os.hostname"},
	{"Kernel", "kernel.info['version']"},
	{"IPs", "network.interfaces { ips { ip } }"},
}

// assetDetails asks the session about its current asset.
func assetDetails(ctx context.Context, s *mqlshell.Session) []detail {
	var out []detail
	rule := mqlshell.UserRule()
	for _, q := range detailQueries {
		res, err := s.Run(ctx, q.mql, rule)
		if err != nil {
			continue
		}
		var v any
		if json.Unmarshal([]byte(res.JSON), &v) != nil {
			continue
		}
		var val string
		if q.label == "IPs" {
			val = ipList(v)
		} else if str, ok := v.(string); ok {
			val = strings.TrimSpace(str)
		}
		if val != "" {
			out = append(out, detail{q.label, val})
		}
	}
	return out
}

// ipList are the addresses in a result, without loopback and link-local
// ones, at most four.
func ipList(v any) string {
	var ips []string
	var walk func(any)
	walk = func(v any) {
		switch v := v.(type) {
		case []any:
			for _, x := range v {
				walk(x)
			}
		case map[string]any:
			if ip, ok := v["ip"].(string); ok {
				if a, err := netip.ParseAddr(ip); err == nil && !a.IsLoopback() && !a.IsLinkLocalUnicast() && !slices.Contains(ips, ip) {
					ips = append(ips, ip)
				}
			}
			for _, x := range v {
				walk(x)
			}
		}
	}
	walk(v)
	if len(ips) > 4 {
		return strings.Join(ips[:4], ", ") + fmt.Sprintf(" +%d more", len(ips)-4)
	}
	return strings.Join(ips, ", ")
}

// fetchDetails asks for the details of a connection's current asset.
func (m *model) fetchDetails(c *connection) tea.Cmd {
	sess := c.session
	if sess == nil {
		return nil
	}
	get := m.shell.details
	if get == nil {
		get = assetDetails
	}
	i := sess.Current()
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), mqlshell.DefaultTimeout)
		defer cancel()
		return detailsMsg{c, i, get(ctx, sess)}
	}
}
