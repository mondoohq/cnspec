// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package cmd

import (
	"context"
	"slices"
	"time"

	"github.com/cockroachdb/errors"
	"github.com/rs/zerolog/log"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
	"go.mondoo.com/mql"
	"go.mondoo.com/mql/cli/config"

	"go.mondoo.com/cnspec"
	"go.mondoo.com/cnspec/apps/cnspec/cmd/backgroundjob"
	cnspec_config "go.mondoo.com/cnspec/apps/cnspec/cmd/config"
	"go.mondoo.com/cnspec/policy"
	"go.mondoo.com/cnspec/policy/scan"
	cli_errors "go.mondoo.com/mql/cli/errors"
	"go.mondoo.com/mql/cli/execruntime"
	"go.mondoo.com/mql/cli/inventoryloader"
	"go.mondoo.com/mql/cli/prof"
	"go.mondoo.com/mql/providers"
	"go.mondoo.com/mql/providers-sdk/v1/inventory"
	"go.mondoo.com/mql/providers-sdk/v1/upstream"
)

// we send a 78 exit code to prevent systemd from restart
// NOTE: if we change the code here we also need to adapt the systemd service
const ConfigurationErrorCode = 78

func init() {
	rootCmd.AddCommand(serveCmd)
	// background scan flags
	serveCmd.Flags().Int("timer", cnspec_config.DefaultScanIntervalTimer, "Set the scan interval in minutes")
	serveCmd.Flags().Int("splay", cnspec_config.DefaultScanIntervalSplay, "Randomize the timer by up to this many minutes")
	serveCmd.Flags().String("start-time", "", "Run scans at this local time of day (HH:MM), then every --timer minutes, restarting at it each day")
	// set inventory
	serveCmd.Flags().String("inventory-file", "", "Set the path to the inventory file")
	_ = serveCmd.Flags().String("inventory-template", "", "Set the path to the inventory template")
	_ = serveCmd.Flags().MarkHidden("inventory-template")
	serveCmd.Flags().String("log-file", "", "Write service logs to this file instead of stderr (Linux only); overrides log_file in the config file")
}

