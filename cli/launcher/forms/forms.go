// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

// Package forms turns a connector's declared flags and arguments into an input
// form: labelled fields grouped into target, credential and options. The
// generic form comes from the provider metadata alone; forms.yaml then
// overrides what the flags cannot say (grouping, labels, pickers, positional
// arguments).
package forms

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"

	"go.mondoo.com/mql/providers-sdk/v1/plugin"
	"gopkg.in/yaml.v3"
)

// connectorsJSON is generated from the provider registry (see gen/), so
// forms can be built without any provider installed.
//
//go:embed connectors.json
var connectorsJSON []byte

//go:embed forms.yaml
var formsYAML []byte

// Kind is how a field is answered. The names are part of the export contract.
type Kind string

const (
	KindText        Kind = "text"
	KindBool        Kind = "bool"
	KindChoice      Kind = "choice"
	KindMultiChoice Kind = "multi_choice"
	KindKeyValue    Kind = "key_value"
)

// Sections group fields, in this order.
const (
	SectionTarget     = "TARGET"
	SectionCredential = "CREDENTIAL"
	SectionOptions    = "OPTIONS"
)

var sectionOrder = map[string]int{SectionTarget: 0, SectionCredential: 1, SectionOptions: 2}

// Field is one question of a form. Other programs build forms from it.
type Field struct {
	Label string `json:"label"`
	Desc  string `json:"desc,omitempty"`
	// Flag is the long flag the value is passed as; empty for a positional
	// argument, whose place is Pos.
	Flag     string   `json:"flag,omitempty"`
	Pos      int      `json:"pos"`
	Kind     Kind     `json:"kind"`
	Options  []string `json:"options,omitempty"`
	Required bool     `json:"required,omitempty"`
	// Secret values must never be put on a command line.
	Secret bool `json:"secret,omitempty"`
	// Reference marks a field naming where a credential lives (a path, an id).
	Reference bool `json:"reference,omitempty"`
	// Special marks a field that is not an argument at all; its value only
	// travels in Env.
	Special string `json:"special,omitempty"`
	Env     string `json:"env,omitempty"`
	// DependsOn is the index of the field that ShowIf refers to.
	DependsOn int `json:"depends_on"`
	// Emit maps a chosen option to the argument it becomes; "" emits nothing.
	Emit    map[string]string `json:"emit,omitempty"`
	Section string            `json:"section,omitempty"`
	// ShowIf hides the field unless the DependsOn field holds one of these.
	ShowIf []string `json:"show_if,omitempty"`
	// Strict means Options is the complete set of valid values.
	Strict bool `json:"strict,omitempty"`
	// Source names a picker that suggests values found on this machine.
	Source string `json:"source,omitempty"`

	// Default is the flag's declared default, used to tell a changed toggle
	// from an untouched one.
	Default string `json:"-"`
}

// RunsCommand tells whether a field's value runs as a command on this
// machine: an MCP server started over stdio, or options passed to the
// system's ssh. The form points them out, whoever filled them in.
func RunsCommand(c Connector, f Field) bool {
	return (c.Name == "mcp" && f.Flag == "" && f.Pos == 1) || f.Flag == "system-transport-args"
}

// Connector is one connector of a provider, with what a form needs. Other
// programs build forms from it.
type Connector struct {
	plugin.Connector
	Provider string
	Category string
}

// ArgHint is the usage string after the connector name, e.g. "user@host".
func (c Connector) ArgHint() string {
	return strings.TrimSpace(strings.TrimPrefix(c.Use, c.Name))
}

// Spec is one connector's entry in forms.yaml. Every name in it refers to a
// flag the connector declares; see the tests.
type Spec struct {
	// Positional replaces the arguments derived from the usage string.
	Positional []Positional `yaml:"positional"`
	// Target and Credential move flags into those sections, in this order.
	Target     []string `yaml:"target"`
	Credential []string `yaml:"credential"`
	// Secret and NotSecret correct the name-based secret classifier.
	// NotSecret puts a value on the command line, so use it only for flags
	// that name where a credential lives.
	Secret    []string            `yaml:"secret"`
	NotSecret []string            `yaml:"not_secret"`
	Labels    map[string]string   `yaml:"labels"`
	Sources   map[string]string   `yaml:"sources"`
	Choices   map[string][]string `yaml:"choices"`
	Hide      []string            `yaml:"hide"`
	// ShowIf shows a flag only while the first positional holds one of the
	// listed values.
	ShowIf map[string][]string `yaml:"show_if"`
}

