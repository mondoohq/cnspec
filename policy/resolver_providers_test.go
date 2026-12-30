// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package policy_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mondoo.com/cnspec/internal/datalakes/inmemory"
	"go.mondoo.com/cnspec/policy"
	"go.mondoo.com/mql/llx"
	"go.mondoo.com/mql/providers-sdk/v1/resources"
	"go.mondoo.com/mql/providers-sdk/v1/testutils"
)

// Each execution query of a resolved policy names the providers that its code
// reads. The resolved policy is for one asset: it has the variant that
// matched, and not the one that did not.
//
// The schema of the test has the built-in resources and the resources of the
// os and the network provider.
func TestResolve_ExecutionQueriesNameTheirProviders(t *testing.T) {
	b := parseBundle(t, `
owner_mrn: //test.sth
policies:
- uid: policy-one
  groups:
  - filters: "true"
    checks:
    - uid: check-with-variants
    - uid: asset-has-purl
    - uid: users-below-the-limit
queries:
- uid: check-with-variants
  variants:
  - uid: variant-that-matches
  - uid: variant-that-does-not-match
- uid: variant-that-matches
  filters: "true"
  mql: service("sshd").installed
- uid: variant-that-does-not-match
  filters: asset.platform == "does-not-match"
  mql: tls("mondoo.com").certificates != empty
- uid: asset-has-purl
  mql: asset.purl != empty
- uid: users-below-the-limit
  mql: users.length < props.limit
  props:
  - uid: limit
    mql: return dns("mondoo.com").mx.length
`)
	variantThatMatches, variantThatDoesNotMatch := b.Queries[1], b.Queries[2]
	assetHasPurl, usersBelowTheLimit := b.Queries[3], b.Queries[4]
	limit := usersBelowTheLimit.Props[0]

	srv := initResolver(t, []*testAsset{{asset: "asset1", policies: []string{policyMrn("policy-one")}}}, []*policy.Bundle{b})
	rp, err := srv.Resolve(context.Background(), &policy.ResolveReq{
		PolicyMrn:    "asset1",
		AssetFilters: []*policy.Mquery{{Mql: "true"}},
	})
	require.NoError(t, err)
	queries := rp.ExecutionJob.Queries

	require.Len(t, queries, 4)
	assert.Equal(t, []string{"os"}, queries[variantThatMatches.CodeId].Providers)
	// The os provider adds the field purl to the asset resource of the core
	// provider.
	assert.Equal(t, []string{"core", "os"}, queries[assetHasPurl.CodeId].Providers)
	assert.Equal(t, []string{"os"}, queries[usersBelowTheLimit.CodeId].Providers)
	// A property is an execution query of its own.
	assert.Equal(t, []string{"network"}, queries[limit.CodeId].Providers)
	// The asset does not run the other variant, so the network provider of
	// that variant is in no execution query.
	assert.NotContains(t, queries, variantThatDoesNotMatch.CodeId)
}

// runtimeWithSchema is a runtime that compiles with another schema.
type runtimeWithSchema struct {
	llx.Runtime
	schema resources.ResourcesSchema
}

func (r runtimeWithSchema) Schema() resources.ResourcesSchema {
	return r.schema
}

// cloudProviderSchema returns the schema of the Linux mock (core, os,
// network) with a small part of the schemas of aws, azure, terraform, vsphere
// and gcp (testdata/provider-schemas). As the schema of a service, it has the
// version of each of those providers, apart from gcp.
func cloudProviderSchema() *resources.Schema {
	schema := &resources.Schema{
		Resources:        map[string]*resources.ResourceInfo{},
		Dependencies:     map[string]*resources.ProviderInfo{},
		ProviderVersions: map[string]string{},
		ProviderRoots:    map[string]string{},
	}
	schema.Add(testutils.LinuxMock().Schema())
	for _, name := range []string{"aws", "azure", "terraform", "vsphere", "gcp"} {
		schema.Add(testutils.MustLoadSchema(testutils.SchemaProvider{Path: "testdata/provider-schemas/" + name + ".lr"}))
	}
	schema.ProviderVersions["go.mondoo.com/mql/providers/aws"] = "13.2.0"
	schema.ProviderVersions["go.mondoo.com/mql/providers/azure"] = "13.1.0"
	schema.ProviderVersions["go.mondoo.com/mql/providers/terraform"] = "13.0.3"
	schema.ProviderVersions["go.mondoo.com/mql/providers/vsphere"] = "13.0.1"
	return schema
}