var serveCmd = &cobra.Command{
	Use:   "serve",
	Short: "Start cnspec in background mode",

	PreRun: func(cmd *cobra.Command, args []string) {
		_ = viper.BindPFlag("inventory-file", cmd.Flags().Lookup("inventory-file"))
		_ = viper.BindPFlag("inventory-template", cmd.Flags().Lookup("inventory-template"))
		_ = viper.BindPFlag(logFileKey, cmd.Flags().Lookup("log-file"))
		configureServeLogging(viper.GetString(logFileKey), viper.GetString("logging-config") != "")
	},
	RunE: func(cmd *cobra.Command, args []string) error {
		prof.InitProfiler()

		// prevent colors on windows
		viper.Set("color", "none")

		// Whether the operator pinned an inventory source on the command line
		// or in the config. When they did, that value stays authoritative for
		// the life of the process. When they did not, loadInventory probes for
		// an inventory.yml next to mondoo.yml before every scan cycle, so a
		// file added after startup is picked up without a restart. This has to
		// be captured before the first probe runs: once discovery writes the
		// path into the same viper key, an emptiness check can no longer tell
		// an operator-supplied path from a discovered one.
		explicitInventory := viper.GetString("inventory-file") != "" ||
			viper.GetString("inventory-template") != ""

		// Flags are read here, on the command's own goroutine, rather than
		// inside the setup closure: cobra's flag set belongs to the command
		// and the closure runs on the service's goroutine.
		timerFlag, timerSet := intFlag(cmd, "timer")
		splayFlag, splaySet := intFlag(cmd, "splay")
		startTimeFlag, _ := cmd.Flags().GetString("start-time")
		startTimeSet := cmd.Flags().Changed("start-time")

		// Everything below runs inside the service, after it has reported
		// itself started to the operating system. It is the slow part of
		// startup -- reading the config, building the upstream client, and
		// (by way of the Mondoo-PlatformID request header) fingerprinting the
		// platform -- and on Windows running it out here first is what cost
		// the service its 30-second deadline with the Service Control
		// Manager. See backgroundjob.runService.
		return backgroundjob.Serve(func() (*backgroundjob.ServiceConfig, error) {
			// Detect the runtime environment (CI/CD or not) once. It's fixed
			// for the life of the process, so it's computed here rather than
			// on every scan cycle in loadInventory/reloadInventory.
			runtimeEnv := execruntime.Detect()

			// determine the scan config from pipe or args
			scanConf, cliConfig, err := getServeConfig(runtimeEnv, explicitInventory)
			if err != nil {
				// we return the specific error code to prevent systemd from restarting
				return nil, cli_errors.NewCommandError(errors.Wrap(err, "could not load configuration"), ConfigurationErrorCode)
			}

			// CLI flags override config file values
			if timerSet {
				cliConfig.ScanInterval.Timer = timerFlag
			}
			if splaySet {
				cliConfig.ScanInterval.Splay = splayFlag
			}
			if startTimeSet {
				cliConfig.ScanInterval.StartTime = startTimeFlag
			}

			var startTime *backgroundjob.TimeOfDay
			if cliConfig.ScanInterval.StartTime != "" {
				tod, err := backgroundjob.ParseTimeOfDay(cliConfig.ScanInterval.StartTime)
				if err != nil {
					return nil, cli_errors.NewCommandError(errors.Wrap(err, "could not load configuration"), ConfigurationErrorCode)
				}
				startTime = &tod
			}

			ctx := mql.SetFeatures(context.Background(), mql.DefaultFeatures)

			var checkInHandler *backgroundjob.CheckinHandler
			var shutdown func()
			if scanConf != nil && scanConf.runtime.UpstreamConfig != nil {
				client, err := scanConf.runtime.UpstreamConfig.InitClient(ctx)
				if err != nil {
					return nil, cli_errors.NewCommandError(errors.Wrap(err, "could not initialize upstream client"), 1)
				}
				checkInHandler, err = backgroundjob.NewCheckInHandlerWithInfo(client.HttpClient, client.ApiEndpoint, scanConf.AgentMrn, scanConf.runtime.UpstreamConfig)
				if err != nil {
					log.Debug().Err(err).Msg("could not initialize upstream check-in")
				} else {
					pinger := backgroundjob.NewCheckinPinger(ctx, 2*time.Hour, checkInHandler)
					pinger.Start()
					shutdown = pinger.Stop
				}
			}

			autoUpdate := AutoUpdateEnabled()

			return &backgroundjob.ServiceConfig{
				Timer:          time.Duration(cliConfig.ScanInterval.Timer) * time.Minute,
				Splay:          time.Duration(cliConfig.ScanInterval.Splay) * time.Minute,
				FirstScanDelay: backgroundjob.FleetStartDelay(),
				StartTime:      startTime,
				Shutdown:       shutdown,
				Scan: func() error {
					// Try to update the os provider before each scan
					if autoUpdate {
						if err := updateProviders(); err != nil {
							log.Error().Err(err).Msg("could not update providers")
						}
					}

					// Reload the inventory before every cycle so a service that's
					// already running picks up an inventory.yml that was added or
					// edited after startup, without requiring a restart.
					reloadInventory(cliConfig, scanConf, runtimeEnv, explicitInventory)

					// check in the managed client when running a scan
					if checkInHandler != nil {
						log.Info().Msg("performing check-in")
						if err := checkInHandler.CheckIn(ctx); err != nil {
							log.Error().Err(err).Msg("could not check in")
						}
					}
					// TODO: check in every 5 min via timer, init time in Background job
					result, err := RunScan(ctx, scanConf, scan.DisableProgressBar(), scan.WithReportType(scan.ReportType_ERROR), scan.WithScanSource(scan.ScanSourceService), scan.WithActivityTrigger(policy.AssetActivityTrigger_ASSET_ACTIVITY_TRIGGER_SCHEDULED))
					if err != nil {
						return cli_errors.NewCommandError(errors.Wrap(err, "could not successfully complete scan"), 1)
					}

					// log errors
					if result != nil && result.GetErrors() != nil && len(result.GetErrors()) > 0 {
						assetErrors := result.GetErrors()
						for a, err := range assetErrors {
							log.Error().Err(errors.New(err)).Str("asset", a).Msg("could not connect to asset")
						}
					}
					return nil
				},
			}, nil
		})
	},
}

// intFlag reports an int flag's value and whether the operator actually set
// it, so a flag left at its default does not overwrite the config file.
func intFlag(cmd *cobra.Command, name string) (int, bool) {
	if !cmd.Flags().Changed(name) {
		return 0, false
	}
	v, err := cmd.Flags().GetInt(name)
	if err != nil {
		log.Warn().Err(err).Msgf("failed to read --%s flag", name)
		return 0, false
	}
	return v, true
}

