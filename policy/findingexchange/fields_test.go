// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package findingexchange

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func fieldsOf(m map[string]any) func(string) (any, error) {
	return func(field string) (any, error) {
		v, ok := m[field]
		if !ok {
			return nil, errors.New("no field " + field)
		}
		if err, ok := v.(error); ok {
			return nil, err
		}
		return v, nil
	}
}

func TestValuesFromFields(t *testing.T) {
	// Synthetic: field values in the shapes the runtime returns them.
	full := map[string]any{
		"id": "f-1", "source": "yara", "ref": "EICAR", "category": "malware", "severity": "high",
		"summary": "s", "description": "d", "references": []any{"https://e.com"},
		"filePath": "/tmp/x", "fileSha256": eicarSha, "properties": map[string]any{"k": "v"},
	}
	v, err := ValuesFromFields(fieldsOf(full))
	require.NoError(t, err)
	assert.Equal(t, Values{
		ID: "f-1", Source: "yara", Ref: "EICAR", Category: "malware", Severity: "high",
		Summary: "s", Description: "d", References: []string{"https://e.com"},
		FilePath: "/tmp/x", FileSha256: eicarSha, Properties: map[string]string{"k": "v"},
	}, v)

	// Nulls read as empty.
	nulls := map[string]any{}
	for _, f := range Fields {
		nulls[f] = nil
	}
	v, err = ValuesFromFields(fieldsOf(nulls))
	require.NoError(t, err)
	assert.Equal(t, Values{}, v)
}

func TestValuesFromFields_Errors(t *testing.T) {
	// Synthetic: a failed field or an unexpected type fails the finding.
	base := func() map[string]any {
		return map[string]any{
			"id": "f", "source": "s", "ref": "r", "category": "", "severity": "",
			"summary": "", "description": "", "references": []any{},
			"filePath": "", "fileSha256": "", "properties": map[string]any{},
		}
	}
	for name, mutate := range map[string]func(map[string]any){
		"field error":      func(m map[string]any) { m["summary"] = errors.New("gone") },
		"missing field":    func(m map[string]any) { delete(m, "ref") },
		"string type":      func(m map[string]any) { m["id"] = int64(1) },
		"references type":  func(m map[string]any) { m["references"] = "x" },
		"references entry": func(m map[string]any) { m["references"] = []any{1} },
		"references error": func(m map[string]any) { m["references"] = errors.New("gone") },
		"properties type":  func(m map[string]any) { m["properties"] = []any{} },
		"properties value": func(m map[string]any) { m["properties"] = map[string]any{"k": 1} },
		"properties error": func(m map[string]any) { m["properties"] = errors.New("gone") },
	} {
		m := base()
		mutate(m)
		_, err := ValuesFromFields(fieldsOf(m))
		assert.Error(t, err, name)
	}
	_, err := ValuesFromFields(fieldsOf(base()))
	assert.NoError(t, err, "the base case reads")
}
