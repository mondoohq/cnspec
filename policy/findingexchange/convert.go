// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

// Package findingexchange turns the findings a scan's queries state with
// mql's finding.exchange resource into public FEX documents, and works out
// which finding sources a scan observed completely. It is pure: it reads
// compiled code, raw query results and field values handed to it, and has
// no dependency on the scan pipeline, the runtime or the scan database.
package findingexchange

import (
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
	"strings"
	"unicode/utf8"

	"go.mondoo.com/mql/providers-sdk/v1/upstream/fex"
)

// ResourceName is the mql resource a query constructs to state a finding.
const ResourceName = "finding.exchange"

// Length bounds for the strings of a finding. The values come from the
// scanned system, so they are bounded before they are stored. The identity
// strings (id, source, ref) are never shortened: a shortened id could
// collide with another finding's, so a finding whose identity is over its
// bound is rejected. Free text is truncated at a UTF-8 boundary. A file path
// over the bound is not a path the system could open (Linux PATH_MAX is
// 4096) and is dropped from the evidence. A reference or property over its
// bound is dropped; the lists are cut at their count bound.
const (
	MaxIDLength            = 256
	MaxSourceLength        = 64
	MaxRefLength           = 512
	MaxSummaryLength       = 1024
	MaxDescriptionLength   = 16 * 1024
	MaxFilePathLength      = 4096
	MaxReferences          = 32
	MaxReferenceLength     = 2048
	MaxProperties          = 64
	MaxPropertyKeyLength   = 128
	MaxPropertyValueLength = 2048
)

// Values are the field values of one finding.exchange resource, as the
// resource reads them: every field set, empty when not given.
type Values struct {
	ID          string
	Source      string
	Ref         string
	Category    string
	Severity    string
	Summary     string
	Description string
	References  []string
	FilePath    string
	FileSha256  string
	Properties  map[string]string
}

// ErrInvalid wraps every reason Convert rejects a finding.
var ErrInvalid = errors.New("invalid finding")

var categories = map[string]fex.FindingDetail_Category{
	"security":      fex.FindingDetail_CATEGORY_SECURITY,
	"vulnerability": fex.FindingDetail_CATEGORY_VULNERABILITY,
	"advisory":      fex.FindingDetail_CATEGORY_ADVISORY,
	"threat":        fex.FindingDetail_CATEGORY_THREAT,
	"malware":       fex.FindingDetail_CATEGORY_MALWARE,
	"informational": fex.FindingDetail_CATEGORY_INFORMATIONAL,
	"secret":        fex.FindingDetail_CATEGORY_SECRET,
}

var severities = map[string]fex.SeverityRating{
	"critical": fex.SeverityRating_SEVERITY_RATING_CRITICAL,
	"high":     fex.SeverityRating_SEVERITY_RATING_HIGH,
	"medium":   fex.SeverityRating_SEVERITY_RATING_MEDIUM,
	"low":      fex.SeverityRating_SEVERITY_RATING_LOW,
	"none":     fex.SeverityRating_SEVERITY_RATING_NONE,
	// The resource reads these as none already; accepted here too so a
	// value that did not pass through the resource maps the same way.
	"info":          fex.SeverityRating_SEVERITY_RATING_NONE,
	"informational": fex.SeverityRating_SEVERITY_RATING_NONE,
}