func getServeConfig(runtimeEnv *execruntime.RuntimeEnv, explicitInventory bool) (*scanConfig, *cnspec_config.CliConfig, error) {
	opts, optsErr := cnspec_config.ReadConfig()
	if optsErr != nil {
		return nil, nil, errors.Wrap(optsErr, "could not load configuration")
	}
	config.DisplayUsedConfig()

	logClientInfo(opts.SpaceMrn, opts.AgentMrn, opts.ServiceAccountMrn) //nolint:staticcheck // SA1019: opts.SpaceMrn is deprecated but still used for backward compatibility

	if len(opts.Features) > 0 {
		log.Info().Strs("features", opts.Features).Msg("user activated features")
	}

	// Since we don't know the runtime yet, i.e. when we go into listening mode
	// we may get to a variety of actual systems that we connect to,
	// we have to create a default runtime. This will be extended for anything
	// that the job runner throws at it.

	runtime := providers.DefaultRuntime()

	conf := scanConfig{
		Features:     withRateLimitRetry(opts.GetFeatures()),
		Strict:       opts.GetStrict(),
		DoRecord:     viper.GetBool("record"),
		ReportType:   scan.ReportType_ERROR,
		OutputFormat: "",
		runtime:      runtime,
		AgentMrn:     opts.AgentMrn,
	}

	serviceAccount := opts.GetServiceCredential()
	if serviceAccount != nil {
		// determine information about the client
		log.Info().Msg(credentialsNote(&opts.Config))
		runtime.UpstreamConfig = &upstream.UpstreamConfig{
			SpaceMrn:    opts.GetParentMrn(),
			ApiEndpoint: opts.UpstreamApiEndpoint(),
			ApiProxy:    opts.APIProxy,
			Creds:       serviceAccount,
		}
	}

	var err error
	conf.Inventory, err = loadInventory(opts, runtimeEnv, explicitInventory)
	if err != nil {
		return nil, nil, errors.Wrap(err, "could not load configuration")
	}

	// set the default scan interval if not set
	if opts.ScanInterval == nil {
		opts.ScanInterval = &cnspec_config.ScanInterval{
			Timer: cnspec_config.DefaultScanIntervalTimer,
			Splay: cnspec_config.DefaultScanIntervalSplay,
		}
	}

	return &conf, opts, nil
}

// discoverInventoryFile points the global "inventory-file" viper key at the
// inventory.yml sitting next to mondoo.yml, unless the operator pinned a
// source themselves (explicitInventory), in which case their value is left
// alone.
//
// This runs before every parse rather than once at startup, and that is the
// whole point: config.InventoryPath only reports a path when the file already
// exists, so a one-shot probe leaves the key empty forever when the service
// starts before the inventory is written. inventoryloader.Parse returns an
// empty inventory without touching the disk on an empty key, so every
// subsequent reload would re-derive the local-only fallback and an
// inventory.yml dropped next to mondoo.yml would never be seen -- which is
// the workflow issue #3527 was filed about.
//
// The key is cleared again when the file disappears, so removing an inventory
// falls back to scanning the local asset instead of scanning the removed
// targets for the life of the process.
func discoverInventoryFile(explicitInventory bool) {
	if explicitInventory {
		return
	}

	path, ok := config.InventoryPath(viper.ConfigFileUsed())
	if !ok {
		if previous := viper.GetString("inventory-file"); previous != "" {
			log.Info().Str("path", previous).Msg("inventory file is gone, falling back to the local asset")
		}
		viper.Set("inventory-file", "")
		return
	}

	// Only log on a transition. This runs on every scan cycle, and an
	// unchanged path is not news.
	if viper.GetString("inventory-file") != path {
		log.Info().Str("path", path).Msg("found inventory file")
	}
	viper.Set("inventory-file", path)
}

