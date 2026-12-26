// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package reporter

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"

	"github.com/rs/zerolog/log"
	"go.mondoo.com/cnspec/policy"
	"go.mondoo.com/cnspec/reports/hdf"
	ocsfconvert "go.mondoo.com/cnspec/reports/ocsf/convert"
	"go.mondoo.com/mql"
	"go.mondoo.com/mql/cli/printer"
	"go.mondoo.com/mql/cli/theme/colors"
	"go.mondoo.com/mql/mqlc"
	"go.mondoo.com/mql/providers"
	"go.mondoo.com/mql/providers-sdk/v1/resources"
	"go.mondoo.com/mql/providers-sdk/v1/upstream/fex"
	"go.mondoo.com/mql/utils/iox"
	"sigs.k8s.io/yaml"
)

type mqlCode string

const (
	vulnReportV9    mqlCode = "asset.vulnerabilityReport"
	kernelInstalled mqlCode = "kernel.installed"
)

var _defaultChecksums = map[mqlCode]struct {
	sum string
	err error
}{}

func getVulnReport[T any](results map[string]*T) (*T, error) {
	schema := providers.DefaultRuntime().Schema()
	vulnChecksum, err := defaultChecksum(vulnReportV9, schema)
	if err != nil {
		log.Debug().Err(err).Msg("could not determine vulnerability report checksum")
		return nil, errors.New("no vulnerabilities for this provider")
	}
	return results[vulnChecksum], nil
}

func defaultChecksum(code mqlCode, schema resources.ResourcesSchema) (string, error) {
	res, ok := _defaultChecksums[code]
	if ok {
		return res.sum, res.err
	}

	codeBundle, err := mqlc.Compile(string(code), nil,
		mqlc.NewConfig(schema, mql.DefaultFeatures))
	if err != nil {
		res.err = err
	} else if len(codeBundle.CodeV2.Entrypoints()) != 1 {
		res.err = errors.New("code bundle should only have 1 entrypoint for: " + string(code))
	} else {
		entrypoint := codeBundle.CodeV2.Entrypoints()[0]
		res.sum, ok = codeBundle.CodeV2.Checksums[entrypoint]
		if !ok {
			res.err = errors.New("could not find the datapoint for: " + string(code))
		}
	}

	_defaultChecksums[code] = res
	return res.sum, res.err
}

// note: implements the OutputHandler interface
type Reporter struct {
	Conf          *PrintConfig
	Printer       *printer.Printer
	Colors        *colors.Theme
	IsIncognito   bool
	RiskThreshold int
	out           io.Writer
}

const DEFAULT_RISK_THRESHOLD = 101

func NewReporter(conf *PrintConfig, incognito bool) *Reporter {
	return &Reporter{
		Conf:          conf,
		Printer:       &printer.DefaultPrinter,
		Colors:        &colors.DefaultColorTheme,
		IsIncognito:   incognito,
		RiskThreshold: DEFAULT_RISK_THRESHOLD,
		out:           os.Stdout,
	}
}

// This allows to set the output writer directly
func (r *Reporter) WithOutput(out io.Writer) *Reporter {
	r.out = out
	return r
}

// jsonOut is the output for the JSON formats, see jsonWriter.
func (r *Reporter) jsonOut() io.Writer {
	return &jsonWriter{out: r.out}
}