// Convert maps one finding onto a FindingExchange:
//
//   - id, source (lowercased) and ref are required and kept as given; the
//     source is the FEX source name, the ref both the FEX ref and group id
//     (findings with the same ref from the same source group together);
//   - summary falls back to the ref when empty, because FEX requires one;
//   - category and severity map onto the FEX enums; an empty category is
//     CATEGORY_SECURITY, because FEX requires one; an empty severity leaves
//     the severity unset (unknown); an unknown value is rejected;
//   - references become FEX references with the value as name and URL;
//   - file path and SHA-256 become one file evidence; a digest that is not
//     64 hex characters is dropped;
//   - properties become the detail properties;
//   - the status is affected.
//
// It sets no affected component: the scan file describes one asset, named
// by its metadata, and the importer attaches the finding to it. It sets no
// timestamps: the importer stamps observation times, and a time set here
// would change the row on every scan.
//
// Every string is made valid UTF-8 first (proto3 strings must be) and then
// bounded as the Max* constants describe. Errors wrap ErrInvalid.
func Convert(v Values) (*fex.FindingExchange, error) {
	id := clean(v.ID)
	source := strings.ToLower(clean(v.Source))
	ref := clean(v.Ref)
	switch {
	case id == "":
		return nil, fmt.Errorf("%w: id is required", ErrInvalid)
	case source == "":
		return nil, fmt.Errorf("%w: source is required", ErrInvalid)
	case ref == "":
		return nil, fmt.Errorf("%w: ref is required", ErrInvalid)
	case len(id) > MaxIDLength:
		return nil, fmt.Errorf("%w: id is longer than %d bytes", ErrInvalid, MaxIDLength)
	case len(source) > MaxSourceLength:
		return nil, fmt.Errorf("%w: source is longer than %d bytes", ErrInvalid, MaxSourceLength)
	case len(ref) > MaxRefLength:
		return nil, fmt.Errorf("%w: ref is longer than %d bytes", ErrInvalid, MaxRefLength)
	}

	category := fex.FindingDetail_CATEGORY_SECURITY
	if c := strings.ToLower(clean(v.Category)); c != "" {
		var ok bool
		if category, ok = categories[c]; !ok {
			return nil, fmt.Errorf("%w: category %q is not supported", ErrInvalid, c)
		}
	}

	var severity *fex.Severity
	if sv := strings.ToLower(clean(v.Severity)); sv != "" {
		rating, ok := severities[sv]
		if !ok {
			return nil, fmt.Errorf("%w: severity %q is not supported", ErrInvalid, sv)
		}
		severity = &fex.Severity{Source: &fex.Source{Name: source}, Rating: rating}
	}

	summary := truncate(clean(v.Summary), MaxSummaryLength)
	if summary == "" {
		summary = truncate(ref, MaxSummaryLength)
	}

	f := &fex.FindingExchange{
		Id:      id,
		Ref:     ref,
		GroupId: ref,
		Summary: summary,
		Status:  fex.Status_STATUS_AFFECTED,
		Source:  &fex.Source{Name: source},
		Details: &fex.FindingDetail{
			Category:    category,
			Severity:    severity,
			Description: truncate(clean(v.Description), MaxDescriptionLength),
			References:  references(v.References),
			Properties:  properties(v.Properties),
		},
	}
	if file := fileEvidence(v.FilePath, v.FileSha256); file != nil {
		f.Evidences = []*fex.Evidence{{Details: &fex.Evidence_File{File: file}}}
	}
	return f, nil
}

// Document wraps a FindingExchange in the document the scan file stores.
func Document(f *fex.FindingExchange) *fex.FindingDocument {
	return &fex.FindingDocument{Finding: &fex.FindingDocument_Fex{Fex: f}}
}

func clean(s string) string {
	return strings.TrimSpace(strings.ToValidUTF8(s, "�"))
}

// truncate cuts s to at most n bytes without splitting a UTF-8 sequence.
func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	cut := n
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}

func references(refs []string) []*fex.Reference {
	var res []*fex.Reference
	for _, r := range refs {
		if len(res) == MaxReferences {
			break
		}
		r = clean(r)
		if r == "" || len(r) > MaxReferenceLength {
			continue
		}
		res = append(res, &fex.Reference{Name: r, Url: r})
	}
	return res
}

