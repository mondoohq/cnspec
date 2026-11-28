// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package bundle

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"go.mondoo.com/cnspec/policy"
	"go.mondoo.com/mql/mqlc"
	"go.mondoo.com/mql/types"
)

// Property prompt rule IDs
const (
	PropertyPromptQuestionRuleID   = "property-prompt-question"
	PropertyPromptHelpRuleID       = "property-prompt-help"
	PropertyPromptKindRuleID       = "property-prompt-kind"
	PropertyPromptValidationRuleID = "property-prompt-validation"
	PropertyPromptSuggestionRuleID = "property-prompt-suggestion"
	PropertyPromptDefaultRuleID    = "property-prompt-default"
)

// Length limits of the prompt text, in characters.
const (
	MaxPropertyPromptQuestionLength = 300
	MaxPropertyPromptHelpLength     = 1000
)

type propertyPromptRule struct {
	ID          string
	Name        string
	Description string
}

var propertyPromptRules = []propertyPromptRule{
	{
		ID:          PropertyPromptQuestionRuleID,
		Name:        "Property prompt question",
		Description: fmt.Sprintf("A property prompt has a question of at most %d characters", MaxPropertyPromptQuestionLength),
	}, {
		ID:          PropertyPromptHelpRuleID,
		Name:        "Property prompt help length",
		Description: fmt.Sprintf("A property prompt's help has at most %d characters", MaxPropertyPromptHelpLength),
	}, {
		ID:          PropertyPromptKindRuleID,
		Name:        "Property prompt kind",
		Description: "A property prompt has a kind, and the kind agrees with the property's type: a list kind is an array of strings, every other kind a string",
	}, {
		ID:          PropertyPromptValidationRuleID,
		Name:        "Property prompt validation",
		Description: "A property prompt's validation applies to its kind, its patterns compile as RE2, and it tightens the kind's fixed rules instead of loosening them",
	}, {
		ID:          PropertyPromptSuggestionRuleID,
		Name:        "Property prompt suggestions",
		Description: "Every suggestion of a property prompt has a label and passes the validation, and at most one is recommended",
	}, {
		ID:          PropertyPromptDefaultRuleID,
		Name:        "Property prompt default",
		Description: "A required prompted property's MQL returns the empty value of its kind; an optional one's literal default passes the validation",
	},
}

// lintPropertyPrompts checks every property that carries a prompt. It
// compiles the property's MQL to compare its type with the prompt's kind and,
// when the MQL is a literal, its default with the validation. Compile errors
// are not reported here, bundle-compile-error already surfaces them.
func lintPropertyPrompts(conf mqlc.CompilerConfig, filename string, b *Bundle) []*Entry {
	var entries []*Entry

	visitProps := func(owner string, props []*Property) {
		for _, prop := range props {
			if prop == nil || prop.Prompt == nil {
				continue
			}
			entries = append(entries, lintPropertyPrompt(conf, filename, owner, prop)...)
		}
	}
	visitQuery := func(q *Mquery) {
		if q == nil {
			return
		}
		visitProps(fmt.Sprintf("query '%s'", queryDisplayID(q)), q.Props)
	}

	visitProps("the bundle", b.Props)
	for _, q := range b.Queries {
		visitQuery(q)
	}
	for _, p := range b.Policies {
		visitProps(fmt.Sprintf("policy '%s'", policyDisplayID(p)), p.Props)
		for _, group := range p.Groups {
			for _, q := range group.Checks {
				visitQuery(q)
			}
			for _, q := range group.Queries {
				visitQuery(q)
			}
		}
	}
	for _, pack := range b.Packs {
		visitProps(fmt.Sprintf("query pack '%s'", queryPackDisplayID(pack)), pack.Props)
		for _, q := range pack.Queries {
			visitQuery(q)
		}
		for _, group := range pack.Groups {
			for _, q := range group.Queries {
				visitQuery(q)
			}
		}
	}

	return entries
}

