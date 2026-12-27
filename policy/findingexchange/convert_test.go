// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package findingexchange

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mondoo.com/cnspec/upload/report_conversion"
	"go.mondoo.com/mql/providers-sdk/v1/upstream/fex"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
)

const eicarSha = "275a021bbfb6489e54d471899f7db9d1663fc695ec2fe2a2c4538aabf651fd0f"

func TestConvert_EveryField(t *testing.T) {
	// Synthetic: every field given; source, category, severity and digest in
	// mixed case, the way a rule author might write them.
	got, err := Convert(Values{
		ID:          "f-1",
		Source:      " YARA ",
		Ref:         "EICAR_Test_File",
		Category:    "Malware",
		Severity:    "HIGH",
		Summary:     "EICAR test file",
		Description: "Matches the EICAR test string",
		References:  []string{"https://www.eicar.org/download-anti-malware-testfile/", " ", ""},
		FilePath:    "/tmp/eicar.com",
		FileSha256:  strings.ToUpper(eicarSha),
		Properties:  map[string]string{"namespace": "test"},
	})
	require.NoError(t, err)

	want := &fex.FindingExchange{
		Id:      "f-1",
		Ref:     "EICAR_Test_File",
		GroupId: "EICAR_Test_File",
		Summary: "EICAR test file",
		Status:  fex.Status_STATUS_AFFECTED,
		Source:  &fex.Source{Name: "yara"},
		Details: &fex.FindingDetail{
			Category: fex.FindingDetail_CATEGORY_MALWARE,
			Severity: &fex.Severity{
				Source: &fex.Source{Name: "yara"},
				Rating: fex.SeverityRating_SEVERITY_RATING_HIGH,
			},
			Description: "Matches the EICAR test string",
			References: []*fex.Reference{{
				Name: "https://www.eicar.org/download-anti-malware-testfile/",
				Url:  "https://www.eicar.org/download-anti-malware-testfile/",
			}},
			Properties: map[string]string{"namespace": "test"},
		},
		Evidences: []*fex.Evidence{{Details: &fex.Evidence_File{File: &fex.File{
			Path: "/tmp/eicar.com", Sha256: eicarSha,
		}}}},
	}
	assert.True(t, proto.Equal(want, got), "got %v", got)
	require.NoError(t, report_conversion.Validate(Document(got)))
}

func TestConvert_EmptyOptionalFields(t *testing.T) {
	// Synthetic: only the required fields, as finding.exchange(source, ref)
	// reads with every other field empty.
	got, err := Convert(Values{ID: "0123456789abcdef", Source: "yara", Ref: "minimal_rule"})
	require.NoError(t, err)

	want := &fex.FindingExchange{
		Id:      "0123456789abcdef",
		Ref:     "minimal_rule",
		GroupId: "minimal_rule",
		Summary: "minimal_rule",
		Status:  fex.Status_STATUS_AFFECTED,
		Source:  &fex.Source{Name: "yara"},
		Details: &fex.FindingDetail{Category: fex.FindingDetail_CATEGORY_SECURITY},
	}
	assert.True(t, proto.Equal(want, got), "got %v", got)
	assert.Nil(t, got.Details.Severity, "an unknown severity stays unset")
	assert.Empty(t, got.Evidences)
	require.NoError(t, report_conversion.Validate(Document(got)),
		"the defaults exist to satisfy the importer's required fields")
}

