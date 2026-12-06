// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package mqlshell

import (
	"go.mondoo.com/mql"
	"go.mondoo.com/mql/mqlc"
	"go.mondoo.com/mql/providers"
	"go.mondoo.com/mql/providers-sdk/v1/resources"
)

// Compiles tells whether src is MQL that compiles against the installed
// providers' schemas, without connecting to anything.
func Compiles(src string) bool {
	return CompilesWith(providers.Coordinator.Schema(), src)
}

// Warm loads the providers' schemas and the compiler, which take a moment
// the first time.
func Warm() { Compiles("asset.name") }

// CompilesWith tells whether src compiles against schema.
func CompilesWith(schema resources.ResourcesSchema, src string) bool {
	_, err := mqlc.Compile(src, mqlc.EmptyPropsHandler, mqlc.NewConfig(schema, mql.DefaultFeatures))
	return err == nil
}
