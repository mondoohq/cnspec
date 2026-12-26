// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package bundle

import (
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/cockroachdb/errors"
	"go.mondoo.com/cnspec/policy"
	"go.mondoo.com/mql/utils/timex"
	"gopkg.in/yaml.v3"
)

// SortContents the queries, policies and queries' variants in the bundle.
func (p *Bundle) SortContents() {
	sort.SliceStable(p.Queries, func(i, j int) bool {
		if p.Queries[i].Mrn == "" || p.Queries[j].Mrn == "" {
			return p.Queries[i].Uid < p.Queries[j].Uid
		}
		return p.Queries[i].Mrn < p.Queries[j].Mrn
	})

	sort.SliceStable(p.Policies, func(i, j int) bool {
		if p.Policies[i].Mrn == "" || p.Policies[j].Mrn == "" {
			return p.Policies[i].Uid < p.Policies[j].Uid
		}
		return p.Policies[i].Mrn < p.Policies[j].Mrn
	})

	for _, q := range p.Queries {
		sort.SliceStable(q.Variants, func(i, j int) bool {
			if q.Variants[i].Mrn == "" || q.Variants[j].Mrn == "" {
				return q.Variants[i].Uid < q.Variants[j].Uid
			}
			return q.Variants[i].Mrn < q.Variants[j].Mrn
		})
	}
	for _, pl := range p.Policies {
		for _, g := range pl.Groups {
			for _, q := range g.Queries {
				sort.SliceStable(q.Variants, func(i, j int) bool {
					if q.Variants[i].Mrn == "" || q.Variants[j].Mrn == "" {
						return q.Variants[i].Uid < q.Variants[j].Uid
					}
					return q.Variants[i].Mrn < q.Variants[j].Mrn
				})
			}
			for _, c := range g.Checks {
				sort.SliceStable(c.Variants, func(i, j int) bool {
					if c.Variants[i].Mrn == "" || c.Variants[j].Mrn == "" {
						return c.Variants[i].Uid < c.Variants[j].Uid
					}
					return c.Variants[i].Mrn < c.Variants[j].Mrn
				})
			}
		}
	}
}

func (x *Impact) UnmarshalYAML(node *yaml.Node) error {
	defer x.addFileContext(node)

	var res int32
	if err := node.Decode(&res); err == nil {
		x.Value = &ImpactValue{Value: res}
		return nil
	}

	// prevent recursive calls into UnmarshalYAML with a placeholder type
	type tmp Impact
	if err := node.Decode((*tmp)(x)); err != nil {
		return err
	}

	return nil
}

func (v *Impact) MarshalYAML() (any, error) {
	if policy.Action(v.Action) == policy.Action_UNSPECIFIED && v.Scoring == policy.ScoringSystem_SCORING_UNSPECIFIED && v.Weight < 1 {
		if v.Value == nil {
			return nil, nil
		}
		return v.Value.Value, nil
	}
	return v, nil
}

func (x *ImpactValue) UnmarshalYAML(node *yaml.Node) error {
	x.addFileContext(node)
	var res int32
	if err := node.Decode(&res); err == nil {
		x.Value = res
		return nil
	}

	type tmp ImpactValue
	if err := node.Decode((*tmp)(x)); err != nil {
		return errors.Wrap(err, "can't unmarshal impact value")
	}
	return nil
}

func (x *Filters) UnmarshalYAML(node *yaml.Node) error {
	x.addFileContext(node)

	var str string
	err := node.Decode(&str)
	if err == nil {
		x.Items = map[string]*Mquery{}
		x.Items[""] = &Mquery{
			Mql: str,
		}
		return nil
	}

	// FIXME: DEPRECATED, remove in v9.0 vv
	// This old style of specifying filters is going to be removed, we
	// have an alternative with list and keys
	var arr []string
	err = node.Decode(&arr)
	if err == nil {
		x.Items = map[string]*Mquery{}
		for i := range arr {
			x.Items[strconv.Itoa(i)] = &Mquery{Mql: arr[i]}
		}
		// A null entry decodes to "" here. Keep it as null, so that the bundle is
		// rejected instead of getting an empty filter.
		if node.Kind == yaml.SequenceNode {
			for i, entry := range node.Content {
				if entry.Tag == "!!null" {
					x.Items[strconv.Itoa(i)] = nil
				}
			}
		}
		return nil
	}
	// ^^

	var list []*Mquery
	err = node.Decode(&list)
	if err == nil {
		x.Items = map[string]*Mquery{}
		for i := range list {
			x.Items[strconv.Itoa(i)] = list[i]
		}
		return nil
	}

	type tmp Filters
	if err := node.Decode((*tmp)(x)); err != nil {
		return errors.Wrap(err, "can't unmarshal filters")
	}
	return nil
}