func TestConvert_Enums(t *testing.T) {
	// Synthetic: every category and severity name the resource accepts.
	for name, want := range map[string]fex.FindingDetail_Category{
		"security":      fex.FindingDetail_CATEGORY_SECURITY,
		"vulnerability": fex.FindingDetail_CATEGORY_VULNERABILITY,
		"advisory":      fex.FindingDetail_CATEGORY_ADVISORY,
		"threat":        fex.FindingDetail_CATEGORY_THREAT,
		"malware":       fex.FindingDetail_CATEGORY_MALWARE,
		"informational": fex.FindingDetail_CATEGORY_INFORMATIONAL,
		"secret":        fex.FindingDetail_CATEGORY_SECRET,
		"":              fex.FindingDetail_CATEGORY_SECURITY,
	} {
		got, err := Convert(Values{ID: "i", Source: "s", Ref: "r", Category: name})
		require.NoError(t, err, name)
		assert.Equal(t, want, got.Details.Category, name)
	}
	for name, want := range map[string]fex.SeverityRating{
		"critical":      fex.SeverityRating_SEVERITY_RATING_CRITICAL,
		"high":          fex.SeverityRating_SEVERITY_RATING_HIGH,
		"medium":        fex.SeverityRating_SEVERITY_RATING_MEDIUM,
		"low":           fex.SeverityRating_SEVERITY_RATING_LOW,
		"none":          fex.SeverityRating_SEVERITY_RATING_NONE,
		"info":          fex.SeverityRating_SEVERITY_RATING_NONE,
		"informational": fex.SeverityRating_SEVERITY_RATING_NONE,
	} {
		got, err := Convert(Values{ID: "i", Source: "s", Ref: "r", Severity: name})
		require.NoError(t, err, name)
		assert.Equal(t, want, got.Details.Severity.GetRating(), name)
		assert.Equal(t, "s", got.Details.Severity.GetSource().GetName(), name)
	}
}

func TestConvert_Rejected(t *testing.T) {
	// Synthetic: what Convert refuses, and that every refusal is ErrInvalid.
	for name, v := range map[string]Values{
		"no id":            {Source: "s", Ref: "r"},
		"blank id":         {ID: "  ", Source: "s", Ref: "r"},
		"no source":        {ID: "i", Ref: "r"},
		"no ref":           {ID: "i", Source: "s"},
		"long id":          {ID: strings.Repeat("i", MaxIDLength+1), Source: "s", Ref: "r"},
		"long source":      {ID: "i", Source: strings.Repeat("s", MaxSourceLength+1), Ref: "r"},
		"long ref":         {ID: "i", Source: "s", Ref: strings.Repeat("r", MaxRefLength+1)},
		"unknown category": {ID: "i", Source: "s", Ref: "r", Category: "weird"},
		"unknown severity": {ID: "i", Source: "s", Ref: "r", Severity: "urgent"},
	} {
		_, err := Convert(v)
		assert.ErrorIs(t, err, ErrInvalid, name)
	}

	// At the bound is fine.
	_, err := Convert(Values{ID: strings.Repeat("i", MaxIDLength), Source: strings.Repeat("s", MaxSourceLength), Ref: strings.Repeat("r", MaxRefLength)})
	assert.NoError(t, err)
}

