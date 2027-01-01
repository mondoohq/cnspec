// Copyright Mondoo, Inc. 2024, 2027
// SPDX-License-Identifier: BUSL-1.1

package upstream

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mondoo.com/mql/providers-sdk/v1/upstream"
	"go.mondoo.com/mql/providers-sdk/v1/upstream/gql"
)

func TestSearchChecks(t *testing.T) {
	var got struct {
		Query     string
		Variables struct{ Input map[string]any }
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.NoError(t, json.NewDecoder(r.Body).Decode(&got))
		_, _ = w.Write([]byte(`{"data":{"searchQueries":{"queries":[{"mrn":"//q/1","title":"No root login",
			"policies":[{"mrn":"//p/1","name":"Linux","isPublic":true,"enabled":false}]}]}}}`))
	}))
	defer srv.Close()
	client, err := gql.NewClient(&upstream.UpstreamConfig{
		ApiEndpoint: srv.URL,
		Creds:       &upstream.ServiceAccountCredentials{Token: "test"},
	}, srv.Client())
	require.NoError(t, err)

	found, err := SearchChecks(context.Background(), client, "//space", "root login", 90)
	require.NoError(t, err)
	assert.Equal(t, []FoundCheck{{Mrn: "//q/1", Title: "No root login",
		Policies: []FoundCheckPolicy{{Mrn: "//p/1", Name: "Linux", IsPublic: true}}}}, found)
	assert.Equal(t, "query($input:SearchQueriesInput!){searchQueries(input: $input){queries{mrn,title,policies{mrn,name,isPublic,enabled}}}}", got.Query)
	assert.Equal(t, map[string]any{"scopeMrn": "//space", "words": "root login", "kind": "CHECK", "limit": 50.0}, got.Variables.Input)
}
