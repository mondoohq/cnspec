// Copyright Mondoo, Inc. 2024, 2027
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	tea "github.com/charmbracelet/bubbletea"
	"go.mondoo.com/cnspec/cli/launcher/agent"
	"go.mondoo.com/cnspec/cli/launcher/mqlshell"
	"go.mondoo.com/cnspec/internal/requirements"
	"go.mondoo.com/cnspec/policy"
)

// host is the launcher as cnspec's tools see it. The tools run on the MCP
// bridge's goroutines, so it talks to the UI through messages.
type host struct {
	mu   sync.Mutex
	send func(tea.Msg)
	catalogState
	report   *policy.ReportCollection
	scans    []agent.Scan
	scanning bool
	list     requirements.List // has its own lock
}

// Scans are the session's scans, oldest first.
func (h *host) Scans() []agent.Scan {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.scans)
}

func (h *host) setScans(s []agent.Scan) {
	h.mu.Lock()
	h.scans = s
	h.mu.Unlock()
}

// showRequestMsg is the agent asking to show results; the UI answers on
// reply.
type showRequestMsg struct {
	view  agent.View
	reply chan error
}

// Show asks the UI to put a check (or the results) in the chat as a
// finding; it never opens by itself.
func (h *host) Show(v agent.View) error {
	err, failed := request(context.Background(), h, "show results", 5*time.Second,
		func(reply chan error) tea.Msg { return showRequestMsg{view: v, reply: reply} })
	return cmp.Or(failed, err)
}

func (h *host) Scanning() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.scanning
}

// setScanning marks a scan as running, which drops the last results.
func (h *host) setScanning(on bool) {
	h.mu.Lock()
	h.scanning = on
	if on {
		h.report = nil
	}
	h.mu.Unlock()
}

func (h *host) Propose(p agent.Proposal) error {
	send := h.sender()
	if send == nil {
		return fmt.Errorf("cnspec cannot show the form right now")
	}
	if p.Current {
		send(agentScanMsg{reason: p.Reason})
		return nil
	}
	if !slices.Contains(h.modeConnectors(p.Mode), p.Connector.Name) && p.Mode != "scan" && p.Mode != "connect" && p.Mode != "" {
		return fmt.Errorf("%s cannot run on %s; it runs on: %s", p.Mode, p.Connector.Name, strings.Join(h.modeConnectors(p.Mode), ", "))
	}
	bundles, err := h.bundles(p.Policies)
	if err != nil {
		return err
	}
	for k, v := range p.Values {
		if strings.ContainsFunc(v, func(r rune) bool { return unicode.IsControl(r) || hiddenRune(r) }) {
			return fmt.Errorf("the value of %q has line breaks or characters that do not show: the user could not review it", k)
		}
	}
	send(agentFormMsg{openFormMsg{conn: p.Connector, values: p.Values, reason: strings.Join(strings.Fields(clean(p.Reason)), " "), byAgent: true, connect: p.Connect(), mode: p.Mode, bundles: bundles}})
	return nil
}

// agentFormMsg is a form the agent's scan tool proposes: it waits in the
// dock as an offer until the user opens it.
type agentFormMsg struct{ openFormMsg }

// agentScanMsg is the agent offering a scan of the current target: it
// waits in the dock as an offer, and scans the chip's target when tapped.
type agentScanMsg struct{ reason string }

// closeRequestMsg is the agent asking to close cnspec; the UI answers on
// reply.
type closeRequestMsg struct {
	reason string
	reply  chan error
}

// Close asks the UI whether cnspec may close, and has it close once the
// agent's turn ends.
func (h *host) Close(reason string) error {
	err, failed := request(context.Background(), h, "close", 5*time.Second,
		func(reply chan error) tea.Msg { return closeRequestMsg{reason: reason, reply: reply} })
	if errors.Is(failed, errNoAnswer) {
		return fmt.Errorf("%w; it stays open", failed)
	}
	return cmp.Or(failed, err)
}

func (h *host) Report() *policy.ReportCollection {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.report
}

func (h *host) setReport(c *policy.ReportCollection) {
	h.mu.Lock()
	h.report = c
	h.mu.Unlock()
}

// sender is how the host reaches the UI; nil before it runs.
func (h *host) sender() func(tea.Msg) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.send
}

// errNoAnswer is a request the UI did not answer in time.
var errNoAnswer = errors.New("cnspec did not answer")

// request sends the UI the request msg builds around a reply channel and
// waits for the reply, ctx or wait; what is what the request does, for
// when no UI runs ("show results").
func request[R any](ctx context.Context, h *host, what string, wait time.Duration, msg func(chan R) tea.Msg) (R, error) {
	var none R
	send := h.sender()
	if send == nil {
		return none, fmt.Errorf("cnspec cannot %s right now", what)
	}
	reply := make(chan R, 1)
	send(msg(reply))
	select {
	case r := <-reply:
		return r, nil
	case <-ctx.Done():
		return none, ctx.Err()
	case <-time.After(wait):
		return none, errNoAnswer
	}
}

// Query runs the agent's MQL in the UI, where the user sees it.
func (h *host) Query(ctx context.Context, mql, asset, conn string) (string, error) {
	return h.query(ctx, queryRequestMsg{mql: mql, asset: asset, conn: conn})
}

// query asks the UI to run MQL; connecting, or the user's approval, can
// take a while.
func (h *host) query(ctx context.Context, req queryRequestMsg) (string, error) {
	r, err := h.run(ctx, req)
	if err != nil {
		return "", err
	}
	return r.out, r.err
}

func (h *host) run(ctx context.Context, req queryRequestMsg) (queryReply, error) {
	return request(ctx, h, "run queries", mqlshell.DefaultTimeout+10*time.Minute,
		func(reply chan queryReply) tea.Msg { req.reply = reply; return req })
}