func TestConvert_Bounds(t *testing.T) {
	// Synthetic: oversized free text is truncated on a UTF-8 boundary, lists
	// are cut, oversized entries dropped, a bad digest and an impossible path
	// left out of the evidence.
	longSummary := strings.Repeat("é", MaxSummaryLength) // 2 bytes each
	refs := []string{strings.Repeat("u", MaxReferenceLength+1)}
	for range MaxReferences + 5 {
		refs = append(refs, "https://e.com")
	}
	props := map[string]string{strings.Repeat("k", MaxPropertyKeyLength+1): "dropped"}
	for i := range MaxProperties + 5 {
		props[string(rune('A'+i))] = strings.Repeat("v", MaxPropertyValueLength+10)
	}

	got, err := Convert(Values{
		ID: "i", Source: "s", Ref: "r",
		Summary:     longSummary,
		Description: strings.Repeat("d", MaxDescriptionLength+1),
		References:  refs,
		Properties:  props,
		FilePath:    "/" + strings.Repeat("p", MaxFilePathLength),
		FileSha256:  "not-a-digest",
	})
	require.NoError(t, err)

	assert.Equal(t, MaxSummaryLength, len(got.Summary))
	assert.True(t, strings.HasSuffix(got.Summary, "é"), "no split rune")
	assert.Len(t, got.Details.Description, MaxDescriptionLength)
	assert.Len(t, got.Details.References, MaxReferences)
	for _, r := range got.Details.References {
		assert.Equal(t, "https://e.com", r.Url)
	}
	assert.Len(t, got.Details.Properties, MaxProperties)
	assert.Equal(t, strings.Repeat("v", MaxPropertyValueLength), got.Details.Properties["A"])
	assert.NotContains(t, got.Details.Properties, strings.Repeat("k", MaxPropertyKeyLength+1))
	assert.Empty(t, got.Evidences, "neither path nor digest survived, so there is no evidence")

	// A good digest without a path is still evidence; an odd-length or
	// non-hex digest is not.
	got, err = Convert(Values{ID: "i", Source: "s", Ref: "r", FileSha256: eicarSha})
	require.NoError(t, err)
	require.Len(t, got.Evidences, 1)
	assert.Equal(t, eicarSha, got.Evidences[0].GetFile().GetSha256())
	got, err = Convert(Values{ID: "i", Source: "s", Ref: "r", FilePath: "/a", FileSha256: strings.Repeat("z", 64)})
	require.NoError(t, err)
	assert.Equal(t, &fex.File{Path: "/a"}, got.Evidences[0].GetFile())
}

func TestConvert_InvalidUTF8(t *testing.T) {
	// Synthetic: a Linux file name need not be UTF-8; proto3 refuses to
	// marshal such a string, so it is repaired before it is stored.
	got, err := Convert(Values{ID: "i", Source: "s", Ref: "r", FilePath: "/tmp/\xff\xfe.bin"})
	require.NoError(t, err)
	assert.Equal(t, "/tmp/�.bin", got.Evidences[0].GetFile().GetPath())
	_, err = proto.Marshal(Document(got))
	require.NoError(t, err)
}

func TestNormalize_StreamedDocument(t *testing.T) {
	// Synthetic: a document shaped like the one mql's streaming test provider
	// sends (providers/findings_test.go streamedFinding), plus every field
	// Normalize drops; no streaming provider has shipped yet.
	ts := timestamppb.New(time.Date(2026, 12, 14, 0, 0, 0, 0, time.UTC))
	doc := fex.FexToDocument(&fex.FindingExchange{
		Id:          fex.DeriveFindingID("EICAR", "/scan/eicar.com", eicarSha),
		Ref:         "EICAR",
		Mrn:         "//assets.example/attacker-chosen",
		GroupId:     "provider-group",
		Summary:     "",
		Status:      fex.Status_STATUS_FIXED,
		FirstSeenAt: ts,
		Source:      &fex.Source{Name: "yara", Url: "https://example.com"},
		Details: &fex.FindingDetail{
			Category:    fex.FindingDetail_CATEGORY_MALWARE,
			Severity:    &fex.Severity{Rating: fex.SeverityRating_SEVERITY_RATING_NONE, Score: 9.9, Vector: "v"},
			Description: "matched",
			References:  []*fex.Reference{{Name: "name only"}, {Name: "n", Url: "https://u"}},
			Properties:  map[string]string{"namespace": "test"},
		},
		Affects: []*fex.Affects{{Component: &fex.Component{Id: "c"}}},
		Evidences: []*fex.Evidence{
			{Details: &fex.Evidence_User{User: &fex.User{Name: "root"}}},
			{Details: &fex.Evidence_File{File: &fex.File{Path: "/scan/eicar.com", Sha256: eicarSha, Contents: "X5O!P%@AP", Size: 68}}},
			{Details: &fex.Evidence_File{File: &fex.File{Path: "/scan/second"}}},
		},
		SubFindings: []*fex.FindingExchange{{Id: "sub"}},
	})

	got, err := Normalize(doc)
	require.NoError(t, err)
	want := &fex.FindingExchange{
		Id:      fex.DeriveFindingID("EICAR", "/scan/eicar.com", eicarSha),
		Ref:     "EICAR",
		GroupId: "EICAR",
		Summary: "EICAR",
		Status:  fex.Status_STATUS_AFFECTED,
		Source:  &fex.Source{Name: "yara"},
		Details: &fex.FindingDetail{
			Category:    fex.FindingDetail_CATEGORY_MALWARE,
			Severity:    &fex.Severity{Source: &fex.Source{Name: "yara"}, Rating: fex.SeverityRating_SEVERITY_RATING_NONE},
			Description: "matched",
			References: []*fex.Reference{
				{Name: "name only", Url: "name only"},
				{Name: "https://u", Url: "https://u"},
			},
			Properties: map[string]string{"namespace": "test"},
		},
		Evidences: []*fex.Evidence{{Details: &fex.Evidence_File{File: &fex.File{
			Path: "/scan/eicar.com", Sha256: eicarSha,
		}}}},
	}
	assert.True(t, proto.Equal(want, got), "got %v", got)
	require.NoError(t, report_conversion.Validate(Document(got)))
}

