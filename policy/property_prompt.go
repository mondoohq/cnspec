// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package policy

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"go.mondoo.com/mql/checksums"
	"go.mondoo.com/mql/llx"
	"go.mondoo.com/mql/types"
	"gopkg.in/yaml.v3"
)

// Fixed limits of the property kinds. A prompt's validation can tighten them,
// never loosen them.
const (
	// PropertyStringMaxBytes is the longest value of a string, and of every
	// item of a string list.
	PropertyStringMaxBytes = 256
	// PropertyTextMaxBytes is the longest value of a text.
	PropertyTextMaxBytes = 4096
	// PropertyListMaxItems is the most items a list kind can hold.
	PropertyListMaxItems = 64
	// PropertyHostnameMaxBytes is the longest host name (RFC 1123).
	PropertyHostnameMaxBytes = 253
)

var propertyKindNames = map[PropertyKind]string{
	PropertyKind_PROPERTY_KIND_UNSPECIFIED:   "unspecified",
	PropertyKind_PROPERTY_KIND_STRING:        "string",
	PropertyKind_PROPERTY_KIND_STRING_LIST:   "string_list",
	PropertyKind_PROPERTY_KIND_HOSTNAME_LIST: "hostname_list",
	PropertyKind_PROPERTY_KIND_TEXT:          "text",
	PropertyKind_PROPERTY_KIND_ENUM:          "enum",
	PropertyKind_PROPERTY_KIND_PATH:          "path",
}

// Name returns the name of the kind as it is written in a bundle, e.g.
// "hostname_list".
func (k PropertyKind) Name() string {
	if name, ok := propertyKindNames[k]; ok {
		return name
	}
	return strconv.Itoa(int(k))
}

// ParsePropertyKind parses a kind as it is written in a bundle. It also
// accepts the proto enum name, e.g. "PROPERTY_KIND_TEXT".
func ParsePropertyKind(name string) (PropertyKind, error) {
	if name == "" {
		return PropertyKind_PROPERTY_KIND_UNSPECIFIED, nil
	}
	lower := strings.ToLower(name)
	for k, v := range propertyKindNames {
		if v == lower {
			return k, nil
		}
	}
	if v, ok := PropertyKind_value[strings.ToUpper(name)]; ok {
		return PropertyKind(v), nil
	}
	return PropertyKind_PROPERTY_KIND_UNSPECIFIED, errors.New("unknown property kind: " + name)
}

// IsList reports whether a value of this kind is a list of strings. Every
// other kind holds a single string.
func (k PropertyKind) IsList() bool {
	return k == PropertyKind_PROPERTY_KIND_STRING_LIST || k == PropertyKind_PROPERTY_KIND_HOSTNAME_LIST
}

// MatchesType reports whether a property of the given compiled MQL type can
// hold a value of this kind: a list kind needs an array of strings, every
// other kind a string. An empty array literal compiles to an array of unset
// type, which a list kind accepts.
func (k PropertyKind) MatchesType(typ types.Type) bool {
	if k == PropertyKind_PROPERTY_KIND_UNSPECIFIED {
		return false
	}
	if k.IsList() {
		return typ == types.Array(types.String) || typ == types.Array(types.Unset)
	}
	return typ == types.String
}

func (k *PropertyKind) UnmarshalJSON(data []byte) error {
	var code int32
	if err := json.Unmarshal(data, &code); err == nil {
		*k = PropertyKind(code)
		return nil
	}

	var name string
	if err := json.Unmarshal(data, &name); err != nil {
		return errors.New("cannot parse property kind: " + string(data))
	}
	v, err := ParsePropertyKind(name)
	if err != nil {
		return err
	}
	*k = v
	return nil
}

func (k *PropertyKind) UnmarshalYAML(node *yaml.Node) error {
	var code int32
	if err := node.Decode(&code); err == nil {
		*k = PropertyKind(code)
		return nil
	}

	var name string
	if err := node.Decode(&name); err != nil {
		return errors.New("cannot parse property kind: " + node.Value)
	}
	v, err := ParsePropertyKind(name)
	if err != nil {
		return err
	}
	*k = v
	return nil
}

