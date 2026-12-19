// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package cmd

import (
	"bytes"
	"fmt"
	"os"
	"slices"
	"sort"
	"strings"

	"github.com/rs/zerolog/log"
	"github.com/spf13/cobra"
	"go.mondoo.com/cnspec/upload"
	rc "go.mondoo.com/cnspec/upload/report_conversion"
	_ "go.mondoo.com/cnspec/upload/report_conversion/all"
	"go.mondoo.com/mql/sbom"
)

// maxReportSize caps the report file read into memory (512 MiB).
const maxReportSize = 512 << 20

// sbomFormats are handled by the SBOM path: the file is decoded into an SBOM and
// scanned by Mondoo Platform (ExtendedVulnMgmt.ScanUploadedSbom), which returns
// VEX. The mql multi-decoder auto-detects the concrete encoding, so these names
// are for discoverability; all route through the same path.
var sbomFormats = map[string]bool{
	"sbom":      true,
	"cyclonedx": true,
	"spdx":      true,
}

// allFormats lists every accepted --format value (pure converters + SBOM).
func allFormats() []string {
	out := rc.Formats()
	for f := range sbomFormats {
		out = append(out, f)
	}
	sort.Strings(out)
	return out
}

func init() {
	rootCmd.AddCommand(uploadCmd)
	uploadCmd.Flags().String("format", "", "Source report format (use --format list to see all)")
	uploadCmd.Flags().String("source", "", "Producing-tool name recorded on findings (default: the --format value)")
	uploadCmd.Flags().String("space", "", "Target space MRN (default: from the Mondoo config)")
	uploadCmd.Flags().String("config", "", "Path to the Mondoo config / service account")
	uploadCmd.Flags().Bool("dry-run", false, "Convert and summarize, but do not upload")
	uploadCmd.Flags().Bool("delta", false, "The report covers only part of what was scanned: close no earlier findings by their absence")
	uploadCmd.Flags().String("repo", "", "Git remote of the repository the report scanned (e.g. https://github.com/acme/app), for findings that name no target")
	uploadCmd.Flags().String("asset-mrn", "", "MRN of the asset every finding belongs to (an asset in the target space)")
	uploadCmd.MarkFlagsMutuallyExclusive("repo", "asset-mrn")
}

var uploadCmd = &cobra.Command{
	Use: "upload --format <format> [flags] <file>",
	// Hidden until validated in production; the command works but is not yet
	// advertised in `cnspec --help`.
	Hidden: true,
	Short:  "Experimental: Upload a third-party scan report to Mondoo Platform as findings",
	Long: `Convert a third-party scanner's report file into Mondoo findings (FEX/VEX)
and upload them to Mondoo Platform.

Use --format list to see the supported formats. Standard open formats
(e.g. SARIF) are converted locally by cnspec. For any other format Mondoo
Platform lists as convertible, cnspec uploads the report unchanged and the
platform converts it.

A full report replaces the earlier findings of its source on the assets it
covers: findings it no longer contains are closed. Pass --delta when the report
covers only part of what was scanned, so nothing is closed by its absence.

Findings are placed on the asset their report names: a host, URL, cloud
resource or image digest. Code scanners and dependency scanners only name files
and packages, so tell Mondoo what they scanned: --repo with the repository's git
remote, or --asset-mrn with any asset in the space. A finding that names its
own target keeps it with --repo; --asset-mrn places every finding.

Example:
  cnspec upload --format sarif results.sarif
  cnspec upload --format nessus --delta scan.nessus
  cnspec upload --format semgrep --repo https://github.com/acme/app results.json
`,
	Args: cobra.MaximumNArgs(1),
	RunE: runUpload,
}