func TestNormalize_SameAsConvert(t *testing.T) {
	// Synthetic: a finding converted from resource values and then normalized
	// is unchanged, for every category and severity name, so a finding
	// streamed with the same values as a finding.exchange is stored the same.
	for category := range categories {
		for severity := range severities {
			v := Values{ID: "i", Source: "yara", Ref: "r", Category: category, Severity: severity,
				Summary: "s", Description: "d", References: []string{"https://e.com"},
				FilePath: "/a", FileSha256: eicarSha, Properties: map[string]string{"k": "v"}}
			converted, err := Convert(v)
			require.NoError(t, err)
			normalized, err := Normalize(Document(converted))
			require.NoError(t, err)
			assert.True(t, proto.Equal(converted, normalized), "%s/%s: got %v", category, severity, normalized)
		}
	}
}

func TestNormalize_Rejected(t *testing.T) {
	// Synthetic: what Normalize refuses.
	for name, doc := range map[string]*fex.FindingDocument{
		"nil":              nil,
		"empty":            {},
		"vex":              fex.VexToDocument(&fex.VulnerabilityExchange{Id: "CVE-2026-1", Source: &fex.Source{Name: "yara"}}),
		"no ref":           fex.FexToDocument(&fex.FindingExchange{Id: "i", Source: &fex.Source{Name: "yara"}}),
		"long id":          fex.FexToDocument(&fex.FindingExchange{Id: strings.Repeat("i", MaxIDLength+1), Ref: "r", Source: &fex.Source{Name: "yara"}}),
		"unknown category": fex.FexToDocument(&fex.FindingExchange{Id: "i", Ref: "r", Source: &fex.Source{Name: "yara"}, Details: &fex.FindingDetail{Category: 99}}),
		"unknown severity": fex.FexToDocument(&fex.FindingExchange{Id: "i", Ref: "r", Source: &fex.Source{Name: "yara"}, Details: &fex.FindingDetail{Severity: &fex.Severity{Rating: 99}}}),
	} {
		_, err := Normalize(doc)
		assert.ErrorIs(t, err, ErrInvalid, name)
	}

	// The bounds are Convert's.
	got, err := Normalize(fex.FexToDocument(&fex.FindingExchange{Id: "i", Ref: "r", Source: &fex.Source{Name: "yara"},
		Summary: strings.Repeat("s", MaxSummaryLength+1)}))
	require.NoError(t, err)
	assert.Len(t, got.Summary, MaxSummaryLength)
}

func TestTruncate(t *testing.T) {
	assert.Equal(t, "abc", truncate("abc", 3))
	assert.Equal(t, "ab", truncate("abc", 2))
	assert.Equal(t, "a", truncate("aé", 2), "a two-byte rune is not split")
	assert.Equal(t, "", truncate("é", 1))
}