func (k PropertyKind) MarshalJSON() ([]byte, error) {
	return json.Marshal(k.Name())
}

func (k PropertyKind) MarshalYAML() (any, error) {
	return k.Name(), nil
}

// IsEmptyPropertyValue reports whether a value is the empty value of its
// kind, which means "not decided": an empty list, or a single empty string.
func IsEmptyPropertyValue(value []string) bool {
	return len(value) == 0 || (len(value) == 1 && value[0] == "")
}

// CompilePropertyPattern compiles a validation pattern the way it is
// applied: as RE2, anchored at both ends.
func CompilePropertyPattern(pattern string) (*regexp.Regexp, error) {
	return regexp.Compile(`^(?:` + pattern + `)$`)
}

// NormalizePropertyValue returns the value the way it is validated and
// delivered. A text has its line endings normalized from \r\n to \n.
func NormalizePropertyValue(kind PropertyKind, value []string) []string {
	if kind != PropertyKind_PROPERTY_KIND_TEXT {
		return value
	}
	res := make([]string, len(value))
	for i := range value {
		res[i] = strings.ReplaceAll(value[i], "\r\n", "\n")
	}
	return res
}

// ValidateValue checks a value against the fixed rules of the prompt's kind
// and its validation. A single-valued kind takes a value with exactly one
// element. The empty value means "not decided" and is never valid. A text
// is validated after NormalizePropertyValue.
func (p *PropertyPrompt) ValidateValue(value []string) error {
	if p == nil {
		return errors.New("property has no prompt")
	}
	if IsEmptyPropertyValue(value) {
		return errors.New("the value is empty, which means not decided")
	}

	kind := p.Kind
	v := p.Validation
	if v == nil {
		v = &PropertyValidation{}
	}

	if !kind.IsList() {
		if kind == PropertyKind_PROPERTY_KIND_UNSPECIFIED {
			return errors.New("the prompt has no kind")
		}
		if len(value) != 1 {
			return fmt.Errorf("a %s takes exactly one value, got %d", kind.Name(), len(value))
		}
	}

	switch kind {
	case PropertyKind_PROPERTY_KIND_STRING:
		re, err := compileOptionalPattern(v.Pattern)
		if err != nil {
			return err
		}
		return validatePropertyString(value[0], v.Pattern, re, v.MinLength, v.MaxLength)

	case PropertyKind_PROPERTY_KIND_STRING_LIST:
		if err := validatePropertyItems(value, v); err != nil {
			return err
		}
		re, err := compileOptionalPattern(v.ItemPattern)
		if err != nil {
			return err
		}
		for i := range value {
			if err := validatePropertyString(value[i], v.ItemPattern, re, 0, 0); err != nil {
				return fmt.Errorf("item %d: %w", i+1, err)
			}
		}
		return nil

	case PropertyKind_PROPERTY_KIND_HOSTNAME_LIST:
		if err := validatePropertyItems(value, v); err != nil {
			return err
		}
		for i := range value {
			if err := validatePropertyHost(value[i]); err != nil {
				return fmt.Errorf("item %d: %w", i+1, err)
			}
		}
		return nil

	case PropertyKind_PROPERTY_KIND_TEXT:
		return validatePropertyText(NormalizePropertyValue(kind, value)[0], v)

	case PropertyKind_PROPERTY_KIND_ENUM:
		for _, allowed := range v.Values {
			if value[0] == allowed {
				return nil
			}
		}
		return fmt.Errorf("%q is not one of the allowed values", value[0])

	case PropertyKind_PROPERTY_KIND_PATH:
		return validatePropertyPath(value[0], v.Under)

	default:
		return errors.New("unknown property kind " + kind.Name())
	}
}