func lintPropertyPrompt(conf mqlc.CompilerConfig, filename string, owner string, prop *Property) []*Entry {
	var entries []*Entry
	subject := fmt.Sprintf("property '%s' of %s", propertyDisplayID(prop), owner)
	prompt := toPolicyPrompt(prop.Prompt)
	line, column := prop.Prompt.FileContext.Line, prop.Prompt.FileContext.Column
	if line == 0 {
		line, column = prop.FileContext.Line, prop.FileContext.Column
	}
	add := func(ruleID string, format string, args ...any) {
		entries = append(entries, &Entry{
			RuleID:   ruleID,
			Level:    LevelError,
			Message:  subject + ": " + fmt.Sprintf(format, args...),
			Location: []Location{{File: filename, Line: line, Column: column}},
		})
	}

	// question and help
	question := strings.TrimSpace(prompt.Question)
	switch {
	case question == "":
		add(PropertyPromptQuestionRuleID, "the prompt has no question")
	case utf8.RuneCountInString(question) > MaxPropertyPromptQuestionLength:
		add(PropertyPromptQuestionRuleID, "the question has %d characters, at most %d are allowed",
			utf8.RuneCountInString(question), MaxPropertyPromptQuestionLength)
	}
	if n := utf8.RuneCountInString(prompt.Help); n > MaxPropertyPromptHelpLength {
		add(PropertyPromptHelpRuleID, "the help has %d characters, at most %d are allowed", n, MaxPropertyPromptHelpLength)
	}

	// kind
	if prompt.Kind == policy.PropertyKind_PROPERTY_KIND_UNSPECIFIED {
		add(PropertyPromptKindRuleID, "the prompt has no kind")
		// nothing else can be checked without a kind
		return entries
	}
	if _, ok := policy.PropertyKind_name[int32(prompt.Kind)]; !ok {
		add(PropertyPromptKindRuleID, "the prompt has an unknown kind %d", int32(prompt.Kind))
		return entries
	}

	// validation
	validationErrs := prompt.ValidationErrors()
	for _, err := range validationErrs {
		add(PropertyPromptValidationRuleID, "%s", err.Error())
	}

	// suggestions
	recommended := 0
	for i, s := range prompt.Suggestions {
		name := fmt.Sprintf("suggestion %d", i+1)
		if s.Label != "" {
			name = fmt.Sprintf("suggestion '%s'", s.Label)
		} else {
			add(PropertyPromptSuggestionRuleID, "%s has no label", name)
		}
		if s.Recommended {
			recommended++
		}
		// a broken validation would report every suggestion again
		if len(validationErrs) == 0 {
			if err := prompt.ValidateValue(s.Value); err != nil {
				add(PropertyPromptSuggestionRuleID, "%s is not a valid value: %s", name, err.Error())
			}
		}
	}
	if recommended > 1 {
		add(PropertyPromptSuggestionRuleID, "%d suggestions are recommended, at most one may be", recommended)
	}

	// the property's MQL: its type and its default
	if prop.Mql == "" {
		return entries
	}
	bundle, err := mqlc.Compile(prop.Mql, nil, conf)
	if err != nil || bundle.GetCodeV2() == nil {
		return entries
	}
	typ := types.Any
	if eps := bundle.CodeV2.Entrypoints(); len(eps) == 1 {
		typ = bundle.CodeV2.Chunk(eps[0]).Type()
	}
	if !prompt.Kind.MatchesType(typ) {
		want := "a string"
		if prompt.Kind.IsList() {
			want = "an array of strings"
		}
		add(PropertyPromptKindRuleID, "kind %s needs %s, but the property's MQL returns %s",
			prompt.Kind.Name(), want, typ.Label())
		return entries
	}

	value, _, isLiteral := policy.LiteralPropertyValue(bundle)
	if prompt.Required {
		if !isLiteral || !policy.IsEmptyPropertyValue(value) {
			empty := `""`
			if prompt.Kind.IsList() {
				empty = "[]"
			}
			add(PropertyPromptDefaultRuleID, "the property is required, so its MQL must return the empty value %s, which means not decided", empty)
		}
	} else if isLiteral && len(validationErrs) == 0 {
		if err := prompt.ValidateValue(value); err != nil {
			add(PropertyPromptDefaultRuleID, "the default is not a valid value: %s; give a valid default or set required", err.Error())
		}
	}

	return entries
}

func propertyDisplayID(p *Property) string {
	if p.Uid != "" {
		return p.Uid
	}
	if p.Mrn != "" {
		return p.Mrn
	}
	return fmt.Sprintf("at line %d", p.FileContext.Line)
}

func toPolicyPrompt(p *PropertyPrompt) *policy.PropertyPrompt {
	if p == nil {
		return nil
	}
	res := &policy.PropertyPrompt{
		Question: p.Question,
		Help:     p.Help,
		Kind:     p.Kind,
		Required: p.Required,
	}
	if v := p.Validation; v != nil {
		res.Validation = &policy.PropertyValidation{
			Pattern:     v.Pattern,
			ItemPattern: v.ItemPattern,
			MinLength:   v.MinLength,
			MaxLength:   v.MaxLength,
			MinItems:    v.MinItems,
			MaxItems:    v.MaxItems,
			MaxLines:    v.MaxLines,
			Values:      v.Values,
			Forbid:      v.Forbid,
			Under:       v.Under,
		}
	}
	for _, s := range p.Suggestions {
		if s == nil {
			continue
		}
		res.Suggestions = append(res.Suggestions, &policy.PropertySuggestion{
			Value:       s.Value,
			Label:       s.Label,
			Recommended: s.Recommended,
		})
	}
	return res
}
