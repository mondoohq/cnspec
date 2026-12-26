// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package bundle

import (
	"bytes"
	"os"
	"strings"
	"unicode"

	"github.com/cockroachdb/errors"
	"github.com/rs/zerolog/log"
	"go.mondoo.com/cnspec/policy"
	"go.mondoo.com/mql/mqlc/format"
	"gopkg.in/yaml.v3"
)

// ParseYaml loads a yaml file and parse it into the go struct
func ParseYaml(data []byte) (*Bundle, error) {
	baseline := Bundle{}

	err := yaml.Unmarshal([]byte(data), &baseline)
	return &baseline, err
}

type FormatOptions struct {
	SortContents        bool
	AutoUpdateProviders bool
}

// FormatRecursive iterates recursively through all .mql.yaml files and formats them.
// It leaves symlinks in a directory alone. A symlink given as the path is followed.
func FormatRecursive(mqlBundlePath string, opts FormatOptions) error {
	log.Info().Str("file", mqlBundlePath).Msg("format policy bundle(s)")
	root, err := os.Stat(mqlBundlePath)
	if err != nil {
		return errors.New("file " + mqlBundlePath + " does not exist")
	}

	files, err := policy.WalkPolicyBundleFiles(mqlBundlePath)
	if err != nil {
		return err
	}

	for i := range files {
		f := files[i]
		if root.IsDir() {
			// The content of a symlink belongs to another place, which is not
			// necessarily in the directory.
			info, err := os.Lstat(f)
			if err != nil {
				return err
			}
			if !info.Mode().IsRegular() {
				log.Warn().Str("file", f).Msg("skip a symlink in the directory, format the file that it points to instead")
				continue
			}
		}
		err := FormatFile(f, opts)
		if err != nil {
			return errors.Wrap(err, "could not format file: "+f)
		}
	}
	return nil
}

// sanitizeStringForYaml is here to help generating literal style yaml strings
// if a string has a trailing space in a line, it is automatically converted into quoted style
func sanitizeStringForYaml(s string) string {
	lines := strings.Split(s, "\n")
	for j := range lines {
		content := lines[j]
		content = strings.TrimRightFunc(content, unicode.IsSpace)
		content = strings.ReplaceAll(content, "\t", "  ")
		content = strings.ReplaceAll(content, "\r", "\n")
		// remove all non-printable characters
		content = strings.Map(func(r rune) rune {
			if r == 0x00 {
				return -1
			} else if unicode.IsSpace(r) {
				return r
			} else if unicode.IsGraphic(r) {
				return r
			}
			return -1
		}, content)

		lines[j] = content
	}
	return strings.Join(lines, "\n")
}

func FormatFile(filename string, opts FormatOptions) error {
	log.Info().Str("file", filename).Msg("format file")
	data, err := os.ReadFile(filename)
	if err != nil {
		return err
	}

	b, err := policy.BundleFromYAML(data)
	if err != nil {
		return err
	}
	if err := b.EnsureRequirements(opts.AutoUpdateProviders); err != nil {
		return err
	}

	raw, err := ParseYaml(data)
	if err != nil {
		return err
	}
	fmtData, err := FormatBundle(raw, opts.SortContents)
	if err != nil {
		return err
	}

	err = os.WriteFile(filename, fmtData, 0o644)
	if err != nil {
		return err
	}

	return nil
}

// FormatBundle formats the policy bundle
func FormatBundle(b *Bundle, sort bool) ([]byte, error) {
	// to improve the formatting we need to remove the whitespace at the end of the lines

	for i := range b.Policies {
		p := b.Policies[i]
		p.Name = sanitizeStringForYaml(p.Name)
		if p.Docs != nil {
			p.Docs.Desc = sanitizeStringForYaml(p.Docs.Desc)
		}
	}

	for i := range b.Queries {
		query := b.Queries[i]
		query.Title = sanitizeStringForYaml(query.Title)
		query.Mql = sanitizeStringForYaml(query.Mql)
		for j := range query.Props {
			query.Props[j].Title = sanitizeStringForYaml(query.Props[j].Title)
			query.Props[j].Mql = sanitizeStringForYaml(query.Props[j].Mql)
			query.Props[j].Desc = sanitizeStringForYaml(query.Props[j].Desc)
		}
		if query.Docs != nil {
			query.Docs.Desc = sanitizeStringForYaml(query.Docs.Desc)
			query.Docs.Audit = sanitizeStringForYaml(query.Docs.Audit)
			if query.Docs.Remediation != nil {
				for j := range query.Docs.Remediation.Items {
					docs := query.Docs.Remediation.Items[j]
					docs.Desc = sanitizeStringForYaml(docs.Desc)
				}
			}
		}
	}

	for i := range b.Frameworks {
		for j := range b.Frameworks[i].Groups {
			grp := b.Frameworks[i].Groups[j]
			grp.Title = sanitizeStringForYaml(grp.Title)
			for k := range grp.Controls {
				grp.Controls[k].Title = sanitizeStringForYaml(grp.Controls[k].Title)
				if grp.Controls[k].Docs != nil {
					grp.Controls[k].Docs.Desc = sanitizeStringForYaml(grp.Controls[k].Docs.Desc)
				}
			}
		}
	}

	formatBundleMql(b)

	if sort {
		b.SortContents()
	}

	return FormatYAML(b)
}

// formatBundleMql formats the MQL of every query and property in the bundle.
func formatBundleMql(b *Bundle) {
	formatProps(b.Props)
	formatQueries(b.Queries)

	for _, p := range b.Policies {
		formatProps(p.Props)
		for _, g := range p.Groups {
			formatQueries(g.Checks)
			formatQueries(g.Queries)
		}
		for _, rf := range p.RiskFactors {
			formatQueries(rf.Checks)
			formatQueries(rf.Queries)
		}
	}

	for _, pack := range b.Packs {
		formatProps(pack.Props)
		formatQueries(pack.Queries)
		for _, g := range pack.Groups {
			formatQueries(g.Queries)
		}
	}
}

func formatQueries(queries []*Mquery) {
	for _, q := range queries {
		if q == nil {
			continue
		}
		q.Mql = formatMql(q.Mql, q.Uid)
		formatProps(q.Props)
	}
}

func formatProps(props []*Property) {
	for _, p := range props {
		if p == nil {
			continue
		}
		p.Mql = formatMql(p.Mql, p.Uid)
	}
}

// formatMql applies the MQL formatter to src. The formatter only changes
// whitespace, so code IDs are unchanged. It drops the trailing newline, which
// is restored so that YAML keeps encoding the query as a `|` block scalar.
// A query the formatter refuses, such as one that does not parse, is returned
// unchanged.
func formatMql(src string, uid string) string {
	if strings.TrimSpace(src) == "" {
		return src
	}
	out, err := format.Format(src)
	if err != nil {
		log.Warn().Err(err).Str("uid", uid).Msg("could not format mql, leaving it unchanged")
		return src
	}
	if strings.HasSuffix(src, "\n") {
		out += "\n"
	}
	return out
}

// FormatYAML indents and formats the bundle as human-readable yaml
func FormatYAML(bundle *Bundle) ([]byte, error) {
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	err := enc.Encode(bundle)
	if err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
