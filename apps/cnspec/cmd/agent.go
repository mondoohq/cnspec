// Copyright Mondoo, Inc. 2024, 2027
// SPDX-License-Identifier: BUSL-1.1

package cmd

import (
	"os"
	"time"

	"github.com/mattn/go-isatty"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
	"github.com/spf13/cobra"
	"go.mondoo.com/cnspec/cli/launcher/agent"
	"go.mondoo.com/cnspec/cli/launcher/mqlshell"
	"go.mondoo.com/cnspec/cli/launcher/pickers"
	"go.mondoo.com/cnspec/cli/launcher/ui"
)

func init() {
	agentCmd.Flags().String("report", "", "Open a report written with --output json-full")
	agentCmd.Flags().String("mode", string(mqlshell.ModeAuto), "What the agent asks you for: auto (queries that run commands) or approve (queries that contact the network too)")
	// Run one request non-interactively, for scripting: no terminal needed;
	// the transcript is printed as JSON.
	agentCmd.Flags().String("ask", "", "Run one request non-interactively and print the transcript as JSON")
	agentCmd.Flags().String("with", "", "With --ask: the agent to run (claude, codex, gemini, opencode, pi, ollama, ollama:<model> or llm)")
	agentCmd.Flags().Duration("timeout", 5*time.Minute, "With --ask: the time the whole run may take")
	agentCmd.Flags().String("commands", "deny", "With --ask: deny or allow the agent's queries that run commands")
	for _, f := range []string{"ask", "with", "timeout", "commands"} {
		_ = agentCmd.Flags().MarkHidden(f)
	}
	rootCmd.AddCommand(agentCmd, agentBridgeCmd)
}

// agentBridgeCmd connects an agent started by `cnspec agent` to the launcher's
// tools: the agent runs it as an MCP server over stdio.
var agentBridgeCmd = &cobra.Command{
	Use:    agent.BridgeCommand,
	Short:  "Relay an agent's MCP requests to a running `cnspec agent`",
	Hidden: true,
	Args:   cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		return agent.RunBridge(os.Stdin, os.Stdout)
	},
}

// agentCmd is hidden while it is experimental.
var agentCmd = &cobra.Command{
	Use: "agent",
	// The command's first name, kept for anyone who tried it under that name.
	Aliases: []string{"ui"},
	Short:   "Chat with an agent or MQL about a target, and scan it (experimental)",
	Long: `A chat about the target in the top right, This computer to start with (experimental).

Ask in plain words, or switch the prompt to MQL (ctrl+t) and query the
target directly. The target menu (ctrl+k, or a tap on the target) shows
the connection and switches or adds targets. Scans run in the chat and end
with a line that opens their results. / lists the commands: /scan,
/connect, /results, /agent, /login, /providers, /help and more.

Agents: Claude Code, Codex, pi, Gemini CLI and opencode, when installed, or a
model server: Ollama, or any OpenAI-compatible server named by
CNSPEC_LLM_BASE_URL (CNSPEC_LLM_MODEL picks the model, there or on Ollama, and
CNSPEC_LLM_API_KEY_ENV names the variable holding its key). A coding agent
runs as you, with your own login and model. cnspec starts it with its own
file, shell and web tools, other MCP servers (for pi: their tools) and
extensions turned off, in an empty working directory, so it acts through
the tools cnspec gives it, named after Mondoo Platform's MCP tools: it can
look up connectors, policies, their checks and providers, read the MQL
schema, run MQL,
read a file you allow, work through the requirements in it, draft policy
checks for you to save, offer a scan, a
vulnerability check, an SBOM, an AIBOM or a discovery, whose form you
review and start, and read the results.

MQL reads what the connected target exposes: on this computer that
includes files the agent queries and network endpoints. A query of the
agent's that runs commands (command, powershell and the like) always
waits for you to approve it, and shows the full query. In auto mode, the
default, its other queries run; in approve mode, those that contact the
network (http.get, tls, dns and the like) wait too. --mode picks the mode
and /mode switches it. Secrets are typed into forms
only, never into the chat, and never reach the agent. Signing in,
installing providers and settings stay yours (/login, /providers). Asking
about a check sends its details, including failing resources, to the
agent. The Mondoo Secure Stack skills
(https://github.com/mondoohq/secure-stack) help the agent choose targets
and policies.`,
	Hidden: true,
	Args:   cobra.NoArgs,
	Run: func(cmd *cobra.Command, args []string) {
		name, _ := cmd.Flags().GetString("mode")
		mode, err := mqlshell.ParseMode(name)
		if err != nil {
			log.Fatal().Err(err).Msg("invalid --mode")
		}
		if cmd.Flags().Changed("ask") {
			os.Exit(askOnce(cmd, mode))
		}
		if os.Getenv("TERM") == "dumb" || !isatty.IsTerminal(os.Stdin.Fd()) || !isatty.IsTerminal(os.Stdout.Fd()) {
			log.Fatal().Msg("cnspec agent needs a terminal; try `cnspec scan --help`")
		}
		// The UI owns the screen; scans log in their own process.
		prev := zerolog.GlobalLevel()
		zerolog.SetGlobalLevel(zerolog.Disabled)
		report, _ := cmd.Flags().GetString("report")
		err = ui.Run(ui.Options{Report: report, Pick: pickers.Local().Values, Modes: agentModes(), Mode: mode})
		zerolog.SetGlobalLevel(prev)
		if err != nil {
			log.Fatal().Err(err).Msg("cnspec agent failed")
		}
	},
}

// askOnce runs one request non-interactively and prints the transcript as
// JSON on stdout; logs go to stderr. It returns the exit code.
func askOnce(cmd *cobra.Command, mode mqlshell.Mode) int {
	req, _ := cmd.Flags().GetString("ask")
	id, _ := cmd.Flags().GetString("with")
	timeout, _ := cmd.Flags().GetDuration("timeout")
	commands, _ := cmd.Flags().GetString("commands")
	return ui.Ask(cmd.Context(), ui.AskOptions{Request: req, Agent: id, Timeout: timeout, Commands: commands, Modes: agentModes(), Mode: mode}, os.Stdout)
}

// agentModes are the connectors each of vuln, sbom, aibom and discover runs
// on: their provider subcommands.
func agentModes() map[string][]string {
	out := map[string][]string{}
	for mode, c := range map[string]*cobra.Command{"vuln": vulnCmd, "sbom": sbomCmd, "aibom": aibomCmd, "discover": discoverCommand()} {
		if c == nil {
			continue
		}
		for _, sub := range c.Commands() {
			if !sub.Hidden && sub.Name() != "help" && sub.Name() != "completion" {
				out[mode] = append(out[mode], sub.Name())
			}
		}
	}
	return out
}

// discoverCommand is the discover command, as the root command has it.
func discoverCommand() *cobra.Command {
	for _, c := range rootCmd.Commands() {
		if c.Name() == "discover" {
			return c
		}
	}
	return nil
}
