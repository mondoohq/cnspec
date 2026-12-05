// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package cmd

import (
	"os"

	"github.com/mattn/go-isatty"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
	"github.com/spf13/cobra"
	"go.mondoo.com/cnspec/cli/launcher/pickers"
	"go.mondoo.com/cnspec/cli/launcher/ui"
)

func init() {
	uiCmd.Flags().String("report", "", "Open a report written with --output json-full")
	rootCmd.AddCommand(uiCmd)
}

// uiCmd is hidden while it is experimental.
var uiCmd = &cobra.Command{
	Use:    "ui",
	Short:  "Pick a target, fill in its connection details and scan it (experimental)",
	Hidden: true,
	Args:   cobra.NoArgs,
	Run: func(cmd *cobra.Command, args []string) {
		if os.Getenv("TERM") == "dumb" || !isatty.IsTerminal(os.Stdin.Fd()) || !isatty.IsTerminal(os.Stdout.Fd()) {
			log.Fatal().Msg("cnspec ui needs a terminal; try `cnspec scan --help`")
		}
		// The UI owns the screen; scans log in their own process.
		prev := zerolog.GlobalLevel()
		zerolog.SetGlobalLevel(zerolog.Disabled)
		report, _ := cmd.Flags().GetString("report")
		err := ui.Run(ui.Options{Report: report, Pick: pickers.Local().Values})
		zerolog.SetGlobalLevel(prev)
		if err != nil {
			log.Fatal().Err(err).Msg("cnspec ui failed")
		}
	},
}