// properties keeps at most MaxProperties entries, the first keys in sorted
// order, so the same input always keeps the same entries.
func properties(props map[string]string) map[string]string {
	if len(props) == 0 {
		return nil
	}
	keys := make([]string, 0, len(props))
	for k := range props {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	res := map[string]string{}
	for _, k := range keys {
		if len(res) == MaxProperties {
			break
		}
		ck := clean(k)
		if ck == "" || len(ck) > MaxPropertyKeyLength {
			continue
		}
		if _, ok := res[ck]; ok {
			continue
		}
		res[ck] = truncate(clean(props[k]), MaxPropertyValueLength)
	}
	if len(res) == 0 {
		return nil
	}
	return res
}

func fileEvidence(path, sha256 string) *fex.File {
	path = clean(path)
	if len(path) > MaxFilePathLength {
		path = ""
	}
	sha256 = strings.ToLower(clean(sha256))
	if !isSha256(sha256) {
		sha256 = ""
	}
	if path == "" && sha256 == "" {
		return nil
	}
	return &fex.File{Path: path, Sha256: sha256}
}

func isSha256(s string) bool {
	if len(s) != 64 {
		return false
	}
	_, err := hex.DecodeString(s)
	return err == nil
}

// severityNames reverses severities onto the canonical name of each rating.
var severityNames = func() map[fex.SeverityRating]string {
	res := make(map[fex.SeverityRating]string, len(severities))
	for name, rating := range severities {
		res[rating] = name
	}
	// info and informational are aliases of none.
	res[fex.SeverityRating_SEVERITY_RATING_NONE] = "none"
	return res
}()

// categoryNames reverses categories.
var categoryNames = func() map[fex.FindingDetail_Category]string {
	res := make(map[fex.FindingDetail_Category]string, len(categories))
	for name, category := range categories {
		res[category] = name
	}
	return res
}()

// Normalize gives a FindingExchange that did not come from the
// finding.exchange resource, such as one a provider streamed, the shape and
// the bounds of one that did: it reads the values Convert takes from the
// document and converts them. So both routes store the same fields, bounded
// the same way.
//
// What Convert does not take is dropped: the MRN, timestamps, the status,
// affected components, remediations, sub-findings, scan errors, every
// evidence but the first file evidence and, of that one, everything but its
// path and SHA-256 (in particular its contents: no matched content is
// stored). The ref is the group id. A reference keeps its URL, or its name
// when it has no URL. A category or severity rating that has no
// finding.exchange name is rejected, an unset one reads as empty.
//
// A document that is not a FindingExchange (a VulnerabilityExchange) is
// rejected: the scan file stores findings only. Errors wrap ErrInvalid.
func Normalize(doc *fex.FindingDocument) (*fex.FindingExchange, error) {
	f := doc.GetFex()
	if f == nil {
		return nil, fmt.Errorf("%w: only finding exchange documents are stored", ErrInvalid)
	}

	v := Values{
		ID:          f.GetId(),
		Source:      f.GetSource().GetName(),
		Ref:         f.GetRef(),
		Summary:     f.GetSummary(),
		Description: f.GetDetails().GetDescription(),
		Properties:  f.GetDetails().GetProperties(),
	}
	if c := f.GetDetails().GetCategory(); c != fex.FindingDetail_CATEGORY_UNSPECIFIED {
		name, ok := categoryNames[c]
		if !ok {
			return nil, fmt.Errorf("%w: category %s is not supported", ErrInvalid, c)
		}
		v.Category = name
	}
	if r := f.GetDetails().GetSeverity().GetRating(); r != fex.SeverityRating_SEVERITY_RATING_UNSPECIFIED {
		name, ok := severityNames[r]
		if !ok {
			return nil, fmt.Errorf("%w: severity %s is not supported", ErrInvalid, r)
		}
		v.Severity = name
	}
	for _, r := range f.GetDetails().GetReferences() {
		if u := r.GetUrl(); u != "" {
			v.References = append(v.References, u)
		} else {
			v.References = append(v.References, r.GetName())
		}
	}
	for _, e := range f.GetEvidences() {
		if file := e.GetFile(); file != nil {
			v.FilePath, v.FileSha256 = file.GetPath(), file.GetSha256()
			break
		}
	}
	return Convert(v)
}
