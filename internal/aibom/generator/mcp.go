// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package generator

import (
	"net/url"
	"regexp"
	"slices"
	"strings"

	"go.mondoo.com/cnspec/internal/aibom"
)

// mcpServerToAibom converts an MCP server of a coding agent. The os provider masks
// the values of credential flags, headers and environment assignments in the
// arguments. URLs are reduced here to scheme, host and path, because user
// information and query parameters can hold a credential under any name.
func mcpServerToAibom(m CodingAgentMcp) *aibom.McpServer {
	return &aibom.McpServer{
		Name:    m.Name,
		Type:    m.Type,
		Command: m.Command,
		Args:    cleanArgs(m.Args),
		Url:     cleanURL(m.Url),
		HasEnv:  m.HasEnv,
		Purl:    mcpServerToPurl(m),
	}
}

var (
	urlUserinfo = regexp.MustCompile(`([A-Za-z][A-Za-z0-9+.-]*://)[^/?#]*@`)
	urlInText   = regexp.MustCompile(`[A-Za-z][A-Za-z0-9+.-]*://[^\s"']+`)
)

// cleanURL returns the scheme, host and path of a URL. It returns "" for a value
// that does not parse, since it is unknown what such a value holds.
func cleanURL(raw string) string {
	if !strings.Contains(raw, "://") {
		// A bare host and path, or a variable such as ${MCP_URL}.
		if i := strings.IndexAny(raw, "?#"); i >= 0 {
			raw = raw[:i]
		}
		if strings.Contains(raw, "@") {
			return ""
		}
		return raw
	}
	raw = urlUserinfo.ReplaceAllString(raw, "$1")
	if _, err := url.Parse(raw); err != nil {
		return ""
	}
	if i := strings.IndexAny(raw, "?#"); i >= 0 {
		raw = raw[:i]
	}
	return raw
}

// cleanArgs applies cleanURL to every URL in the arguments, such as the endpoint of
// a remote server or the connection string of a database.
func cleanArgs(args []string) []string {
	if len(args) == 0 {
		return args
	}
	out := make([]string, len(args))
	for i, arg := range args {
		out[i] = urlInText.ReplaceAllStringFunc(arg, func(u string) string {
			if clean := cleanURL(u); clean != "" {
				return clean
			}
			return "(redacted)"
		})
	}
	return out
}

var (
	npmPackage   = regexp.MustCompile(`^(?:@([a-z0-9~][a-z0-9._~-]*)/)?([A-Za-z0-9~][A-Za-z0-9._~-]*)(?:@([A-Za-z0-9][A-Za-z0-9.+_-]*))?$`)
	pypiPackage  = regexp.MustCompile(`^([A-Za-z0-9](?:[A-Za-z0-9._-]*[A-Za-z0-9])?)(?:\[[A-Za-z0-9._, -]*\])?(?:(?:==|@)([A-Za-z0-9][A-Za-z0-9.!+_-]*))?$`)
	dockerImage  = regexp.MustCompile(`^((?:[A-Za-z0-9.-]+(?::[0-9]+)?/)?(?:[a-z0-9]+(?:[._-]+[a-z0-9]+)*/)*[a-z0-9]+(?:[._-]+[a-z0-9]+)*)(?::([A-Za-z0-9_][A-Za-z0-9_.-]{0,127}))?(?:@(sha256:[a-f0-9]{64}))?$`)
	purlEscaping = strings.NewReplacer("@", "%40", ":", "%3A", "+", "%2B", "!", "%21")
)

// mcpServerToPurl returns the package URL of the package or image that the command
// of an MCP server runs, or "" if the command does not name one.
func mcpServerToPurl(m CodingAgentMcp) string {
	switch m.Command {
	case "npx", "bunx":
		spec := packageArg(m.Args, []string{"-p", "--package"}, []string{"-y", "--yes", "-q", "--quiet", "--bun"})
		if p := npmPackage.FindStringSubmatch(spec); p != nil {
			name := p[2]
			if p[1] != "" {
				name = "@" + p[1] + "/" + name
			}
			return purl("npm", name, p[3])
		}
	case "uvx", "pipx":
		args := m.Args
		if m.Command == "pipx" && len(args) > 0 && args[0] == "run" {
			args = args[1:]
		}
		spec := packageArg(args, []string{"--from", "--spec"}, []string{"-q", "--quiet", "--isolated", "--no-cache", "--refresh"})
		if p := pypiPackage.FindStringSubmatch(spec); p != nil {
			return purl("pypi", p[1], p[2])
		}
	case "docker":
		if len(m.Args) < 2 || m.Args[0] != "run" {
			return ""
		}
		if p := dockerImage.FindStringSubmatch(dockerRunImage(m.Args[1:])); p != nil {
			version := p[3]
			if version == "" {
				version = p[2]
			}
			return purl("docker", p[1], version)
		}
	}
	return ""
}

func purl(kind, name, version string) string {
	out := "pkg:" + kind + "/" + purlEscaping.Replace(name)
	if version != "" {
		out += "@" + purlEscaping.Replace(version)
	}
	return out
}

// packageArg returns the value of the first of specFlags in args, or else the first
// argument that is not a flag. It returns "" at a flag that is not in switches: it is
// unknown whether the argument after it is the value of that flag.
func packageArg(args, specFlags, switches []string) string {
	for i, arg := range args {
		if !strings.HasPrefix(arg, "-") {
			return arg
		}
		name, value, hasValue := strings.Cut(arg, "=")
		for _, f := range specFlags {
			if name != f {
				continue
			}
			if hasValue {
				return value
			}
			if i+1 < len(args) {
				return args[i+1]
			}
			return ""
		}
		if !hasValue && !slices.Contains(switches, name) {
			return ""
		}
	}
	return ""
}

// dockerRunSwitches are the options of docker run that take no value.
var dockerRunSwitches = []string{
	"--detach", "--disable-content-trust", "--help", "--init", "--interactive",
	"--no-healthcheck", "--oom-kill-disable", "--privileged", "--publish-all",
	"--quiet", "--read-only", "--rm", "--sig-proxy", "--tty", "--use-api-socket",
}

// dockerRunImage returns the image in the arguments of docker run: the first
// argument that is neither an option nor the value of one. What follows it belongs
// to the container.
func dockerRunImage(args []string) string {
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "--":
			if i+1 < len(args) {
				return args[i+1]
			}
			return ""
		case strings.HasPrefix(arg, "--"):
			if !strings.Contains(arg, "=") && !slices.Contains(dockerRunSwitches, arg) {
				i++
			}
		case strings.HasPrefix(arg, "-"):
			// Shorthands can be combined, and the last one can take a value: -it, -ie KEY.
			if rest := strings.TrimLeft(arg[1:], "ditPq"); len(rest) == 1 {
				i++
			}
		default:
			return arg
		}
	}
	return ""
}
