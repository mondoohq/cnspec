// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package cmd

import (
	"context"
	"errors"
	"fmt"

	"github.com/rs/zerolog/log"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
	"go.mondoo.com/cnspec/cli/reporter"
	"go.mondoo.com/cnspec/internal/sbom/pack"
	"go.mondoo.com/cnspec/internal/scandump"
	"go.mondoo.com/cnspec/upload"
	"go.mondoo.com/mql/cli/config"
	cr "go.mondoo.com/mql/cli/reporter"
	"go.mondoo.com/mql/providers"
	"go.mondoo.com/mql/providers-sdk/v1/plugin"
	"go.mondoo.com/mql/providers-sdk/v1/upstream/fex"
	"go.mondoo.com/mql/sbom"
	"go.mondoo.com/mql/sbom/generator"
)

// vulnUploadSource identifies cnspec-produced vulnerability findings uploaded to
// Mondoo Platform.
const vulnUploadSource = "cnspec"

func init() {
	rootCmd.AddCommand(vulnCmd)
	vulnCmd.Flags().StringP("output", "o", "full", "Set the output format: "+reporter.VulnFormats())
	vulnCmd.Flags().String("platform-id", "", "Select a specific target asset by providing its platform ID")

	// we need this for config parsing but it should not be exposed to the user
	vulnCmd.Flags().String("asset-name", "", "Override the asset name")
	vulnCmd.Flags().Lookup("asset-name").Hidden = true

	vulnCmd.Flags().String("inventory-file", "", "Set the path to the inventory file")
	vulnCmd.Flags().Bool("inventory-ansible", false, "Set the inventory format to Ansible")
	vulnCmd.Flags().Bool("inventory-domainlist", false, "Set the inventory format to domain list")

	// Experimental: also emit the discovered vulnerabilities to Mondoo Platform
	// as findings. Hidden until it has been validated in production.
	vulnCmd.Flags().Bool("upload", false, "Experimental: upload discovered vulnerabilities to Mondoo Platform as findings")
	_ = vulnCmd.Flags().MarkHidden("upload")
}

var vulnCmd = &cobra.Command{
	Use:   "vuln",
	Short: "Scan a target for vulnerabilities",
	PreRun: func(cmd *cobra.Command, args []string) {
		// for all assets
		_ = viper.BindPFlag("output", cmd.Flags().Lookup("output"))
		_ = viper.BindPFlag("platform-id", cmd.Flags().Lookup("platform-id"))
		_ = viper.BindPFlag("inventory-file", cmd.Flags().Lookup("inventory-file"))
		_ = viper.BindPFlag("inventory-ansible", cmd.Flags().Lookup("inventory-ansible"))
		_ = viper.BindPFlag("inventory-domainlist", cmd.Flags().Lookup("inventory-domainlist"))
	},
	Run: noDefaultTarget,
}

