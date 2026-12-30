// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package reporter

import (
	"errors"
	"slices"
	"sort"
	"strings"

	"github.com/muesli/termenv"
	"go.mondoo.com/cnspec/policy"
	"go.mondoo.com/cnspec/reports/ocsf"
	ocsfconvert "go.mondoo.com/cnspec/reports/ocsf/convert"
)

type Format byte

type PrintConfig struct {
	format               Format
	isCompact            bool
	printControls        bool
	printChecks          bool
	printData            bool
	printRisks           bool
	printVulnerabilities bool
	// detailed enables rich per-check output (description, query, assessment,
	// remediation, references). Currently consumed by the JUnit reporter.
	detailed bool
	// ocsfVersion is the OCSF schema version the ocsf-json and ocsf-parquet
	// formats emit.
	ocsfVersion ocsf.Version
	// ocsfFindings selects which OCSF class check results are reported as.
	ocsfFindings ocsf.FindingClasses
	// target is where this output is written, set with file= or target=. Empty
	// means the handler's default: --output-target, or stdout.
	target string
	// targetIsFile is set by file=: the target is a local path, even one that
	// reads like a queue URL. target= is read the way --output-target is.
	targetIsFile bool
}

// Target returns the destination set with file= or target=, or "" if none.
func (p *PrintConfig) Target() string {
	return p.target
}

// ocsfOptions translates the output options into what the OCSF converter takes.
// It is the whole of what cli/reporter contributes to that format; everything
// about the events themselves lives in reports/ocsf/convert.
func (p *PrintConfig) ocsfOptions() ocsfconvert.Options {
	return ocsfconvert.Options{
		Version:     p.ocsfVersion,
		Findings:    p.ocsfFindings,
		IncludeData: p.printData,
	}
}

func defaultPrintConfig() *PrintConfig {
	return &PrintConfig{
		format:               FormatCompact,
		isCompact:            true,
		printControls:        false,
		printChecks:          true,
		printData:            false,
		printRisks:           true,
		printVulnerabilities: true,
		ocsfVersion:          ocsf.DefaultVersion,
		ocsfFindings:         ocsf.FindingsCompliance,
	}
}

const (
	OptionPrintChecks   = "checks"
	OptionPrintControls = "controls"
	OptionPrintData     = "data"
	OptionPrintRisks    = "risks"
	OptionPrintVulns    = "vulns"
	OptionDetailed      = "detailed"

	// OptionOcsfVersion selects the OCSF schema version, e.g.
	// "--output ocsf-json,ocsf-version=1.9.0".
	OptionOcsfVersion = "ocsf-version"

	// OptionOcsfFindings selects the OCSF class check results are reported as:
	// compliance (the default) or detection.
	OptionOcsfFindings = "ocsf-findings"

	// OptionFile writes this output to a local file or directory instead of
	// stdout, e.g. "--output sarif,file=results.sarif".
	OptionFile = "file"

	// OptionTarget sends this output where --output-target would: a queue URL,
	// or else a local file or directory, e.g. "--output json,target=<sqs url>".
	OptionTarget = "target"
)

func ParseConfig[T string | Format](raw T) (*PrintConfig, error) {
	res := defaultPrintConfig()
	if string(raw) == "" {
		return res, nil
	}

	parts := strings.Split(string(raw), ",")
	var unknown []string
	for _, cmd := range parts {
		// file= and target= carry a path or URL, so only their key is
		// case-insensitive.
		if key, value, isPair := strings.Cut(cmd, "="); isPair &&
			(strings.EqualFold(key, OptionFile) || strings.EqualFold(key, OptionTarget)) {
			key = strings.ToLower(key)
			if value == "" {
				return res, errors.New("the " + key + "= option needs a value")
			}
			if res.target != "" {
				return res, errors.New("an output takes one " + OptionFile + "= or " + OptionTarget + "=, got a second " + key + "=" + value)
			}
			res.target = value
			res.targetIsFile = key == OptionFile
			continue
		}

		cur := strings.ToLower(cmd)

		format, ok := Formats[cur]
		if ok {
			res.setFormat(format)
			continue
		}

		switch cur {
		case OptionPrintControls:
			res.printControls = true
		case OptionPrintChecks:
			res.printChecks = true
		case OptionPrintData:
			res.printData = true
		case OptionPrintRisks, "risk":
			res.printRisks = true
		case OptionPrintVulns, "vuln":
			res.printVulnerabilities = true
		case "no" + OptionPrintControls:
			res.printControls = false
		case "no" + OptionPrintChecks:
			res.printChecks = false
		case "no" + OptionPrintData:
			res.printData = false
		case "no" + OptionPrintRisks, "norisk":
			res.printRisks = false
		case "no" + OptionPrintVulns, "novuln":
			res.printVulnerabilities = false
		case OptionDetailed:
			res.detailed = true
		case "no" + OptionDetailed:
			res.detailed = false
		default:
			key, value, isPair := strings.Cut(cur, "=")
			if isPair && key == OptionOcsfVersion {
				version, err := ocsf.ParseVersion(value)
				if err != nil {
					return res, err
				}
				res.ocsfVersion = version
				continue
			}
			if isPair && key == OptionOcsfFindings {
				findings, err := ocsf.ParseFindingClasses(value)
				if err != nil {
					return res, err
				}
				res.ocsfFindings = findings
				continue
			}
			unknown = append(unknown, cur)
		}
	}

	if len(unknown) != 0 {
		return res, errors.New("unknown terms entered: " + strings.Join(unknown, ", ") + ". " + AllAvailableOptions())
	}
	return res, nil
}

