// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

// Command launcherforms prints every connector's input form as JSON, for
// programs that render the forms of `cnspec ui` themselves and run cnspec as a
// subprocess. The output depends only on this source tree: no provider has to
// be installed and nothing is read from the machine.
//
//	go run ./internal/launcherforms [-out forms.json]
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"

	"go.mondoo.com/cnspec/cli/launcher/forms"
)

func main() {
	out := flag.String("out", "", "file to write (default: standard output)")
	flag.Parse()
	if err := run(*out); err != nil {
		fmt.Fprintln(os.Stderr, "launcherforms:", err)
		os.Exit(1)
	}
}

func run(out string) error {
	b, err := json.MarshalIndent(forms.Export(), "", "  ")
	if err != nil {
		return err
	}
	b = append(b, '\n')
	if out == "" {
		_, err = os.Stdout.Write(b)
		return err
	}
	return os.WriteFile(out, b, 0o644)
}
