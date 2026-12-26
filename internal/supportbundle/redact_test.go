// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package supportbundle

import (
	"testing"

	"github.com/spf13/pflag"
	"github.com/stretchr/testify/assert"
)

func TestRedactArgs(t *testing.T) {
	flags := pflag.NewFlagSet("scan", pflag.ContinueOnError)
	flags.StringP("password", "p", "", "")
	flags.StringP("user", "u", "", "")
	flags.BoolP("verbose", "v", false, "")
	flags.Bool("ask-pass", false, "")
	flags.String("asset-name", "", "")
	flags.String("token", "", "")
	flags.StringToString("set", nil, "")

	tests := []struct {
		name       string
		args, want []string
	}{
		{"no credentials", []string{"cnspec", "scan", "ssh", "root@host", "-v", "--asset-name", "web"}, []string{"cnspec", "scan", "ssh", "root@host", "-v", "--asset-name", "web"}},
		{"value in the next argument", []string{"--token", "s3cret", "local"}, []string{"--token", redacted, "local"}},
		{"value after an equals sign", []string{"--token=s3cret=="}, []string{"--token=" + redacted}},
		{"value that looks like a flag", []string{"--token", "--x"}, []string{"--token", redacted}},
		{"bool flag takes no value", []string{"--ask-pass", "local"}, []string{"--ask-pass", "local"}},
		{"value of another flag looks like a credential flag", []string{"--asset-name", "--token", "local"}, []string{"--asset-name", "--token", "local"}},
		{"shorthand", []string{"-p", "s3cret", "-u", "me"}, []string{"-p", redacted, "-u", "me"}},
		{"shorthand with the value attached", []string{"-ps3cret", "-p=s3cret", "-vps3cret", "-vp", "s3cret", "-ume"}, []string{"-p" + redacted, "-p=" + redacted, "-vp" + redacted, "-vp", redacted, "-ume"}},
		{"flag of another command", []string{"--client-secret", "s3cret"}, []string{"--client-secret", redacted}},
		{"free-form values", []string{"--set", "db.password=s3cret"}, []string{"--set", redacted}},
		{"URL with user information", []string{"mongodb://me:s3cret@a,b/db", "--asset-name=https://s3cret@host/x@y"}, []string{"mongodb://" + redacted + "@a,b/db", "--asset-name=https://" + redacted + "@host/x@y"}},
		{"target with a password", []string{"me:s3cr@t@host"}, []string{"me:" + redacted + "@host"}},
		{"image digest", []string{"nginx:1.29@sha256:abc"}, []string{"nginx:1.29@sha256:abc"}},
		{"after the end of flags", []string{"--", "https://me:s3cret@host"}, []string{"--", "https://" + redacted + "@host"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, RedactArgs(tt.args, flags))
		})
	}
}

func TestCollectRelevantEnv_ProxyWithoutUserInformation(t *testing.T) {
	for in, want := range map[string]string{
		"http://proxy:3128":            "http://proxy:3128",
		"http://me:s3cr/et@proxy:3128": "http://" + redacted + "@proxy:3128",
		"me:s3cret@proxy:3128":         redacted + "@proxy:3128",
	} {
		t.Setenv("HTTP_PROXY", in)
		t.Setenv("HTTPS_PROXY", in)
		env := collectRelevantEnv()
		assert.Equal(t, want, env["HTTP_PROXY"])
		assert.Equal(t, want, env["HTTPS_PROXY"])
	}
}