func runUpload(cmd *cobra.Command, args []string) error {
	format, _ := cmd.Flags().GetString("format")

	configPath, _ := cmd.Flags().GetString("config")
	space, _ := cmd.Flags().GetString("space")
	delta, _ := cmd.Flags().GetBool("delta")
	opts := upload.Opts{ConfigPath: configPath, ScopeMrn: space, Delta: delta}

	if format == "list" {
		printFormats(cmd, opts)
		return nil
	}
	// After the list: listing formats needs no target.
	if err := setUploadTarget(cmd, &opts); err != nil {
		return err
	}
	if format == "" {
		return fmt.Errorf("--format is required (use --format list to see supported formats)")
	}
	if len(args) != 1 {
		return fmt.Errorf("exactly one report file is required")
	}

	conv, isConverter := rc.Get(format)

	// Guard against reading an accidentally huge file into memory (arbitrary
	// user-supplied path).
	if info, err := os.Stat(args[0]); err != nil {
		return fmt.Errorf("stat %s: %w", args[0], err)
	} else if info.Size() > maxReportSize {
		return fmt.Errorf("report %s is %d bytes, which exceeds the %d byte limit", args[0], info.Size(), int64(maxReportSize))
	}

	data, err := os.ReadFile(args[0])
	if err != nil {
		return fmt.Errorf("read %s: %w", args[0], err)
	}

	dryRun, _ := cmd.Flags().GetBool("dry-run")
	source, _ := cmd.Flags().GetString("source")
	if source == "" {
		source = format
	}

	// Platform path: no local converter, so the report goes up unchanged for
	// Mondoo Platform to convert, if it lists the format.
	if !isConverter && !sbomFormats[format] {
		return uploadForPlatformConversion(cmd, opts, format, args[0], data, source, dryRun)
	}

	// SBOM path: decode locally, then hand the SBOM to Mondoo Platform, which
	// stores it. The platform computes vulnerabilities only once the client
	// reports upload completion, which UploadSBOM does per asset. The client
	// calculates no VEX here.
	if sbomFormats[format] {
		bom, perr := sbom.DefaultMultiDecoder().Parse(bytes.NewReader(data))
		if perr != nil {
			return fmt.Errorf("parse SBOM (expected CycloneDX, SPDX, or Mondoo JSON): %w", perr)
		}
		// --dry-run must not touch the network: stop after the local decode.
		if dryRun {
			fmt.Printf("Parsed SBOM from %s (dry run — not uploaded)\n", args[0])
			return nil
		}
		res, uerr := upload.UploadSBOM(cmd.Context(), opts, []*sbom.Sbom{bom}, true)
		if uerr != nil {
			if upload.IsNoCredentials(uerr) {
				return fmt.Errorf("no Mondoo credentials found; run `cnspec login` or pass --config <path>")
			}
			return fmt.Errorf("upload SBOM from %s: %w", args[0], uerr)
		}
		fmt.Printf("Uploaded SBOM from %s to %d asset(s); scoring started for %d\n", args[0], res.Stored, res.Scored)
		if len(res.Failed) > 0 {
			fmt.Printf("Scoring could not be started for %d asset(s), whose SBOM is stored but not scored: %s\n", len(res.Failed), strings.Join(res.Failed, ", "))
		}
		return nil
	}

	// Converter path: local, pure conversion to findings.
	docs, err := conv(data)
	if err != nil {
		return fmt.Errorf("convert %s: %w", args[0], err)
	}
	if len(docs) == 0 {
		fmt.Printf("No findings in %s\n", args[0])
		return nil
	}
	for i, d := range docs {
		if verr := rc.Validate(d); verr != nil {
			log.Warn().Msgf("finding %d is not clean and may be rejected: %v", i, verr)
		}
	}

	// Converter (local) dry-run: findings were produced without any network call.
	if dryRun {
		fmt.Printf("Converted %d finding(s) from %s (dry run — not uploaded)\n", len(docs), args[0])
		return nil
	}

	err = upload.UploadFindings(cmd.Context(), opts, docs, source)
	if err != nil {
		if upload.IsNoCredentials(err) {
			return fmt.Errorf("no Mondoo credentials found; run `cnspec login` or pass --config <path>")
		}
		return fmt.Errorf("upload findings: %w", err)
	}

	fmt.Printf("Uploaded %d finding(s) from %s\n", len(docs), args[0])
	return nil
}