// loadInventory parses the inventory fresh from disk (or the piped/templated
// source, per --inventory-file / --inventory-template) and applies CI/CD
// labels from runtimeEnv, the runtime environment detected once at startup
// (the runtime environment is fixed for the life of the process, so callers
// detect it once via execruntime.Detect() and pass it in here rather than
// re-detecting it on every call).
//
// getServeConfig calls this once at startup. The background scan loop in
// serveCmd.RunE calls it again before every cycle, so `cnspec serve` picks
// up an inventory.yml that was added or edited after the service started,
// without requiring a restart. Re-running discovery (see
// discoverInventoryFile) is what covers the "added" half of that: the file
// has to exist for discovery to find it, so a service that started before
// the inventory was written would otherwise never see it.
func loadInventory(opts *cnspec_config.CliConfig, runtimeEnv *execruntime.RuntimeEnv, explicitInventory bool) (*inventory.Inventory, error) {
	discoverInventoryFile(explicitInventory)

	optAnnotations := opts.Annotations
	if optAnnotations == nil {
		optAnnotations = map[string]string{}
	}

	asset := &inventory.Asset{
		Connections: []*inventory.Config{{
			Type: "local",
		}},
		Annotations: optAnnotations,
	}

	inv, err := inventoryloader.ParseOrUse(asset, viper.GetBool("insecure"), optAnnotations)
	if err != nil {
		return nil, err
	}

	// detect CI/CD runs and read labels from runtime and apply them to all assets in the inventory.
	// Parenthesized explicitly (no behavior change; matches Go's existing precedence) so the intent
	// reads unambiguously: either auto-detection is on and we're actually in an automated environment,
	// or the operator explicitly forced category: cicd.
	if (opts.AutoDetectCICDCategory && runtimeEnv.IsAutomatedEnv()) || opts.Category == "cicd" {
		log.Info().Msg("detected ci-cd environment")
		// NOTE: we only apply those runtime environment labels for CI/CD runs to ensure other assets from the
		// inventory are not touched, we may consider to add the data to the flagAsset
		if runtimeEnv != nil {
			runtimeLabels := runtimeEnv.Labels()
			inv.ApplyLabels(runtimeLabels)
		}
		inv.ApplyCategory(inventory.AssetCategory_CATEGORY_CICD)
	}

	return inv, nil
}

// reloadInventory refreshes scanConf.Inventory from disk before a scan
// cycle. It's called from the background scan loop in serveCmd.RunE before
// every RunScan, so an inventory.yml added or edited after the service
// started is picked up without a restart.
//
// It skips the reload when the inventory came from stdin
// (--inventory-file -): stdin can only be read once, so a second read
// returns nothing and inventoryloader.ParseOrUse would silently fall back
// to the local-only default asset, dropping every asset the piped inventory
// defined. The inventory parsed at startup is kept for the life of the
// process in that case, matching pre-reload behavior.
//
// On any other parse error (for example the file is mid-edit and
// momentarily invalid YAML), it logs the error and leaves scanConf.Inventory
// as the last-known-good inventory rather than failing the cycle.
func reloadInventory(cliConfig *cnspec_config.CliConfig, scanConf *scanConfig, runtimeEnv *execruntime.RuntimeEnv, explicitInventory bool) {
	if viper.GetString("inventory-file") == "-" {
		return
	}

	fresh, err := loadInventory(cliConfig, runtimeEnv, explicitInventory)
	if err != nil {
		log.Error().Err(err).Msg("could not reload inventory; scanning with the last-known-good inventory")
		return
	}
	scanConf.Inventory = fresh
}

func logClientInfo(spaceMrn string, clientMrn string, serviceAccountMrn string) {
	if spaceMrn == "" {
		spaceMrn = "unset"
	}
	if serviceAccountMrn == "" {
		serviceAccountMrn = "unset"
	}
	if clientMrn == "" {
		clientMrn = "unset"
	}
	version := cnspec.Version
	if version == "" {
		version = "unstable"
	}
	log.Info().Str("version", version).Str("space", spaceMrn).Str("service_account", serviceAccountMrn).Str("client", clientMrn).Msg("start cnspec")
}

// updateProvider installs the latest version of a provider. A provider that
// is installed schema-only, without its binary, stays schema-only: a scan
// installed it only to compile asset filters, and no asset of this agent
// uses it. Its binary is installed when a scan starts the provider.
func updateProvider(provider *providers.Provider) (*providers.Provider, error) {
	if !provider.HasBinary {
		return providers.InstallSchemaOnly(provider.Name, "")
	}
	return providers.Install(provider.Name, "")
}

func updateProviders() error {
	log.Debug().Msg("checking for provider updates")
	// force re-load from disk, in case it got updated outside the serve mode
	providers.CachedProviders = nil
	allProviders, err := providers.ListActive()
	if err != nil {
		return err
	}
	updatedProviders := []*providers.Provider{}
	builtinProviders := providers.GetBuiltinProviderNames()
	for _, provider := range allProviders {
		if slices.Contains(builtinProviders, provider.Name) {
			continue
		}
		latestVersion, err := providers.LatestVersion(context.Background(), provider.Name)
		if err != nil {
			return err
		}
		if latestVersion != provider.Version {
			installed, err := updateProvider(provider)
			if err != nil {
				return err
			}
			updatedProviders = append(updatedProviders, installed)
		} else {
			log.Debug().Str("provider", provider.Name).Str("version", provider.Version).Msg("provider is already up to date")
		}

	}
	providers.PrintInstallResults(updatedProviders)
	return nil
}