func validatePropertyItems(value []string, v *PropertyValidation) error {
	if len(value) > PropertyListMaxItems {
		return fmt.Errorf("the list has %d items, at most %d are allowed", len(value), PropertyListMaxItems)
	}
	if v.MinItems != 0 && uint32(len(value)) < v.MinItems {
		return fmt.Errorf("the list has %d items, at least %d are required", len(value), v.MinItems)
	}
	if v.MaxItems != 0 && uint32(len(value)) > v.MaxItems {
		return fmt.Errorf("the list has %d items, at most %d are allowed", len(value), v.MaxItems)
	}
	seen := make(map[string]struct{}, len(value))
	for i := range value {
		if _, ok := seen[value[i]]; ok {
			return fmt.Errorf("the list holds %q twice", value[i])
		}
		seen[value[i]] = struct{}{}
	}
	return nil
}

// hasControlChar reports whether s holds a control character (U+0000 to
// U+001F, U+007F), other than the ones allowed.
func hasControlChar(s string, allowed ...rune) bool {
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			if slices.Contains(allowed, r) {
				continue
			}
			return true
		}
	}
	return false
}

// compileOptionalPattern compiles a validation pattern, or returns nil when
// none is set.
func compileOptionalPattern(pattern string) (*regexp.Regexp, error) {
	if pattern == "" {
		return nil, nil
	}
	re, err := CompilePropertyPattern(pattern)
	if err != nil {
		return nil, fmt.Errorf("invalid pattern: %w", err)
	}
	return re, nil
}

// validatePropertyString checks a single-line string. re is the compiled
// pattern, or nil, and pattern its source for the error message.
func validatePropertyString(s string, pattern string, re *regexp.Regexp, minLength uint32, maxLength uint32) error {
	if s == "" {
		return errors.New("the value is empty")
	}
	if !utf8.ValidString(s) {
		return errors.New("the value is not valid UTF-8")
	}
	if hasControlChar(s) {
		return errors.New("the value holds a control character")
	}
	if len(s) > PropertyStringMaxBytes {
		return fmt.Errorf("the value has %d bytes, at most %d are allowed", len(s), PropertyStringMaxBytes)
	}
	if minLength != 0 && uint32(len(s)) < minLength {
		return fmt.Errorf("the value has %d bytes, at least %d are required", len(s), minLength)
	}
	if maxLength != 0 && uint32(len(s)) > maxLength {
		return fmt.Errorf("the value has %d bytes, at most %d are allowed", len(s), maxLength)
	}
	if re != nil && !re.MatchString(s) {
		return fmt.Errorf("%q does not match the pattern %q", s, pattern)
	}
	return nil
}

func validatePropertyText(s string, v *PropertyValidation) error {
	if !utf8.ValidString(s) {
		return errors.New("the value is not valid UTF-8")
	}
	if hasControlChar(s, '\n') {
		return errors.New("the value holds a control character other than a newline")
	}
	if len(s) > PropertyTextMaxBytes {
		return fmt.Errorf("the value has %d bytes, at most %d are allowed", len(s), PropertyTextMaxBytes)
	}
	if v.MaxLength != 0 && uint32(len(s)) > v.MaxLength {
		return fmt.Errorf("the value has %d bytes, at most %d are allowed", len(s), v.MaxLength)
	}
	lines := strings.Split(strings.TrimSuffix(s, "\n"), "\n")
	if v.MaxLines != 0 && uint32(len(lines)) > v.MaxLines {
		return fmt.Errorf("the value has %d lines, at most %d are allowed", len(lines), v.MaxLines)
	}
	for _, f := range v.Forbid {
		if f != "" && strings.Contains(s, f) {
			return fmt.Errorf("the value contains %q, which is not allowed", f)
		}
	}
	if v.Pattern != "" {
		re, err := compileOptionalPattern(v.Pattern)
		if err != nil {
			return err
		}
		for i, line := range lines {
			if !re.MatchString(line) {
				return fmt.Errorf("line %d does not match the pattern %q", i+1, v.Pattern)
			}
		}
	}
	return nil
}