// The providers of an execution query are the ones that its code reads, for
// any provider: a cloud provider, two providers in one query, a provider next
// to the asset resource, a field that a provider adds to the asset resource,
// a variant, and a property of another provider than its check.
func TestResolve_ExecutionQueriesNameTheirProviders_CloudProviders(t *testing.T) {
	b := parseBundle(t, `
owner_mrn: //test.sth
policies:
- uid: policy-one
  groups:
  - filters: "true"
    checks:
    - uid: aws-account-has-an-id
    - uid: azure-subscription-has-a-name
    - uid: account-and-subscription
    - uid: aws-users-on-an-aws-asset
    - uid: asset-has-a-moid
    - uid: iam-check-with-variants
    - uid: users-below-the-number-of-aws-users
    - uid: gcp-project-has-an-id
queries:
- uid: aws-account-has-an-id
  mql: aws.account.id != ""
- uid: azure-subscription-has-a-name
  mql: azure.subscription.name != ""
- uid: account-and-subscription
  mql: aws.account.id != "" && azure.subscription.name != ""
- uid: aws-users-on-an-aws-asset
  mql: asset.platform == "aws" && aws.iam.users != empty
- uid: asset-has-a-moid
  mql: asset.vsphereMoid != ""
- uid: iam-check-with-variants
  variants:
  - uid: variant-for-the-aws-api
  - uid: variant-for-a-terraform-plan
- uid: variant-for-the-aws-api
  filters: "true"
  mql: aws.iam.users.length > 0
- uid: variant-for-a-terraform-plan
  filters: asset.platform == "terraform-plan"
  mql: terraform.plan.resourceChanges != empty
- uid: users-below-the-number-of-aws-users
  mql: users.length < props.limit
  props:
  - uid: limit
    mql: return aws.iam.users.length
- uid: gcp-project-has-an-id
  mql: gcp.project.id != ""
`)
	awsAccountHasAnID, azureSubscriptionHasAName, accountAndSubscription := b.Queries[0], b.Queries[1], b.Queries[2]
	awsUsersOnAnAwsAsset, assetHasAMoid := b.Queries[3], b.Queries[4]
	variantForTheAwsAPI, variantForATerraformPlan := b.Queries[6], b.Queries[7]
	usersBelowTheNumberOfAwsUsers, gcpProjectHasAnID := b.Queries[8], b.Queries[9]
	limit := usersBelowTheNumberOfAwsUsers.Props[0]

	_, srv, err := inmemory.NewServices(runtimeWithSchema{Runtime: testutils.LinuxMock(), schema: cloudProviderSchema()})
	require.NoError(t, err)
	ctx := context.Background()
	_, err = srv.SetBundle(ctx, b)
	require.NoError(t, err)
	_, err = srv.Assign(ctx, &policy.PolicyAssignment{AssetMrn: "asset1", PolicyMrns: []string{policyMrn("policy-one")}})
	require.NoError(t, err)

	rp, err := srv.Resolve(ctx, &policy.ResolveReq{
		PolicyMrn:    "asset1",
		AssetFilters: []*policy.Mquery{{Mql: "true"}},
	})
	require.NoError(t, err)
	queries := rp.ExecutionJob.Queries

	require.Len(t, queries, 9)
	assert.Equal(t, []string{"aws"}, queries[awsAccountHasAnID.CodeId].Providers)
	assert.Equal(t, []string{"azure"}, queries[azureSubscriptionHasAName.CodeId].Providers)
	assert.Equal(t, []string{"aws", "azure"}, queries[accountAndSubscription.CodeId].Providers)
	assert.Equal(t, []string{"aws", "core"}, queries[awsUsersOnAnAwsAsset.CodeId].Providers)
	// The vsphere provider adds the field to the asset resource of the core
	// provider.
	assert.Equal(t, []string{"core", "vsphere"}, queries[assetHasAMoid.CodeId].Providers)
	// The asset runs the variant for the AWS API, and not the one for a
	// Terraform plan. So no execution query names the terraform provider.
	assert.Equal(t, []string{"aws"}, queries[variantForTheAwsAPI.CodeId].Providers)
	assert.NotContains(t, queries, variantForATerraformPlan.CodeId)
	// The check reads the os provider, and its property the aws provider.
	assert.Equal(t, []string{"os"}, queries[usersBelowTheNumberOfAwsUsers.CodeId].Providers)
	assert.Equal(t, []string{"aws"}, queries[limit.CodeId].Providers)
	// mql names a provider by the version of its schema, or by the minimum
	// version of a resource. The test schema has neither for gcp, so the
	// query names no provider. The schema of installed providers has the
	// version of each one.
	assert.Empty(t, queries[gcpProjectHasAnID.CodeId].Providers)
}
