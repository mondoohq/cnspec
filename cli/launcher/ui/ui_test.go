// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mondoo.com/cnspec/cli/launcher/forms"
)

func connector(t *testing.T, name string) forms.Connector {
	c, err := forms.Lookup(forms.Catalog(forms.Embedded()), name)
	require.NoError(t, err)
	return c
}

// set fills a field by label or flag.
func set(t *testing.T, f *formModel, name, value string) {
	for i, fd := range f.fields {
		if fd.Label == name || fd.Flag == name {
			f.values[i] = value
			return
		}
	}
	t.Fatalf("no field %q", name)
}

func build(t *testing.T, f *formModel) command {
	cmd, err := buildCommand(f.conn, f.fields, f.values, f.visible)
	require.NoError(t, err)
	return cmd
}

func TestBuildCommand(t *testing.T) {
	t.Run("selector emits nothing and hides the other branch", func(t *testing.T) {
		f := newForm(connector(t, "k8s"), nil)
		set(t, f, "context", "prod")
		set(t, f, "manifest path", "ignored.yaml")
		assert.Equal(t, []string{"scan", "k8s", "--context", "prod"}, build(t, f).argv())

		set(t, f, "what to scan", "manifest file")
		assert.Equal(t, []string{"scan", "k8s", "ignored.yaml"}, build(t, f).argv())
	})

	t.Run("special values travel in the environment", func(t *testing.T) {
		f := newForm(connector(t, "docker"), nil)
		set(t, f, "docker context", "colima")
		set(t, f, "reference", "ubuntu:24.04")
		set(t, f, "sudo", "true")
		cmd := build(t, f)
		assert.Equal(t, []string{"scan", "docker", "ubuntu:24.04", "--sudo=true"}, cmd.argv())
		assert.Equal(t, []string{"DOCKER_CONTEXT=colima"}, cmd.env)
	})

	t.Run("secrets stay off the command line", func(t *testing.T) {
		f := newForm(connector(t, "ssh"), nil)
		set(t, f, "user@host", "root@10.0.0.1")
		set(t, f, "password", "hunter2")
		cmd := build(t, f)
		assert.True(t, cmd.secrets)
		assert.NotContains(t, cmd.argv(), "hunter2")
		assert.Equal(t, []byte("hunter2"), cmd.typed["password"].Value)
	})

	t.Run("required fields", func(t *testing.T) {
		f := newForm(connector(t, "ssh"), nil)
		_, err := buildCommand(f.conn, f.fields, f.values, f.visible)
		assert.EqualError(t, err, "user@host is required")
	})
}

func key(s string) tea.KeyMsg {
	switch s {
	case "down":
		return tea.KeyMsg{Type: tea.KeyDown}
	case "right":
		return tea.KeyMsg{Type: tea.KeyRight}
	case "enter":
		return tea.KeyMsg{Type: tea.KeyEnter}
	case "esc":
		return tea.KeyMsg{Type: tea.KeyEsc}
	case "ctrl+r":
		return tea.KeyMsg{Type: tea.KeyCtrlR}
	}
	return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s)}
}

func TestForm(t *testing.T) {
	f := newForm(connector(t, "k8s"), func(source string) []string {
		if source == "k8s.context" {
			return []string{"dev", "prod"}
		}
		return nil
	})
	assert.Equal(t, 0, f.cursor)
	f.Update(key("down")) // skips the hidden manifest path
	assert.Equal(t, "context", f.fields[f.cursor].Flag)
	f.Update(key("right"))
	f.Update(key("right"))
	assert.Equal(t, "prod", f.input.Value(), "picker values cycle")
	assert.Contains(t, f.View(80), "cluster")

	msg := f.Update(key("ctrl+r"))()
	require.IsType(t, startScanMsg{}, msg)
	assert.Equal(t, []string{"scan", "k8s", "--context", "prod"}, msg.(startScanMsg).cmd.argv())
}

func TestModel(t *testing.T) {
	m := newModel(forms.Catalog(forms.Embedded()), Options{})
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 40})
	assert.Contains(t, m.View(), "pick what to scan")

	m.Update(key("enter"))
	require.Equal(t, screenForm, m.screen)
	assert.Contains(t, m.View(), m.form.conn.Name)
	m.Update(key("esc"))
	assert.Equal(t, screenList, m.screen)
}