var hostnameLabel = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?$`)

func validatePropertyHost(s string) error {
	if s == "" {
		return errors.New("the host is empty")
	}
	if strings.HasPrefix(s, "-") {
		return fmt.Errorf("%q starts with '-'", s)
	}
	if addr, err := netip.ParseAddr(s); err == nil {
		if addr.Zone() != "" {
			return fmt.Errorf("%q has an IPv6 zone, which is not allowed", s)
		}
		return nil
	}
	if len(s) > PropertyHostnameMaxBytes {
		return fmt.Errorf("%q has %d bytes, a host name has at most %d", s, len(s), PropertyHostnameMaxBytes)
	}
	for _, label := range strings.Split(s, ".") {
		if !hostnameLabel.MatchString(label) {
			return fmt.Errorf("%q is neither a valid host name nor an IP address", s)
		}
	}
	return nil
}

func isWindowsDrivePath(s string) bool {
	return len(s) >= 3 &&
		((s[0] >= 'A' && s[0] <= 'Z') || (s[0] >= 'a' && s[0] <= 'z')) &&
		s[1] == ':' && (s[2] == '\\' || s[2] == '/')
}

func validatePropertyPath(s string, under []string) error {
	if !utf8.ValidString(s) {
		return errors.New("the path is not valid UTF-8")
	}
	if hasControlChar(s) {
		return errors.New("the path holds a control character")
	}
	if !strings.HasPrefix(s, "/") && !isWindowsDrivePath(s) {
		return fmt.Errorf("%q is not an absolute path", s)
	}
	if strings.ContainsAny(s, "*?[") {
		return fmt.Errorf("%q holds a glob character", s)
	}
	for _, segment := range strings.FieldsFunc(s, func(r rune) bool { return r == '/' || r == '\\' }) {
		if segment == ".." {
			return fmt.Errorf("%q holds a '..' segment", s)
		}
	}
	if len(under) == 0 {
		return nil
	}
	for _, prefix := range under {
		if pathIsUnder(s, prefix) {
			return nil
		}
	}
	return fmt.Errorf("%q is not under any of the allowed paths", s)
}

// pathIsUnder reports whether path is prefix itself or lies below it. A
// prefix matches whole segments only: /etc/ssh does not hold /etc/sshd.
func pathIsUnder(path string, prefix string) bool {
	if prefix == "" {
		return false
	}
	if path == prefix {
		return true
	}
	if strings.HasSuffix(prefix, "/") || strings.HasSuffix(prefix, "\\") {
		return strings.HasPrefix(path, prefix)
	}
	return strings.HasPrefix(path, prefix+"/") || strings.HasPrefix(path, prefix+"\\")
}

// LiteralPropertyValue returns the value of a compiled property when its MQL
// is a literal string or a literal array of strings, such as `return ""` or
// `["a", "b"]`. ok is false for any other MQL, e.g. one that reads the asset.
// list says whether the literal is an array.
func LiteralPropertyValue(bundle *llx.CodeBundle) (value []string, list bool, ok bool) {
	code := bundle.GetCodeV2()
	if code == nil {
		return nil, false, false
	}
	entrypoints := code.Entrypoints()
	if len(entrypoints) != 1 {
		return nil, false, false
	}

	chunk := code.Chunk(entrypoints[0])
	if chunk == nil {
		return nil, false, false
	}
	if chunk.Call == llx.Chunk_FUNCTION && chunk.Id == "return" &&
		chunk.Function != nil && len(chunk.Function.Args) == 1 {
		ref, isRef := chunk.Function.Args[0].RefV2()
		if !isRef {
			return nil, false, false
		}
		chunk = code.Chunk(ref)
		if chunk == nil {
			return nil, false, false
		}
	}
	if chunk.Call != llx.Chunk_PRIMITIVE || chunk.Primitive == nil {
		return nil, false, false
	}

	prim := chunk.Primitive
	typ := types.Type(prim.Type)
	switch {
	case typ == types.String:
		return []string{string(prim.Value)}, false, true
	case typ.IsArray():
		res := make([]string, 0, len(prim.Array))
		for _, item := range prim.Array {
			if item == nil || types.Type(item.Type) != types.String {
				return nil, true, false
			}
			res = append(res, string(item.Value))
		}
		return res, true, true
	default:
		return nil, false, false
	}
}

// addChecksum adds the prompt to a content checksum.
func (p *PropertyPrompt) addChecksum(c checksums.Fast) checksums.Fast {
	if p == nil {
		return c
	}
	c = c.Add("prompt").
		Add(p.Question).
		Add(p.Help).
		AddUint(uint64(p.Kind))
	if p.Required {
		c = c.Add("required")
	}
	if v := p.Validation; v != nil {
		c = c.Add("validation").
			Add(v.Pattern).
			Add(v.ItemPattern).
			AddUint(uint64(v.MinLength)).
			AddUint(uint64(v.MaxLength)).
			AddUint(uint64(v.MinItems)).
			AddUint(uint64(v.MaxItems)).
			AddUint(uint64(v.MaxLines))
		for _, lst := range [][]string{v.Values, v.Forbid, v.Under} {
			c = c.AddUint(uint64(len(lst)))
			for _, s := range lst {
				c = c.Add(s)
			}
		}
	}
	c = c.AddUint(uint64(len(p.Suggestions)))
	for _, s := range p.Suggestions {
		c = c.Add(s.Label).AddUint(uint64(len(s.Value)))
		for _, v := range s.Value {
			c = c.Add(v)
		}
		if s.Recommended {
			c = c.Add("recommended")
		}
	}
	return c
}

// addSecretsChecksum adds the declared secrets to a content checksum.
func (r *Remediation) addSecretsChecksum(c checksums.Fast) checksums.Fast {
	if r == nil || len(r.Secrets) == 0 {
		return c
	}
	c = c.Add("secrets").AddUint(uint64(len(r.Secrets)))
	for _, s := range r.Secrets {
		c = c.Add(s.Name).Add(s.Format).Add(s.Question).Add(s.Help)
	}
	return c
}

// validationFields lists the validation fields each kind accepts.
var validationFields = map[PropertyKind][]string{
	PropertyKind_PROPERTY_KIND_STRING:        {"pattern", "min_length", "max_length"},
	PropertyKind_PROPERTY_KIND_STRING_LIST:   {"item_pattern", "min_items", "max_items"},
	PropertyKind_PROPERTY_KIND_HOSTNAME_LIST: {"min_items", "max_items"},
	PropertyKind_PROPERTY_KIND_TEXT:          {"pattern", "max_length", "max_lines", "forbid"},
	PropertyKind_PROPERTY_KIND_ENUM:          {"values"},
	PropertyKind_PROPERTY_KIND_PATH:          {"under"},
}

// setFields returns the names of the validation fields that are set.
func (v *PropertyValidation) setFields() []string {
	var res []string
	if v.Pattern != "" {
		res = append(res, "pattern")
	}
	if v.ItemPattern != "" {
		res = append(res, "item_pattern")
	}
	if v.MinLength != 0 {
		res = append(res, "min_length")
	}
	if v.MaxLength != 0 {
		res = append(res, "max_length")
	}
	if v.MinItems != 0 {
		res = append(res, "min_items")
	}
	if v.MaxItems != 0 {
		res = append(res, "max_items")
	}
	if v.MaxLines != 0 {
		res = append(res, "max_lines")
	}
	if len(v.Values) != 0 {
		res = append(res, "values")
	}
	if len(v.Forbid) != 0 {
		res = append(res, "forbid")
	}
	if len(v.Under) != 0 {
		res = append(res, "under")
	}
	return res
}

// ValidationErrors checks the prompt's validation against its kind: every
// field it sets applies to the kind, its patterns compile as RE2, and it
// tightens the fixed rules of the kind instead of loosening them. It does not
// check the question or the suggestions.
func (p *PropertyPrompt) ValidationErrors() []error {
	if p == nil {
		return nil
	}
	kind := p.Kind
	allowed, ok := validationFields[kind]
	if !ok {
		// a prompt without a known kind cannot be checked any further
		return nil
	}

	v := p.Validation
	if v == nil {
		v = &PropertyValidation{}
	}

	var errs []error
	for _, field := range v.setFields() {
		if !slices.Contains(allowed, field) {
			errs = append(errs, fmt.Errorf("validation field %s does not apply to kind %s", field, kind.Name()))
		}
	}

	for _, pattern := range []struct{ name, value string }{{"pattern", v.Pattern}, {"item_pattern", v.ItemPattern}} {
		if pattern.value == "" {
			continue
		}
		if _, err := CompilePropertyPattern(pattern.value); err != nil {
			errs = append(errs, fmt.Errorf("validation %s is not a valid RE2 expression: %w", pattern.name, err))
		}
	}

	maxLength := uint32(0)
	switch kind {
	case PropertyKind_PROPERTY_KIND_STRING:
		maxLength = PropertyStringMaxBytes
	case PropertyKind_PROPERTY_KIND_TEXT:
		maxLength = PropertyTextMaxBytes
	}
	if maxLength != 0 && v.MaxLength > maxLength {
		errs = append(errs, fmt.Errorf("validation max_length %d exceeds the limit of %d bytes for kind %s", v.MaxLength, maxLength, kind.Name()))
	}
	if v.MinLength != 0 && v.MaxLength != 0 && v.MinLength > v.MaxLength {
		errs = append(errs, fmt.Errorf("validation min_length %d is greater than max_length %d", v.MinLength, v.MaxLength))
	}
	if kind == PropertyKind_PROPERTY_KIND_STRING && v.MinLength > PropertyStringMaxBytes {
		errs = append(errs, fmt.Errorf("validation min_length %d exceeds the limit of %d bytes for kind %s", v.MinLength, PropertyStringMaxBytes, kind.Name()))
	}
	if kind.IsList() {
		if v.MaxItems > PropertyListMaxItems {
			errs = append(errs, fmt.Errorf("validation max_items %d exceeds the limit of %d items", v.MaxItems, PropertyListMaxItems))
		}
		if v.MinItems > PropertyListMaxItems {
			errs = append(errs, fmt.Errorf("validation min_items %d exceeds the limit of %d items", v.MinItems, PropertyListMaxItems))
		}
		if v.MinItems != 0 && v.MaxItems != 0 && v.MinItems > v.MaxItems {
			errs = append(errs, fmt.Errorf("validation min_items %d is greater than max_items %d", v.MinItems, v.MaxItems))
		}
	}

	if kind == PropertyKind_PROPERTY_KIND_ENUM {
		if len(v.Values) == 0 {
			errs = append(errs, errors.New("kind enum needs validation values"))
		}
		seen := map[string]struct{}{}
		for _, value := range v.Values {
			if err := validatePropertyString(value, "", nil, 0, 0); err != nil {
				errs = append(errs, fmt.Errorf("enum value %q is not valid: %w", value, err))
			}
			if _, ok := seen[value]; ok {
				errs = append(errs, fmt.Errorf("enum value %q is listed twice", value))
			}
			seen[value] = struct{}{}
		}
	}
	for _, f := range v.Forbid {
		if f == "" {
			errs = append(errs, errors.New("validation forbid holds an empty string"))
		}
	}
	for _, prefix := range v.Under {
		if err := validatePropertyPath(prefix, nil); err != nil {
			errs = append(errs, fmt.Errorf("validation under: %w", err))
		}
	}

	return errs
}
