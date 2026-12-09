// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package bundle

import (
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"go.mondoo.com/mql/mqlc"
	"go.mondoo.com/mql/mqlc/parser"
	"go.mondoo.com/mql/providers-sdk/v1/plugin"
)

// FilterMatchesNoPlatformRuleID is for a filter that selects none of the
// platforms that the providers of the bundle can set on an asset.
const FilterMatchesNoPlatformRuleID = "filter-matches-no-platform"

// lintFilterPlatforms runs each filter of the bundle on one asset for each
// platform in the catalog. It reports each condition of a filter that is true
// for none of them, and a filter that selects none of them.
//
// A condition is a part of a filter between `&&` and `||`, such as
// `asset.platform == "tailscale"`. A condition that no platform satisfies can
// never pass, also when the filter can still be true through another side of
// an `||`. A family that is used as a platform is a frequent cause: the
// tailscale provider sets "tailscale-org", "tailscale-device" and
// "tailscale-user", and "tailscale" is only their family.
//
// The catalog is the list of platforms that a provider declares: the name,
// family, kind and runtime that it can set on an asset. The rule judges only
// MQL that reads nothing but these four fields of the asset. It finds that
// out with a schema that has only them: MQL that reads something else, such
// as asset.version or a resource of a provider, does not compile with that
// schema, and the rule leaves it alone. The compile of the bundle with the
// schema of the providers guards that part.
func lintFilterPlatforms(conf mqlc.CompilerConfig, filename string, b *Bundle, catalog []*plugin.PlatformInfo) []*Entry {
	schema := catalogSchema(conf.Schema)
	if len(catalog) == 0 || schema == nil {
		return nil
	}

	conf.Schema = schema
	lint := &filterPlatformLint{
		conf:     conf,
		filename: filename,
		assets:   catalogAssets(catalog),
		verdicts: map[string]filterVerdict{},
	}
	lint.addBundle(b)
	return lint.entries
}

// filterPlatformLint collects the findings of the rule in one bundle.
type filterPlatformLint struct {
	// conf has the schema of the catalog asset.
	conf     mqlc.CompilerConfig
	filename string
	assets   []catalogAsset
	// verdicts has the verdict of each filter that was judged. A bundle
	// repeats the same filter on many checks.
	verdicts map[string]filterVerdict
	entries  []*Entry
}

// filterVerdict is what the rule found for one filter.
type filterVerdict struct {
	// neverTrue are the conditions of the filter that are true for none of
	// the catalog assets, as MQL.
	neverTrue []string
	// selectsNone is true when each condition can be true, and the filter as
	// a whole is still true for none of the catalog assets.
	selectsNone bool
}

func (l *filterPlatformLint) addBundle(b *Bundle) {
	for _, q := range b.Queries {
		l.addQuery(q)
	}
	for _, p := range b.Policies {
		policy := fmt.Sprintf("policy '%s'", policyDisplayID(p))
		for i, group := range p.Groups {
			l.addFilters(fmt.Sprintf("%s %s", policy, groupDisplay(group.Uid, group.Title, i)), group.Filters)
			l.addQueries(group.Checks)
			l.addQueries(group.Queries)
		}
	}
	for _, pack := range b.Packs {
		queryPack := fmt.Sprintf("query pack '%s'", queryPackDisplayID(pack))
		l.addFilters(queryPack, pack.Filters)
		l.addQueries(pack.Queries)
		for i, group := range pack.Groups {
			l.addFilters(fmt.Sprintf("%s %s", queryPack, groupDisplay(group.Uid, group.Title, i)), group.Filters)
			l.addQueries(group.Queries)
		}
	}
}

func (l *filterPlatformLint) addQueries(queries []*Mquery) {
	for _, q := range queries {
		l.addQuery(q)
	}
}

func (l *filterPlatformLint) addQuery(q *Mquery) {
	if q == nil {
		return
	}
	l.addFilters(fmt.Sprintf("query '%s'", queryDisplayID(q)), q.Filters)
}

// addFilters adds the findings of each filter of the block. It reads the
// items in the order of their keys, so that the findings have a stable order.
func (l *filterPlatformLint) addFilters(subject string, filters *Filters) {
	if filters == nil {
		return
	}

	loc := []Location{{File: l.filename, Line: filters.FileContext.Line, Column: filters.FileContext.Column}}
	for _, key := range slices.Sorted(maps.Keys(filters.Items)) {
		filter := filters.Items[key]
		if filter == nil || filter.Mql == "" {
			continue
		}
		verdict := l.verdict(filter.Mql)
		sample := strings.Join(strings.Fields(filter.Mql), " ")
		for _, condition := range verdict.neverTrue {
			l.entries = append(l.entries, &Entry{
				RuleID:   FilterMatchesNoPlatformRuleID,
				Level:    LevelError,
				Message:  fmt.Sprintf("%s has a filter with a condition that none of the platforms of the required providers satisfies, so it can never pass: %s (in: %s)", subject, condition, sample),
				Location: loc,
			})
		}
		if verdict.selectsNone {
			l.entries = append(l.entries, &Entry{
				RuleID:   FilterMatchesNoPlatformRuleID,
				Level:    LevelError,
				Message:  fmt.Sprintf("%s has a filter that selects none of the platforms that the required providers can set on an asset, so it never applies: %s", subject, sample),
				Location: loc,
			})
		}
	}
}

// verdict returns the verdict of the filter. It judges each filter one time.
func (l *filterPlatformLint) verdict(mql string) filterVerdict {
	if verdict, ok := l.verdicts[mql]; ok {
		return verdict
	}
	verdict := l.judge(mql)
	l.verdicts[mql] = verdict
	return verdict
}

