// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package cmd

import (
	"github.com/rs/zerolog/log"
	"github.com/spf13/cobra"
)

// noDefaultTarget is the Run of every command that targets the local system
// when no target is named. It also keeps the command listed as runnable in
// --help. providers.AttachCLIs replaces it with the local connector if it finds
// an `os` provider it recognizes, so it only runs when there is none. It must
// fail then: exiting 0 would tell a scheduled job that the system was scanned.
func noDefaultTarget(cmd *cobra.Command, _ []string) {
	log.Fatal().Msgf("cannot select the local system as the default target: "+
		"no installed 'os' provider is recognized by this version of cnspec. "+
		"Name the target, for example `%s local`, or update cnspec", cmd.CommandPath())
}