// Positional is an argument, or with Special set, a value that only travels
// in its Env variable.
type Positional struct {
	Label    string            `yaml:"label"`
	Desc     string            `yaml:"desc"`
	Required bool              `yaml:"required"`
	Special  string            `yaml:"special"`
	Env      string            `yaml:"env"`
	Options  []string          `yaml:"options"`
	Source   string            `yaml:"source"`
	Emit     map[string]string `yaml:"emit"`
	ShowIf   []string          `yaml:"show_if"`
}

// Overrides is forms.yaml.
type Overrides struct {
	// Categories lists, per category, the providers or connectors in it.
	Categories map[string][]string `yaml:"categories"`
	Connectors map[string]Spec     `yaml:"connectors"`
	// Renamed maps an old provider name to the one that replaced it.
	Renamed map[string]string `yaml:"renamed"`
}

// Sources are the picker ids a form may name. A renderer that does not
// implement one falls back to free text.
var Sources = []string{"aws.profile", "docker.context", "gcp.project", "k8s.context", "ssh.host"}

// CategoryOrder is the order categories are listed in.
var CategoryOrder = []string{
	"Hosts & Devices", "Containers & Kubernetes", "Cloud & Virtualization",
	"Infrastructure as Code", "Identity & Access", "SaaS",
	"Network & Security Devices", "Databases", "AI & LLM",
	"Developer & Supply Chain", "Other",
}

var overrides = mustOverrides()

func mustOverrides() Overrides {
	var o Overrides
	if err := yaml.Unmarshal(formsYAML, &o); err != nil {
		panic("forms.yaml: " + err.Error())
	}
	return o
}

// Categorize returns the category of a connector.
func Categorize(provider, connector string) string {
	for cat, names := range overrides.Categories {
		if slices.Contains(names, connector) {
			return cat
		}
	}
	for cat, names := range overrides.Categories {
		if slices.Contains(names, provider) {
			return cat
		}
	}
	return "Other"
}

// Embedded returns the providers in the embedded metadata. Other programs
// build forms from it.
func Embedded() []*plugin.Provider {
	var m struct {
		Providers []*plugin.Provider `json:"providers"`
	}
	if err := json.Unmarshal(connectorsJSON, &m); err != nil {
		panic("connectors.json: " + err.Error())
	}
	return m.Providers
}

// Catalog lists the connectors of the given providers, sorted by category and
// name. A provider later in the list replaces an earlier one of the same name,
// so installed providers can be layered over the embedded metadata. Other
// programs build forms from it.
func Catalog(providers ...[]*plugin.Provider) []Connector {
	byName := map[string]*plugin.Provider{}
	for _, list := range providers {
		for _, p := range list {
			if p != nil && p.Name != "" {
				byName[p.Name] = p
			}
		}
	}
	for old, renamed := range overrides.Renamed {
		if byName[renamed] != nil {
			delete(byName, old) // the newer provider of the two
		}
	}
	var out []Connector
	for name, p := range byName {
		for _, c := range p.Connectors {
			if c.IsHidden || c.Name == "" {
				continue
			}
			out = append(out, Connector{Connector: c, Provider: name, Category: Categorize(name, c.Name)})
		}
	}
	rank := func(cat string) int {
		if i := slices.Index(CategoryOrder, cat); i >= 0 {
			return i
		}
		return len(CategoryOrder)
	}
	sort.Slice(out, func(i, j int) bool {
		if ri, rj := rank(out[i].Category), rank(out[j].Category); ri != rj {
			return ri < rj
		}
		if (out[i].Name == "local") != (out[j].Name == "local") {
			return out[i].Name == "local"
		}
		return out[i].Name < out[j].Name
	})
	return out
}

// Build returns the form of a connector and whether forms.yaml shaped it.
// Other programs build forms from it.
func Build(c Connector) ([]Field, bool) {
	fields := genericFields(c)
	spec, curated := overrides.Connectors[c.Name]
	if curated {
		fields = applySpec(fields, c, spec)
	}
	for i := range fields {
		f := &fields[i]
		// A list with nothing to pick from is typed instead.
		if f.Kind == KindMultiChoice && len(f.Options) == 0 && f.Source == "" {
			f.Kind = KindText
			if f.Desc != "" && !strings.Contains(strings.ToLower(f.Desc), "comma") {
				f.Desc += " (comma separated)"
			}
		}
	}
	return dropAskPass(fields), curated
}

// dropAskPass leaves out --ask-pass: cnspec runs without a terminal to
// prompt on, and the password field takes the password instead.
func dropAskPass(fields []Field) []Field {
	i := slices.IndexFunc(fields, func(f Field) bool { return f.Flag == "ask-pass" })
	if i < 0 {
		return fields
	}
	fields = slices.Delete(fields, i, i+1)
	for j := range fields {
		if fields[j].DependsOn > i {
			fields[j].DependsOn--
		}
	}
	return fields
}