// judge runs each condition of the filter on the catalog assets, and then
// the filter as a whole. A filter that does not parse has no verdict:
// bundle-compile-error reports it.
func (l *filterPlatformLint) judge(mql string) filterVerdict {
	ast, err := parser.Parse(mql)
	if err != nil || ast == nil {
		return filterVerdict{}
	}

	var conditions []*parser.Expression
	for _, statement := range ast.Expressions {
		// This step changes each operator into a call, for example
		// `a && b` into `&&(a, b)`, also inside parentheses.
		if statement == nil || statement.IsEmpty() || statement.ProcessOperators() != nil {
			continue
		}
		conditions = appendConditions(conditions, statement)
	}

	var verdict filterVerdict
	for _, condition := range conditions {
		if l.isNeverTrue(&parser.AST{Expressions: []*parser.Expression{condition}}) {
			verdict.neverTrue = append(verdict.neverTrue, mqlOfExpression(condition))
		}
	}
	if len(verdict.neverTrue) == 0 {
		verdict.selectsNone = l.isNeverTrue(ast)
	}
	return verdict
}

// appendConditions adds the conditions of the expression: the expression
// itself, or the two sides of an `&&` or `||`, and their sides in turn.
func appendConditions(conditions []*parser.Expression, expression *parser.Expression) []*parser.Expression {
	left, right, ok := sidesOfAndOr(expression)
	if !ok {
		return append(conditions, expression)
	}
	conditions = appendConditions(conditions, left)
	return appendConditions(conditions, right)
}

// sidesOfAndOr returns the two sides of an expression that is `a && b` or
// `a || b`, in the call form that ProcessOperators gives it.
func sidesOfAndOr(expression *parser.Expression) (*parser.Expression, *parser.Expression, bool) {
	left, right, operator, ok := sidesOfOperator(expression)
	if !ok || (operator != "&&" && operator != "||") {
		return nil, nil, false
	}
	return left, right, true
}

// sidesOfOperator returns the two sides and the operator of an expression in
// the call form `operator(a, b)`.
func sidesOfOperator(expression *parser.Expression) (*parser.Expression, *parser.Expression, string, bool) {
	if expression == nil || len(expression.Operations) != 0 {
		return nil, nil, "", false
	}
	operand := expression.Operand
	if operand == nil || operand.Value == nil || operand.Value.Ident == nil || len(operand.Block) != 0 {
		return nil, nil, "", false
	}
	if _, isOperator := parser.Operators[*operand.Value.Ident]; !isOperator {
		return nil, nil, "", false
	}
	if len(operand.Calls) != 1 || len(operand.Calls[0].Function) != 2 {
		return nil, nil, "", false
	}
	args := operand.Calls[0].Function
	return args[0].Value, args[1].Value, *operand.Value.Ident, true
}

// isNeverTrue reports if the MQL is false for each catalog asset. It reports
// false when the rule cannot judge the MQL: it does not compile with the
// schema of the catalog asset, because it reads something else, or it has no
// result on an asset, because the catalog entry declares no kind or no
// runtime.
func (l *filterPlatformLint) isNeverTrue(ast *parser.AST) bool {
	code, err := mqlc.CompileAST(ast, nil, l.conf)
	if err != nil || code == nil || code.CodeV2 == nil {
		return false
	}
	for _, asset := range l.assets {
		if filterResult(code, l.conf, asset) != filterIsFalse {
			return false
		}
	}
	return true
}

// mqlOfExpression returns the expression as MQL, for a message. It writes the
// forms that a filter condition has, and "..." for a block.
func mqlOfExpression(expression *parser.Expression) string {
	if expression == nil {
		return ""
	}
	if left, right, operator, ok := sidesOfOperator(expression); ok {
		return mqlOfExpression(left) + " " + operator + " " + mqlOfExpression(right)
	}

	text := mqlOfOperand(expression.Operand)
	for _, operation := range expression.Operations {
		text += " " + mqlOfOperand(operation.Operand)
	}
	return text
}

func mqlOfOperand(operand *parser.Operand) string {
	if operand == nil {
		return ""
	}
	text := mqlOfValue(operand.Value)
	for _, call := range operand.Calls {
		switch {
		case call.Ident != nil:
			text += "." + *call.Ident
		case call.Accessor != nil:
			text += "[" + mqlOfExpression(call.Accessor) + "]"
		default:
			args := make([]string, len(call.Function))
			for i, arg := range call.Function {
				args[i] = mqlOfExpression(arg.Value)
			}
			text += "(" + strings.Join(args, ", ") + ")"
		}
	}
	if len(operand.Block) != 0 {
		text += " { ... }"
	}
	return text
}

func mqlOfValue(value *parser.Value) string {
	switch {
	case value == nil:
		return ""
	case value.String != nil:
		return strconv.Quote(*value.String)
	case value.Regex != nil:
		return "/" + *value.Regex + "/"
	case value.Ident != nil:
		return *value.Ident
	case value.Int != nil:
		return strconv.FormatInt(*value.Int, 10)
	case value.Float != nil:
		return strconv.FormatFloat(*value.Float, 'g', -1, 64)
	case value.Bool != nil:
		return strconv.FormatBool(*value.Bool)
	case value.Array != nil:
		items := make([]string, len(value.Array))
		for i, item := range value.Array {
			items[i] = mqlOfExpression(item)
		}
		return "[" + strings.Join(items, ", ") + "]"
	}
	return "..."
}
