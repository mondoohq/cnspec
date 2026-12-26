// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

// Package nullentry finds null entries in the lists and maps of a decoded YAML
// document.
package nullentry

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
)

// Check returns an error that names the first null entry in a list or map anywhere in
// v, such as "policies[0].groups[1] is null", or nil. YAML decodes such an entry,
// for example a "-" with nothing after it, to a nil pointer.
func Check(v any) error {
	if path := find(reflect.ValueOf(v), ""); path != "" {
		return fmt.Errorf("%s is null", path)
	}
	return nil
}

func find(v reflect.Value, path string) string {
	switch v.Kind() {
	case reflect.Pointer:
		if !v.IsNil() {
			return find(v.Elem(), path)
		}
	case reflect.Struct:
		t := v.Type()
		for i := range t.NumField() {
			field := t.Field(i)
			if !field.IsExported() {
				continue
			}
			name := fieldName(field)
			if path != "" {
				name = path + "." + name
			}
			if found := find(v.Field(i), name); found != "" {
				return found
			}
		}
	case reflect.Slice:
		if elem := v.Type().Elem().Kind(); elem != reflect.Pointer && elem != reflect.Struct {
			return ""
		}
		for i := range v.Len() {
			entry, name := v.Index(i), fmt.Sprintf("%s[%d]", path, i)
			if entry.Kind() == reflect.Pointer && entry.IsNil() {
				return name
			}
			if found := find(entry, name); found != "" {
				return found
			}
		}
	case reflect.Map:
		if elem := v.Type().Elem().Kind(); v.Type().Key().Kind() != reflect.String || elem != reflect.Pointer && elem != reflect.Struct {
			return ""
		}
		keys := v.MapKeys()
		slices.SortFunc(keys, func(a, b reflect.Value) int { return strings.Compare(a.String(), b.String()) })
		for _, key := range keys {
			entry, name := v.MapIndex(key), fmt.Sprintf("%s[%s]", path, key)
			if entry.Kind() == reflect.Pointer && entry.IsNil() {
				return name
			}
			if found := find(entry, name); found != "" {
				return found
			}
		}
	}
	return ""
}

// fieldName is the name of the field in the document.
func fieldName(field reflect.StructField) string {
	for _, tag := range []string{"yaml", "json"} {
		if name, _, _ := strings.Cut(field.Tag.Get(tag), ","); name != "" && name != "-" {
			return name
		}
	}
	return strings.ToLower(field.Name)
}