func (v *Filters) MarshalYAML() (any, error) {
	if v.Items == nil {
		return nil, nil
	}

	res := make([]*Mquery, len(v.Items))
	i := 0
	for _, v := range v.Items {
		res[i] = v
		i++
	}

	if len(res) == 1 {
		return res[0].Mql, nil
	}

	return res, nil
}

func (x *Remediation) UnmarshalYAML(node *yaml.Node) error {
	x.addFileContext(node)

	var str string
	err := node.Decode(&str)
	if err == nil {
		x.Items = []*TypedDoc{{Id: "default", Desc: str}}
		return nil
	}

	// decode a slice of remediation types
	if err := node.Decode(&x.Items); err == nil {
		return nil
	}

	type tmp Remediation
	if err := node.Decode((*tmp)(x)); err != nil {
		return errors.Wrap(err, "can't unmarshal remediation")
	}
	return nil
}

func (x *Remediation) MarshalYAML() (any, error) {
	// Only secrets need the object form. Every remediation without them keeps
	// the string or list form it is written in.
	if len(x.Secrets) != 0 {
		type tmp Remediation
		return (*tmp)(x), nil
	}

	if len(x.Items) == 0 {
		return nil, nil
	}

	if len(x.Items) == 1 && x.Items[0].Id == "default" {
		return x.Items[0].Desc, nil
	}

	return x.Items, nil
}

func (x *RiskMagnitude) UnmarshalYAML(node *yaml.Node) error {
	x.addFileContext(node)

	var res float32
	if err := node.Decode(&res); err == nil {
		x.Value = res
		return nil
	}

	type tmp RiskMagnitude
	if err := node.Decode((*tmp)(x)); err != nil {
		return errors.Wrap(err, "can't unmarshal risk magnitude")
	}
	return nil
}

func (x *HumanTime) MarshalYAML() (any, error) {
	ts := time.Unix(x.Seconds, 0)
	utcTs := ts.UTC()
	var alias string
	if utcTs.Hour() == 0 && utcTs.Minute() == 0 && utcTs.Second() == 0 {
		alias = ts.UTC().Format(time.DateOnly)
	} else {
		alias = ts.Format(time.RFC3339)
	}

	node := yaml.Node{}
	err := node.Encode(alias)
	if err != nil {
		return nil, err
	}
	node.HeadComment = x.Comments.HeadComment
	node.LineComment = x.Comments.LineComment
	node.FootComment = x.Comments.FootComment
	return node, nil
}

func (x *HumanTime) UnmarshalYAML(node *yaml.Node) error {
	x.addFileContext(node)

	var i int64
	if err := node.Decode(&i); err == nil {
		x.Seconds = i
		return nil
	}

	var s string
	if err := node.Decode(&s); err != nil {
		return errors.New("failed to parse " + string(node.Value) + " as a time string: " + err.Error())
	}

	v, err := timex.Parse(s, "")
	if err != nil {
		return errors.New("failed to parse " + s + " as time: " + err.Error())
	}

	x.Seconds = v.Unix()
	return nil
}

// MarshalYAML cannot be a pointer since group types are assigned as non-pointer to PolicyGroup
func (x GroupType) MarshalYAML() (any, error) {
	value := policy.GroupType_name[int32(x)]
	value = strings.ToLower(value)

	node := yaml.Node{}
	err := node.Encode(value)
	if err != nil {
		return nil, err
	}

	return node, nil
}

// MarshalYAML cannot be a pointer since action are assigned as non-pointer to Mquery
func (x Action) MarshalYAML() (any, error) {
	value := policy.Action_name[int32(x)]
	value = strings.ToLower(value)

	// preview into the default in v12 but proto still uses ignore internally
	if value == "ignore" {
		value = "preview"
	}

	node := yaml.Node{}
	err := node.Encode(value)
	if err != nil {
		return nil, err
	}

	return node, nil
}

// MarshalYAML writes the short, lower-case reason name, e.g. "renumbered",
// which is also what bundle authors write. It cannot be a pointer since the
// reason is assigned as non-pointer to Migration.
func (x Migration_Reason) MarshalYAML() (any, error) {
	var value any = policy.MigrationReasonName(policy.Migration_Reason(x))
	if value == "" {
		// a value this version does not know is kept as its number, which
		// parses back to the same value
		value = int32(x)
	}

	node := yaml.Node{}
	err := node.Encode(value)
	if err != nil {
		return nil, err
	}

	return node, nil
}
