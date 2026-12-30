// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

// Package pickers suggests values for form fields from this machine's own
// configuration files: ssh hosts, AWS profiles, kube contexts, docker contexts
// and gcloud projects. It only reads files; it runs no commands and makes no
// network calls, so a form opens instantly.
package pickers

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

// Env is where the pickers look: a home directory and the environment.
type Env struct {
	Home   string
	Getenv func(string) string
}

// Local is this user's environment.
func Local() Env {
	home, _ := os.UserHomeDir()
	return Env{Home: home, Getenv: os.Getenv}
}

// Values returns the suggestions for a picker id (see forms.Sources), the
// current or default entry first.
func (e Env) Values(source string) []string {
	var out []string
	switch source {
	case "ssh.host":
		out = e.sshHosts()
	case "aws.profile":
		out = e.awsProfiles()
	case "k8s.context":
		out = e.kubeContexts()
	case "docker.context":
		out = e.dockerContexts()
	case "gcp.project":
		out = e.gcpProjects()
	}
	return dedupe(out)
}

func (e Env) path(env string, def ...string) string {
	if p := e.Getenv(env); p != "" {
		return p
	}
	return filepath.Join(append([]string{e.Home}, def...)...)
}

// lines reads a file line by line, trimmed, skipping blanks and comments.
func lines(path string) []string {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	var out []string
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if l := strings.TrimSpace(sc.Text()); l != "" && !strings.HasPrefix(l, "#") && !strings.HasPrefix(l, ";") {
			out = append(out, l)
		}
	}
	return out
}

// sshHosts lists the Host aliases in ~/.ssh/config, without patterns.
func (e Env) sshHosts() []string {
	var out []string
	for _, l := range lines(filepath.Join(e.Home, ".ssh", "config")) {
		f := strings.Fields(l)
		if len(f) < 2 || !strings.EqualFold(f[0], "host") {
			continue
		}
		for _, h := range f[1:] {
			if !strings.ContainsAny(h, "*?!") {
				out = append(out, h)
			}
		}
	}
	return out
}

// sections returns the [names] of an ini file.
func sections(path string) []string {
	var out []string
	for _, l := range lines(path) {
		if strings.HasPrefix(l, "[") && strings.HasSuffix(l, "]") {
			out = append(out, strings.TrimSpace(l[1:len(l)-1]))
		}
	}
	return out
}

func (e Env) awsProfiles() []string {
	var out []string
	for _, s := range sections(e.path("AWS_CONFIG_FILE", ".aws", "config")) {
		if s == "default" {
			out = append(out, s)
		} else if name, ok := strings.CutPrefix(s, "profile "); ok {
			out = append(out, strings.TrimSpace(name))
		}
	}
	out = append(out, sections(e.path("AWS_SHARED_CREDENTIALS_FILE", ".aws", "credentials"))...)
	if i := slices.Index(out, "default"); i > 0 {
		out = append([]string{"default"}, slices.Delete(out, i, i+1)...)
	}
	return out
}

func (e Env) kubeContexts() []string {
	files := filepath.SplitList(e.Getenv("KUBECONFIG"))
	if len(files) == 0 {
		files = []string{filepath.Join(e.Home, ".kube", "config")}
	}
	var current string
	var out []string
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		var cfg struct {
			Current  string `yaml:"current-context"`
			Contexts []struct {
				Name string `yaml:"name"`
			} `yaml:"contexts"`
		}
		if yaml.Unmarshal(raw, &cfg) != nil {
			continue
		}
		if current == "" {
			current = cfg.Current
		}
		for _, c := range cfg.Contexts {
			out = append(out, c.Name)
		}
	}
	return first(current, out)
}

func (e Env) dockerContexts() []string {
	dir := e.path("DOCKER_CONFIG", ".docker")
	var cfg struct {
		Current string `json:"currentContext"`
	}
	if raw, err := os.ReadFile(filepath.Join(dir, "config.json")); err == nil {
		_ = json.Unmarshal(raw, &cfg)
	}
	out := []string{"default"}
	metas, _ := filepath.Glob(filepath.Join(dir, "contexts", "meta", "*", "meta.json"))
	for _, m := range metas {
		var meta struct{ Name string }
		if raw, err := os.ReadFile(m); err == nil && json.Unmarshal(raw, &meta) == nil && meta.Name != "" {
			out = append(out, meta.Name)
		}
	}
	slices.Sort(out[1:])
	return first(cfg.Current, out)
}

func (e Env) gcpProjects() []string {
	dir := e.Getenv("CLOUDSDK_CONFIG")
	if dir == "" {
		dir = filepath.Join(e.Home, ".config", "gcloud")
		if appdata := e.Getenv("APPDATA"); runtime.GOOS == "windows" && appdata != "" {
			dir = filepath.Join(appdata, "gcloud")
		}
	}
	active := "default"
	if l := lines(filepath.Join(dir, "active_config")); len(l) > 0 {
		active = l[0]
	}
	var current string
	var out []string
	configs, _ := filepath.Glob(filepath.Join(dir, "configurations", "config_*"))
	for _, c := range configs {
		section := ""
		for _, l := range lines(c) {
			if strings.HasPrefix(l, "[") {
				section = strings.Trim(l, "[]")
				continue
			}
			k, v, ok := strings.Cut(l, "=")
			if !ok || section != "core" || strings.TrimSpace(k) != "project" {
				continue
			}
			v = strings.TrimSpace(v)
			out = append(out, v)
			if filepath.Base(c) == "config_"+active {
				current = v
			}
		}
	}
	return first(current, out)
}

// first moves want to the front of list, if it is in it.
func first(want string, list []string) []string {
	if i := slices.Index(list, want); i > 0 {
		return append([]string{want}, slices.Delete(list, i, i+1)...)
	}
	return list
}

func dedupe(in []string) []string {
	var out []string
	for _, s := range in {
		if s != "" && !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	return out
}