func genericFields(c Connector) []Field {
	var out []Field
	// Every required positional plus one optional slot; a large MaxArgs
	// usually encodes sub-commands, which forms.yaml models instead.
	labels := positionalLabels(c)
	if n := int(c.MinArgs) + 1; len(labels) > n {
		labels = labels[:n]
	}
	for i, label := range labels {
		out = append(out, Field{
			Label: label, Pos: i, Kind: KindText,
			Required: uint(i) < c.MinArgs, Section: SectionTarget, DependsOn: -1,
		})
	}
	for _, fl := range c.Flags {
		if fl.Option&(plugin.FlagOption_Hidden|plugin.FlagOption_Deprecated) != 0 || inertPrompt(fl) {
			continue
		}
		out = append(out, fieldForFlag(fl))
	}
	// --discover is added to every connector by the CLI, so it is not in Flags.
	if len(c.Discovery) > 0 {
		opts := []string{"auto", "all"}
		for _, d := range c.Discovery {
			if !slices.Contains(opts, d) {
				opts = append(opts, d)
			}
		}
		out = append(out, Field{
			Label: "discover", Desc: "Discover nested assets", Flag: "discover",
			Kind: KindMultiChoice, Options: opts, Section: SectionOptions,
		})
	}
	return out
}

// inertPrompt reports an "ask-*" toggle nothing acts on: mql only prompts for
// --ask-pass and for flags marked AskInput.
func inertPrompt(fl plugin.Flag) bool {
	return fl.Type == plugin.FlagType_Bool && strings.HasPrefix(fl.Long, "ask-") &&
		fl.Long != "ask-pass" && fl.Option&plugin.FlagOption_AskInput == 0
}

func fieldForFlag(fl plugin.Flag) Field {
	f := Field{
		Label: fl.Long, Desc: fl.Desc, Flag: fl.Long, Default: fl.Default,
		Required:  fl.Option&plugin.FlagOption_Required != 0,
		Secret:    isSecret(fl),
		Reference: isReference(fl),
		Section:   SectionOptions,
		Kind:      KindText,
	}
	if f.Secret {
		f.Section = SectionCredential
	}
	switch fl.Type {
	case plugin.FlagType_Bool:
		f.Kind = KindBool
	case plugin.FlagType_List:
		f.Kind = KindMultiChoice
	case plugin.FlagType_KeyValue:
		f.Kind = KindKeyValue
	}
	return f
}

// positionalLabels names the positional arguments from the usage string, or
// numbers them when the usage string does not line up with the argument count.
func positionalLabels(c Connector) []string {
	n := max(int(c.MaxArgs), int(c.MinArgs))
	if n == 0 {
		return nil
	}
	hint := c.ArgHint()
	tokens := strings.Fields(hint)
	switch {
	case len(tokens) == n:
		return tokens
	case n == 1 && hint != "":
		return []string{hint}
	}
	out := make([]string, n)
	for i := range out {
		out[i] = "argument " + strconv.Itoa(i+1)
	}
	return out
}

var (
	strongSecretWords = []string{"secret", "password", "passwd", "passphrase", "token", "api-key", "apikey"}
	weakSecretWords   = []string{"private-key", "credential"}
	referenceWords    = []string{"-path", "-file", "-name", "-id", "-mode", "-method", "-url", "-type"}
)

// isSecret guesses from a flag's name whether its value is a credential.
// forms.yaml corrects the guess per connector.
func isSecret(fl plugin.Flag) bool {
	if fl.Type == plugin.FlagType_Bool || fl.Type == plugin.FlagType_Int {
		return false
	}
	if fl.Option&plugin.FlagOption_Password != 0 {
		return true
	}
	if isReference(fl) {
		return false
	}
	name := strings.ToLower(fl.Long)
	for _, w := range strongSecretWords {
		if strings.HasSuffix(name, w) || strings.Contains(name, w+"-") {
			return true
		}
	}
	if strings.Contains(name, "cert") || strings.HasSuffix(name, "-ca") {
		return false
	}
	for _, w := range weakSecretWords {
		if strings.Contains(name, w) {
			return true
		}
	}
	return false
}

// isReference reports a flag that names where a credential is (a path, an id)
// rather than holding it.
func isReference(fl plugin.Flag) bool {
	name := strings.ToLower(fl.Long)
	for _, ref := range referenceWords {
		if strings.Contains(name, ref) {
			return true
		}
	}
	desc := strings.ToLower(fl.Desc)
	return strings.Contains(desc, "path to") || strings.Contains(desc, "file path") || strings.Contains(desc, "path of")
}

