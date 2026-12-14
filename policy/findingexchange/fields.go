// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package findingexchange

import (
	"fmt"
)

// Fields are the finding.exchange fields a finding is read from.
var Fields = []string{
	"id", "source", "ref", "category", "severity", "summary", "description",
	"references", "filePath", "fileSha256", "properties",
}

// ValuesFromFields reads a finding through get, which returns the value of
// one field of the resource the way the runtime does: a string, []any of
// strings, or map[string]any of strings. A null value reads as empty. A
// field error, or a value of another type, fails the finding: a finding
// read partly would be stored as a different finding.
func ValuesFromFields(get func(field string) (any, error)) (Values, error) {
	var v Values
	var err error
	str := func(field string, dst *string) {
		if err != nil {
			return
		}
		var raw any
		if raw, err = get(field); err != nil {
			err = fmt.Errorf("finding.exchange.%s: %w", field, err)
			return
		}
		switch x := raw.(type) {
		case nil:
		case string:
			*dst = x
		default:
			err = fmt.Errorf("finding.exchange.%s: unexpected value of type %T", field, raw)
		}
	}
	str("id", &v.ID)
	str("source", &v.Source)
	str("ref", &v.Ref)
	str("category", &v.Category)
	str("severity", &v.Severity)
	str("summary", &v.Summary)
	str("description", &v.Description)
	str("filePath", &v.FilePath)
	str("fileSha256", &v.FileSha256)
	if err != nil {
		return Values{}, err
	}

	raw, err := get("references")
	if err != nil {
		return Values{}, fmt.Errorf("finding.exchange.references: %w", err)
	}
	switch x := raw.(type) {
	case nil:
	case []any:
		for _, e := range x {
			s, ok := e.(string)
			if !ok {
				return Values{}, fmt.Errorf("finding.exchange.references: unexpected entry of type %T", e)
			}
			v.References = append(v.References, s)
		}
	default:
		return Values{}, fmt.Errorf("finding.exchange.references: unexpected value of type %T", raw)
	}

	raw, err = get("properties")
	if err != nil {
		return Values{}, fmt.Errorf("finding.exchange.properties: %w", err)
	}
	switch x := raw.(type) {
	case nil:
	case map[string]any:
		if len(x) > 0 {
			v.Properties = make(map[string]string, len(x))
		}
		for k, e := range x {
			s, ok := e.(string)
			if !ok {
				return Values{}, fmt.Errorf("finding.exchange.properties[%q]: unexpected value of type %T", k, e)
			}
			v.Properties[k] = s
		}
	default:
		return Values{}, fmt.Errorf("finding.exchange.properties: unexpected value of type %T", raw)
	}
	return v, nil
}