func (r *Reporter) WriteReport(ctx context.Context, data *policy.ReportCollection) error {
	switch r.Conf.format {
	case FormatCompact, FormatSummary, FormatFull:
		rr := &defaultReporter{
			Reporter: r,
			output:   r.out,
			data:     data,
		}
		return rr.print()
	case FormatReport:
		rr := &reportRenderer{
			printer: r.Printer,
			out:     r.out,
			data:    data,
		}
		return rr.print()
	case FormatYAMLv1:
		yaml, err := reportToYamlV1(data)
		if err != nil {
			return err
		}

		_, err = r.out.Write(yaml)
		return err
	case FormatJSONv1:
		json, err := reportToJsonV1(data)
		if err != nil {
			return err
		}

		_, err = r.jsonOut().Write(json)
		return err
	case FormatJSONv2:
		data, err := reportToJsonV2(data)
		if err != nil {
			return err
		}
		_, err = r.jsonOut().Write(data)
		return err
	case FormatYAMLv2:
		data, err := reportToYamlV2(data)
		if err != nil {
			return err
		}
		_, err = r.out.Write(data)
		return err
	case FormatJSONFull:
		return WriteCollection(data, r.jsonOut())
	case FormatJUnit:
		writer := iox.IOWriter{Writer: r.out}
		return ConvertToJunit(data, &writer, r.Conf.detailed)
	case FormatSarif:
		writer := iox.IOWriter{Writer: r.jsonOut()}
		return ConvertToSarif(data, &writer)
	case FormatHDF:
		writer := iox.IOWriter{Writer: r.jsonOut()}
		return hdf.Convert(data, &writer)
	case FormatOcsfJson:
		return ocsfconvert.Convert(data, r.jsonOut(), r.Conf.ocsfOptions())
	case FormatOcsfParquet:
		// Parquet is a binary, seek-and-footer format with one event class per
		// file. It needs a destination directory, never a terminal.
		return errors.New("'ocsf-parquet' writes one file per OCSF event class, " +
			"please point --output-target at a directory")
	case FormatCSV:
		writer := iox.IOWriter{Writer: r.out}
		return ConvertToCSV(data, &writer)
	default:
		return errors.New("unknown reporter type, don't recognize this format")
	}
}

// PrintVulns renders the vulnerabilities returned by the PURL-native SBOM scan.
// The input is VEX (Vulnerability Exchange) documents, which the reporter
// flattens into a sorted, rendering-agnostic row model via fex.VulnRows.
func (r *Reporter) PrintVulns(vex []*fex.VulnerabilityExchange, target string) error {
	if !r.Conf.printVulnerabilities {
		return nil
	}

	rows := fex.VulnRows(vex)

	switch r.Conf.format {
	case FormatCompact, FormatSummary, FormatFull:
		rr := &defaultVulnReporter{
			Reporter:  r,
			isCompact: r.Conf.isCompact,
			isSummary: !r.Conf.printContents(),
			out:       r.out,
			rows:      rows,
			target:    target,
		}
		return rr.print()
	case FormatReport:
		return errors.New("'report' is not supported for vuln reports, please use one of the other formats")
	case FormatJUnit:
		return errors.New("'junit' is not supported for vuln reports, please use one of the other formats")
	case FormatSarif:
		writer := iox.IOWriter{Writer: r.jsonOut()}
		return VulnReportToSarif(target, rows, &writer)
	case FormatHDF:
		return errors.New("'hdf' is not supported for vuln reports, please use one of the other formats")
	case FormatOcsfJson:
		return ocsfconvert.ConvertVexReport(target, rows, r.Conf.ocsfVersion, ocsfconvert.EncodingJSON, r.jsonOut())
	case FormatOcsfParquet:
		return ocsfconvert.ConvertVexReport(target, rows, r.Conf.ocsfVersion, ocsfconvert.EncodingParquet, r.out)
	case FormatJSONFull:
		return errors.New("'json-full' is not supported for vuln reports, please use one of the other formats")
	case FormatCSV:
		writer := iox.IOWriter{Writer: r.out}
		return VulnReportToCSV(rows, &writer)
	case FormatYAMLv1, FormatYAMLv2:
		raw := bytes.Buffer{}
		writer := iox.IOWriter{Writer: &raw}
		err := VulnReportToJSON(target, rows, &writer)
		if err != nil {
			return err
		}

		json, err := yaml.JSONToYAML(raw.Bytes())
		if err != nil {
			return err
		}
		_, err = r.out.Write(json)
		return err
	case FormatJSONv1, FormatJSONv2:
		writer := iox.IOWriter{Writer: r.jsonOut()}
		return VulnReportToJSON(target, rows, &writer)
	default:
		return errors.New("unknown reporter type, don't recognize this format")
	}
}
