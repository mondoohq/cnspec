// Copyright Mondoo, Inc. 2024, 2027
// SPDX-License-Identifier: BUSL-1.1

package upstream

import (
	"context"

	mondoogql "go.mondoo.com/mondoo-go"
	"go.mondoo.com/mql/providers-sdk/v1/upstream/gql"
)

// What a search of Mondoo Platform's checks takes and returns at most.
const (
	MaxSearchWords = 12
	MaxSearchBytes = 500
	MaxSearchLimit = 50
)

// SearchQueriesInput is the input of the searchQueries query; the GraphQL
// client takes the type's name from it.
type SearchQueriesInput struct {
	ScopeMrn mondoogql.String `json:"scopeMrn"`
	Words    mondoogql.String `json:"words"`
	Kind     SearchQueryKind  `json:"kind"`
	Limit    mondoogql.Int    `json:"limit"`
}

// SearchQueryKind is whether a query is a check or collects data.
type SearchQueryKind string

const SearchQueryKindCheck SearchQueryKind = "CHECK"

// FoundCheck is a check the search found, without its MQL. Checks with the same
// title in several policies are one result, with all those policies.
type FoundCheck struct {
	// Mrn is the check's in one of the policies.
	Mrn      string
	Title    string
	Policies []FoundCheckPolicy
}

// FoundCheckPolicy is a policy that has a found check, the enabled ones first.
type FoundCheckPolicy struct {
	Mrn      string
	Name     string
	IsPublic bool // provided by Mondoo, not the customer's own
	Enabled  bool // in the scope
}

// SearchChecks finds the checks a space or organization can use, best first:
// those Mondoo provides and its own, enabled or not. One of the words is enough
// for a match.
func SearchChecks(ctx context.Context, c *gql.MondooClient, scopeMrn, words string, limit int) ([]FoundCheck, error) {
	var q struct {
		SearchQueries struct {
			Queries []FoundCheck
		} `graphql:"searchQueries(input: $input)"`
	}
	err := c.Query(ctx, &q, map[string]any{"input": SearchQueriesInput{
		ScopeMrn: mondoogql.String(scopeMrn),
		Words:    mondoogql.String(words),
		Kind:     SearchQueryKindCheck,
		Limit:    mondoogql.Int(min(limit, MaxSearchLimit)),
	}})
	if err != nil {
		return nil, err
	}
	return q.SearchQueries.Queries, nil
}
