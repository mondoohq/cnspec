// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package termtext

import "fmt"

// Linef is fmt.Sprintf with Line applied to every string in args, for a line
// that names things cnspec did not name. Values of other types, and the format
// itself, stay as they are.
func Linef(format string, args ...any) string {
	clean := make([]any, len(args))
	for i, arg := range args {
		if s, ok := arg.(string); ok {
			arg = Line(s)
		}
		clean[i] = arg
	}
	return fmt.Sprintf(format, clean...)
}
