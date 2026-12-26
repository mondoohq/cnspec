// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package supportbundle

import (
	"regexp"
	"strings"

	"github.com/spf13/pflag"
)

const redacted = "[redacted]"

var (
	// secretFlag matches the names of flags that take a password, token, key or
	// other credential, across the scan command and the providers' connectors.
	secretFlag = regexp.MustCompile(`(?i)pass|secret|token|key|cred|^auth$`)
	// valueFlags take free-form values that are passed on to the target, such
	// as Helm values.
	valueFlags = map[string]struct{}{"set": {}, "set-json": {}, "set-string": {}}

	urlUserinfo = regexp.MustCompile(`://[^/?#\s]*@`)
	// userPassword matches user:password@host. An image reference such as
	// nginx:1.29@sha256:... has the same shape and is left alone.
	userPassword = regexp.MustCompile(`^([^:@/\s]+):[^\s]*@([^@]+)$`)
)

// RedactArgs returns a copy of a command line in which the values of flags that
// take credentials, and the user information of URLs and user:password@host
// targets, are replaced with a placeholder. flags are the flags of the command
// that ran; they say which arguments are values and what a shorthand stands for.
func RedactArgs(args []string, flags *pflag.FlagSet) []string {
	if flags == nil {
		flags = &pflag.FlagSet{}
	}
	out := make([]string, 0, len(args))
	// next says how to treat an argument that is the value of the flag before
	// it: "" is not a value, otherwise it holds that flag's name.
	next := ""
	for i, arg := range args {
		switch {
		case next != "":
			out = append(out, redactValue(next, arg))
			next = ""
		case arg == "--":
			for _, rest := range args[i:] {
				out = append(out, redactText(rest))
			}
			return out
		case strings.HasPrefix(arg, "--"):
			name, value, hasValue := strings.Cut(arg[2:], "=")
			if hasValue {
				out = append(out, "--"+name+"="+redactValue(name, value))
				continue
			}
			out = append(out, arg)
			// A flag with a default for a missing value, like every bool flag,
			// takes one only after "=".
			if f := flags.Lookup(name); f == nil || f.NoOptDefVal == "" {
				if f != nil || isSecretFlag(name) {
					next = name
				}
			}
		case len(arg) > 1 && arg[0] == '-':
			var redactedArg string
			redactedArg, next = redactShorthands(arg, flags)
			out = append(out, redactedArg)
		default:
			out = append(out, redactText(arg))
		}
	}
	return out
}

// redactShorthands handles an argument such as -p, -psecret, -p=secret or
// -vpsecret. It returns the name of the flag whose value is the next argument,
// if there is one.
func redactShorthands(arg string, flags *pflag.FlagSet) (string, string) {
	for i := 1; i < len(arg); i++ {
		if arg[i] >= 0x80 {
			break
		}
		f := flags.ShorthandLookup(arg[i : i+1])
		if f == nil {
			break
		}
		rest := arg[i+1:]
		if strings.HasPrefix(rest, "=") {
			return arg[:i+2] + redactValue(f.Name, rest[1:]), ""
		}
		if f.NoOptDefVal != "" {
			continue
		}
		if rest == "" {
			return arg, f.Name
		}
		return arg[:i+1] + redactValue(f.Name, rest), ""
	}
	return redactText(arg), ""
}

func isSecretFlag(name string) bool {
	_, isValue := valueFlags[name]
	return isValue || secretFlag.MatchString(name)
}

func redactValue(flag, value string) string {
	if isSecretFlag(flag) {
		return redacted
	}
	return redactText(value)
}

func redactText(s string) string {
	s = urlUserinfo.ReplaceAllString(s, "://"+redacted+"@")
	if strings.Contains(s, "://") {
		return s
	}
	if m := userPassword.FindStringSubmatch(s); m != nil && !strings.HasPrefix(m[2], "sha256:") && !strings.HasPrefix(m[2], "sha512:") {
		s = m[1] + ":" + redacted + "@" + m[2]
	}
	return s
}

// redactProxy removes the user information from the value of a proxy variable,
// which can be a URL or a bare user:password@host:port.
func redactProxy(v string) string {
	at := strings.LastIndex(v, "@")
	if at < 0 {
		return v
	}
	scheme := ""
	if i := strings.Index(v[:at], "://"); i >= 0 {
		scheme = v[:i+3]
	}
	return scheme + redacted + v[at:]
}