func AllAvailableOptions() string {
	return "Available output formats: " + AllFormats() + ".\n" +
		"Available options: " + AllOptions() + ".\n" +
		"Combine with commas, example: compact,nodata,nocontrols\n" +
		"Repeat --output to write several reports in order, example: -o compact -o sarif,file=results.sarif"
}

func (p *PrintConfig) setFormat(f Format) *PrintConfig {
	p.format = f
	switch f {
	case FormatCompact:
		p.isCompact = true
	case FormatSummary:
		p.isCompact = true
		p.printChecks = false
		p.printControls = false
		p.printData = false
		p.printRisks = false
		p.printVulnerabilities = false
	case FormatFull:
		p.isCompact = false
		p.printChecks = true
		p.printControls = true
		p.printData = true
		p.printRisks = true
		p.printVulnerabilities = true
	}
	return p
}

func (p *PrintConfig) printContents() bool {
	return p.printControls || p.printChecks || p.printData || p.printVulnerabilities || p.printRisks
}

const (
	FormatCompact Format = iota + 1
	FormatSummary
	FormatFull
	FormatReport
	FormatYAMLv1
	FormatJSONv1
	FormatJUnit
	FormatCSV
	FormatJSONv2
	FormatYAMLv2
	FormatSarif
	FormatHDF
	FormatOcsfJson
	FormatOcsfParquet
	// FormatJSONFull is the whole policy.ReportCollection, which LoadCollection
	// reads back. Every other format is a reduction.
	FormatJSONFull
)

// Formats that are supported by the reporter
var Formats = map[string]Format{
	"compact":   FormatCompact,
	"summary":   FormatSummary,
	"full":      FormatFull,
	"":          FormatCompact,
	"report":    FormatReport,
	"yaml-v1":   FormatYAMLv1,
	"yaml-v2":   FormatYAMLv2,
	"yaml":      FormatYAMLv1,
	"yml":       FormatYAMLv2,
	"json-v1":   FormatJSONv1,
	"json-v2":   FormatJSONv2,
	"json":      FormatJSONv2,
	"json-full": FormatJSONFull,
	"junit":     FormatJUnit,
	"csv":       FormatCSV,
	"sarif":     FormatSarif,
	"hdf":       FormatHDF,
	// OCSF, for security data lakes. "ocsf" is an alias for the JSON flavor.
	"ocsf":         FormatOcsfJson,
	"ocsf-json":    FormatOcsfJson,
	"ocsf-parquet": FormatOcsfParquet,
}

func AllFormats() string {
	return formatsExcept()
}

// VulnFormats are the formats cnspec vuln prints: PrintVulns refuses the
// others.
func VulnFormats() string {
	return formatsExcept(FormatJSONFull, FormatReport, FormatJUnit, FormatHDF)
}

func formatsExcept(skip ...Format) string {
	var res []string
	for k, f := range Formats {
		if k != "" && // default if nothing is provided, ignore
			k != "yml" && // don't show both yaml and yml
			k != "ocsf" && // don't show both ocsf and ocsf-json
			!slices.Contains(skip, f) {
			res = append(res, k)
		}
	}
	sort.Strings(res)
	return strings.Join(res, ", ")
}

func AllOptions() string {
	return "[no]" + OptionPrintChecks + ", " +
		"[no]" + OptionPrintControls + ", " +
		"[no]" + OptionPrintData + ", " +
		"[no]" + OptionPrintRisks + ", " +
		"[no]" + OptionPrintVulns + ", " +
		"[no]" + OptionDetailed + " (junit), " +
		OptionOcsfVersion + "=" + strings.Join(ocsf.SupportedVersions(), "|") + " (ocsf), " +
		OptionOcsfFindings + "=" + strings.Join(ocsf.SupportedFindingClasses(), "|") + " (ocsf), " +
		OptionFile + "=<path>, " +
		OptionTarget + "=<url|path>"
}

func (r *Reporter) scoreColored(rating policy.ScoreRating, s string) string {
	switch rating {
	case policy.ScoreRating_aPlus, policy.ScoreRating_a, policy.ScoreRating_aMinus:
		return termenv.String(s).Foreground(r.Colors.Good).String()
	case policy.ScoreRating_bPlus, policy.ScoreRating_b, policy.ScoreRating_bMinus:
		return termenv.String(s).Foreground(r.Colors.Low).String()
	case policy.ScoreRating_cPlus, policy.ScoreRating_c, policy.ScoreRating_cMinus:
		return termenv.String(s).Foreground(r.Colors.Medium).String()
	case policy.ScoreRating_dPlus, policy.ScoreRating_d, policy.ScoreRating_dMinus:
		return termenv.String(s).Foreground(r.Colors.High).String()
	case policy.ScoreRating_failed:
		return termenv.String(s).Foreground(r.Colors.Critical).String()
	}
	return s
}