// fullEmit lists every option in the emit table: forms.yaml names only the
// options that become an argument, and the rest emit nothing ("").
func fullEmit(p Positional) map[string]string {
	if p.Emit == nil {
		return nil
	}
	emit := make(map[string]string, len(p.Options))
	for _, o := range p.Options {
		emit[o] = p.Emit[o]
	}
	return emit
}

func applySpec(fields []Field, c Connector, s Spec) []Field {
	// Without positional overrides, a connector that needs no argument shows
	// none: its derived slots only describe sub-commands nobody modelled.
	if len(s.Positional) > 0 || c.MinArgs == 0 {
		fields = slices.DeleteFunc(fields, func(f Field) bool { return f.Flag == "" })
	}
	if len(s.Positional) > 0 {
		pos := make([]Field, len(s.Positional))
		prev := -1 // the last real argument, which the next one depends on
		for i, p := range s.Positional {
			f := Field{
				Label: p.Label, Desc: p.Desc, Required: p.Required, Options: p.Options,
				ShowIf: p.ShowIf, Special: p.Special, Env: p.Env, Emit: fullEmit(p),
				Source: p.Source, Pos: i, Section: SectionTarget, Kind: KindText, DependsOn: prev,
			}
			if p.Special != "" {
				f.DependsOn = 0
			} else {
				prev = i
			}
			if len(p.Options) > 0 || p.Source != "" {
				f.Kind = KindChoice
				f.Strict = len(p.Options) > 0 && p.Source == ""
			}
			pos[i] = f
		}
		fields = append(pos, fields...)
	}

	at := func(flag string) *Field {
		for i := range fields {
			if fields[i].Flag == flag {
				return &fields[i]
			}
		}
		return nil
	}
	promote := func(f *Field) {
		if f.Kind == KindText {
			f.Kind = KindChoice
		}
	}
	for _, flag := range s.Secret {
		if f := at(flag); f != nil {
			f.Secret, f.Section = true, SectionCredential
		}
	}
	for _, flag := range s.NotSecret {
		if f := at(flag); f != nil && f.Secret {
			f.Secret, f.Section = false, SectionOptions
		}
	}
	for _, flag := range s.Hide {
		if f := at(flag); f != nil {
			f.Section = ""
		}
	}
	for flag, label := range s.Labels {
		if f := at(flag); f != nil {
			f.Label = label
		}
	}
	for flag, src := range s.Sources {
		if f := at(flag); f != nil {
			f.Source = src
			promote(f)
		}
	}
	for flag, opts := range s.Choices {
		if f := at(flag); f != nil {
			f.Options = opts
			promote(f)
		}
	}
	for _, flag := range s.Target {
		// A secret stays a credential, whatever the spec says.
		if f := at(flag); f != nil && !f.Secret {
			f.Section = SectionTarget
		}
	}
	for _, flag := range s.Credential {
		if f := at(flag); f != nil {
			f.Section = SectionCredential
		}
	}
	for flag, when := range s.ShowIf {
		if f := at(flag); f != nil {
			f.ShowIf, f.DependsOn = when, 0
		}
	}

	fields = slices.DeleteFunc(fields, func(f Field) bool { return f.Section == "" })
	rank := map[string]int{}
	for i, flag := range append(slices.Clone(s.Target), s.Credential...) {
		rank[flag] = i
	}
	sort.SliceStable(fields, func(i, j int) bool { return fieldLess(fields[i], fields[j], rank) })
	return fields
}

// fieldLess orders by section, then positionals by position, then flags named
// in Target/Credential in that order, then everything else as declared.
func fieldLess(a, b Field, rank map[string]int) bool {
	if sa, sb := sectionOrder[a.Section], sectionOrder[b.Section]; sa != sb {
		return sa < sb
	}
	if (a.Flag == "") != (b.Flag == "") {
		return a.Flag == ""
	}
	if a.Flag == "" {
		return a.Pos < b.Pos
	}
	ra, aok := rank[a.Flag]
	rb, bok := rank[b.Flag]
	if aok != bok {
		return aok
	}
	return aok && ra < rb
}

// Lookup returns the connector with the given name or alias.
func Lookup(catalog []Connector, name string) (Connector, error) {
	for _, c := range catalog {
		if c.Name == name || slices.Contains(c.Aliases, name) {
			return c, nil
		}
	}
	return Connector{}, fmt.Errorf("unknown connector %q", name)
}