// uploadForPlatformConversion uploads a report in a format cnspec cannot
// convert, after Mondoo Platform confirms that it converts the format. A
// platform that cannot list its formats converts nothing, so the report is
// not sent: an older platform would reject it.
func uploadForPlatformConversion(cmd *cobra.Command, opts upload.Opts, format, path string, data []byte, source string, dryRun bool) error {
	// --dry-run must not touch the network, and only the platform can check
	// this format, so there is nothing to convert or check locally.
	if dryRun {
		fmt.Printf("%s is not converted by cnspec; if Mondoo Platform lists the format, it converts the report after upload (dry run — not uploaded, not checked)\n", format)
		return nil
	}

	formats, err := upload.SupportedReportFormats(cmd.Context(), opts)
	if err != nil {
		if upload.IsNoCredentials(err) {
			return fmt.Errorf("format %q is converted by Mondoo Platform, and no Mondoo credentials were found; run `cnspec login` or pass --config <path>", format)
		}
		// Not "unknown format": the platform may convert it, it just could not
		// be asked (unreachable, or too old to list its formats).
		return fmt.Errorf("cnspec does not convert format %q, and Mondoo Platform could not be asked whether it does (retry, or check that the platform supports report uploads): %w", format, err)
	}
	if !slices.Contains(formats, format) {
		return fmt.Errorf("unknown format %q; use --format list to see supported formats", format)
	}

	if err := upload.UploadReport(cmd.Context(), opts, format, data, source); err != nil {
		return fmt.Errorf("upload %s: %w", path, err)
	}
	fmt.Printf("Uploaded %s (%d bytes) for Mondoo Platform to convert as %s\n", path, len(data), format)
	return nil
}

// printFormats lists the formats cnspec converts and, when Mondoo Platform
// can be reached, the ones the platform converts after upload.
func printFormats(cmd *cobra.Command, opts upload.Opts) {
	local := allFormats()
	fmt.Println("Converted by cnspec:")
	for _, f := range local {
		fmt.Println("  " + f)
	}

	remote, err := upload.SupportedReportFormats(cmd.Context(), opts)
	switch {
	case upload.IsNoCredentials(err):
		fmt.Println("\nLog in (`cnspec login`) to also list the formats Mondoo Platform converts.")
		return
	case err != nil:
		fmt.Printf("\nMondoo Platform did not list the formats it converts: %v\n", err)
		return
	}
	fmt.Println("\nConverted by Mondoo Platform after upload:")
	for _, f := range platformOnlyFormats(local, remote) {
		fmt.Println("  " + f)
	}
}

// platformOnlyFormats returns the platform's formats that cnspec does not
// convert itself, since a local converter always wins.
func platformOnlyFormats(local, remote []string) []string {
	var out []string
	for _, f := range remote {
		if !slices.Contains(local, f) {
			out = append(out, f)
		}
	}
	return out
}

// setUploadTarget fills the upload's declared target from --repo or
// --asset-mrn (mutually exclusive, enforced by cobra).
func setUploadTarget(cmd *cobra.Command, opts *upload.Opts) error {
	if repo, _ := cmd.Flags().GetString("repo"); repo != "" {
		target, err := upload.RepositoryTarget(repo)
		if err != nil {
			return fmt.Errorf("--repo: %w", err)
		}
		opts.Target = target
	}
	if assetMrn, _ := cmd.Flags().GetString("asset-mrn"); assetMrn != "" {
		if !strings.HasPrefix(assetMrn, "//") || !strings.Contains(assetMrn, "/assets/") {
			return fmt.Errorf("--asset-mrn %q is not an asset MRN (//assets.api.mondoo.app/spaces/<space>/assets/<id>)", assetMrn)
		}
		opts.TargetAssetMrn = assetMrn
	}
	return nil
}