var vulnCmdRun = func(cmd *cobra.Command, runtime *providers.Runtime, cliRes *plugin.ParseCLIRes) {
	dumpCtx := setupDebugDumps(context.Background(), "cnspec-vuln-debug")

	pb, err := pack.QueryPack()
	if err != nil {
		log.Fatal().Err(err).Msg("failed to load sbom query pack")
	}

	conf, err := getCobraScanConfig(cmd, runtime, cliRes)
	if err != nil {
		log.Fatal().Err(err).Msg("failed to gather scan config")
	}

	conf.PolicyNames = nil
	conf.PolicyPaths = nil
	conf.Bundle = pb
	conf.IsIncognito = true

	printConf, err := reporter.ParseConfig(conf.OutputFormat)
	if err != nil {
		log.Fatal().Err(err).Msg("failed to parse config for reporter")
	}
	if printConf.Target() != "" {
		log.Fatal().Msg("cnspec vuln prints to stdout only; the " + reporter.OptionFile + "= and " + reporter.OptionTarget + "= output options are not supported")
	}

	report, err := RunScan(dumpCtx, conf)
	if err != nil {
		log.Fatal().Err(err).Msg("failed to run scan")
	}

	cnspecReport, err := reporter.ConvertToProto(report)
	if err == nil {
		log.Debug().Msg("converted report to proto")
		data, _ := cnspecReport.ToJSON()
		scandump.JSON(dumpCtx, "sbom-report", data)
	}

	bom, err := vulnBom(cnspecReport.ToCnqueryReport())
	if err != nil {
		log.Fatal().Msg(err.Error())
	}

	ctx := cmd.Context()

	// Scan the locally-generated SBOM against Mondoo Platform. This is the
	// PURL-native path: the SBOM (which carries package PURLs) is uploaded to
	// ExtendedVulnMgmt.ScanUploadedSbom, which returns VEX (Vulnerability
	// Exchange) documents. The scan is ephemeral — nothing is persisted upstream.
	// Pass the config path the CLI resolved. upload.LoadCredentials falls back to
	// the default location for an empty path, so an empty Opts silently reads
	// ~/.config/mondoo/mondoo.yml and ignores --config -- which surfaces as an
	// auth failure blaming the user's key rather than as "wrong config".
	opts := upload.Opts{ConfigPath: config.UserProvidedPath}
	vex, err := upload.ScanSBOM(ctx, opts, bom)
	if err != nil {
		log.Fatal().Msg(vulnAnalysisError(err).Error())
	}

	scandump.JSON(dumpCtx, "vex", vex)

	// print the output using the specified output format
	r := reporter.NewReporter(printConf, false)
	if err := r.PrintVulns(vex, bom.Asset.Name); err != nil {
		log.Fatal().Err(err).Msg("failed to print")
	}

	if doUpload, _ := cmd.Flags().GetBool("upload"); doUpload {
		uploadVulnFindings(ctx, opts, vex)
	}
}

// vulnBom generates the SBOM that is analysed. An asset that could not be
// scanned is an error: its SBOM would have no packages, and the analysis of that
// reads as "no vulnerabilities".
func vulnBom(report *cr.Report) (*sbom.Sbom, error) {
	collected, failures := withoutFailedAssets(report)
	boms := []*sbom.Sbom{}
	for _, bom := range generator.GenerateBom(collected) {
		if bom.Status == sbom.Status_STATUS_FAILED {
			failures = append(failures, bomFailure{Asset: bom.GetAsset().GetName(), Reason: bom.ErrorMessage})
			continue
		}
		boms = append(boms, bom)
	}
	if err := bomFailuresError("SBOM", failures, len(boms)); err != nil {
		return nil, fmt.Errorf("no vulnerabilities were analysed: %w", err)
	}
	switch len(boms) {
	case 0:
		return nil, errors.New("no asset was scanned, so no vulnerabilities were analysed")
	case 1:
		return boms[0], nil
	}
	return nil, errors.New("received data for more than one asset, this is not supported yet")
}

// vulnAnalysisError says why the platform did not analyse the SBOM. Every case
// ends the command with a non-zero exit: nothing was analysed, and an empty
// report with exit code 0 reads as "no vulnerabilities" to a pipeline.
func vulnAnalysisError(err error) error {
	if upload.IsNoCredentials(err) {
		return errors.New("no Mondoo credentials found, so no vulnerabilities were analysed; run `cnspec login` or pass --config <path>")
	}
	return fmt.Errorf("failed to scan SBOM for vulnerabilities: %w", err)
}

// uploadVulnFindings emits the vulnerabilities this scan already discovered to
// Mondoo Platform as findings. The VEX is the one ScanSBOM returned above, so
// what is uploaded is exactly what was printed -- re-scanning would cost a
// second round-trip and could report a different result. opts is the same one
// the scan used, which keeps --config and the resolved space in force.
//
// Upload failures are logged, not fatal: the scan itself succeeded and its
// output is already on screen.
func uploadVulnFindings(ctx context.Context, opts upload.Opts, vex []*fex.VulnerabilityExchange) {
	docs := fex.VexToDocuments(vex)
	if len(docs) == 0 {
		log.Info().Msg("no vulnerabilities to upload")
		return
	}
	if err := upload.UploadFindings(ctx, opts, docs, vulnUploadSource); err != nil {
		log.Error().Err(err).Msg("failed to upload vulnerability findings")
		return
	}
	log.Info().Msgf("uploaded %d vulnerability finding(s) to Mondoo Platform", len(docs))
}
