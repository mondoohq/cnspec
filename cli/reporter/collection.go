// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package reporter

import (
	"encoding/json"
	"io"
	"os"

	"github.com/cockroachdb/errors"
	"go.mondoo.com/cnspec/policy"
)

// WriteCollection writes the complete report collection as JSON (json-full).
// It uses encoding/json, like the existing collection dumps and fixtures, and
// not (*ReportCollection).ToJSON, which drops the raw results.
func WriteCollection(data *policy.ReportCollection, out io.Writer) error {
	if data == nil {
		data = &policy.ReportCollection{}
	}
	enc := json.NewEncoder(out)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	return errors.Wrap(enc.Encode(data), "failed to write report collection")
}

// LoadCollectionFile reads a report written with --output json-full.
func LoadCollectionFile(path string) (*policy.ReportCollection, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	// json-v1/v2 share some keys with a collection and would decode into an
	// empty one, which looks like a scan where every asset failed.
	var keys map[string]json.RawMessage
	if err := json.Unmarshal(raw, &keys); err != nil {
		return nil, errors.Wrapf(err, "%s is not a JSON report", path)
	}
	if _, ok := keys["scores"]; ok {
		return nil, errors.Newf("%s is a reduced report; write it with --output json-full", path)
	}
	res := &policy.ReportCollection{}
	if err := json.Unmarshal(raw, res); err != nil {
		return nil, errors.Wrapf(err, "cannot read report %s", path)
	}
	return res, nil
}
