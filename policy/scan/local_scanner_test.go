// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package scan

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/stretchr/testify/suite"
	"go.mondoo.com/cnspec/policy"
	"go.mondoo.com/cnspec/policy/executor"
	"go.mondoo.com/mql"
	"go.mondoo.com/mql/discovery"
	"go.mondoo.com/mql/llx"
	"go.mondoo.com/mql/mqlc"
	"go.mondoo.com/mql/providers"
	"go.mondoo.com/mql/providers-sdk/v1/inventory"
	"go.mondoo.com/mql/providers-sdk/v1/recording"
	"go.mondoo.com/mql/providers-sdk/v1/testutils"
	"go.mondoo.com/mql/providers-sdk/v1/upstream"
)

func TestFilterPreprocess(t *testing.T) {
	// given
	filters := []string{
		"namespace1/policy1",
		"namespace2/policy2",
		"//registry.mondoo.com/namespace/namespace3/policies/policy3",
	}

	// when
	preprocessed := preprocessPolicyFilters(filters)

	// then
	assert.Equal(t, []string{
		"//registry.mondoo.com/namespace/namespace1/policies/policy1",
		"//registry.mondoo.com/namespace/namespace2/policies/policy2",
		"//registry.mondoo.com/namespace/namespace3/policies/policy3",
	}, preprocessed)
}

func TestGetUpstreamConfig(t *testing.T) {
	t.Run("with job creds", func(t *testing.T) {
		opts := []ScannerOption{
			AllowJobCredentials(),
		}

		pk, err := os.ReadFile("../testdata/private-key.p8")
		require.NoError(t, err)

		cert, err := os.ReadFile("../testdata/cert.pem")
		require.NoError(t, err)

		job := &Job{
			Inventory: &inventory.Inventory{
				Spec: &inventory.InventorySpec{
					UpstreamCredentials: &upstream.ServiceAccountCredentials{
						ApiEndpoint: "api",
						ScopeMrn:    "space-mrn",
						PrivateKey:  string(pk),
						Certificate: string(cert),
					},
				},
			},
		}
		scanner := NewLocalScanner(opts...)
		_, err = scanner.getUpstreamConfig(false, job)
		require.NoError(t, err)

		_, err = scanner.getUpstreamConfig(true, &Job{})
		require.NoError(t, err)
	})

	// Which field carries the space is a compatibility question, not a
	// formatting one: scope_mrn replaced parent_mrn, and service accounts
	// issued before that only ever carry the old one. Getting it wrong does not
	// fail loudly -- SpaceMrn just ends up empty and the scan reports nowhere --
	// so each of the three cases is pinned rather than inferred from NoError.
	t.Run("space mrn comes from scope_mrn, falling back to parent_mrn", func(t *testing.T) {
		pk, err := os.ReadFile("../testdata/private-key.p8")
		require.NoError(t, err)
		cert, err := os.ReadFile("../testdata/cert.pem")
		require.NoError(t, err)

		for _, tc := range []struct {
			name      string
			scopeMrn  string
			parentMrn string
			want      string
		}{
			{"scope_mrn only", "scope-mrn", "", "scope-mrn"},
			{"parent_mrn only, a service account issued before scope_mrn", "", "parent-mrn", "parent-mrn"},
			{"both set, scope_mrn wins", "scope-mrn", "parent-mrn", "scope-mrn"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				creds := &upstream.ServiceAccountCredentials{
					ApiEndpoint: "api",
					ScopeMrn:    tc.scopeMrn,
					PrivateKey:  string(pk),
					Certificate: string(cert),
				}
				creds.ParentMrn = tc.parentMrn //nolint:staticcheck // the field under test

				scanner := NewLocalScanner(AllowJobCredentials())
				conf, err := scanner.getUpstreamConfig(false, &Job{
					Inventory: &inventory.Inventory{
						Spec: &inventory.InventorySpec{UpstreamCredentials: creds},
					},
				})
				require.NoError(t, err)
				require.Equal(t, tc.want, conf.SpaceMrn)
			})
		}
	})
}

func TestDefaultConfig(t *testing.T) {
	t.Run("without opts", func(t *testing.T) {
		scanner := NewLocalScanner()
		require.NotNil(t, scanner)

		require.Equal(t, recording.Null{}, scanner.recording)
	})
}

func TestWithServerFeatures(t *testing.T) {
	t.Run("activates known server features on the context", func(t *testing.T) {
		ctx := mql.SetFeatures(context.Background(), mql.DefaultFeatures)
		ctx = withServerFeatures(ctx, []string{"TerraformResolveVars"})
		require.True(t, mql.GetFeatures(ctx).IsActive(mql.TerraformResolveVars))
	})

	t.Run("skips unknown features but keeps known ones", func(t *testing.T) {
		ctx := mql.SetFeatures(context.Background(), mql.DefaultFeatures)
		ctx = withServerFeatures(ctx, []string{"NotARealFeature", "TerraformResolveVars"})
		require.True(t, mql.GetFeatures(ctx).IsActive(mql.TerraformResolveVars))
	})

	t.Run("empty list returns the context unchanged", func(t *testing.T) {
		base := mql.SetFeatures(context.Background(), mql.DefaultFeatures)
		require.Equal(t, base, withServerFeatures(base, nil))
	})
}

// TestResolveServerScanParameters_NoUpstream verifies the pre-discovery hook is
// a no-op (context unchanged, nil services) for incognito / credential-less
// scans, so it can be safely called before asset discovery in every scan.
func TestResolveServerScanParameters_NoUpstream(t *testing.T) {
	s := NewLocalScanner()
	base := mql.SetFeatures(context.Background(), mql.DefaultFeatures)

	t.Run("nil upstream", func(t *testing.T) {
		ctx, services, spaceMrn, params, err := s.resolveServerScanParameters(base, nil)
		require.NoError(t, err)
		require.Equal(t, base, ctx)
		require.Nil(t, services)
		require.Empty(t, spaceMrn)
		require.Nil(t, params)
	})

	t.Run("incognito upstream", func(t *testing.T) {
		ctx, services, spaceMrn, params, err := s.resolveServerScanParameters(base, &upstream.UpstreamConfig{
			ApiEndpoint: "https://example.com",
			Incognito:   true,
		})
		require.NoError(t, err)
		require.Equal(t, base, ctx)
		require.Nil(t, services)
		require.Empty(t, spaceMrn)
		require.Nil(t, params)
	})
}

type LocalScannerSuite struct {
	suite.Suite
	ctx  context.Context
	conf mqlc.CompilerConfig
	job  *Job
}

func (s *LocalScannerSuite) SetupSuite() {
	s.ctx = context.Background()
	// @afiune by default, testutils.Local() returns a runtime with auto-update disabled we
	// need to update this function to accept a runtime, for now, patch it after initialization
	runtime := testutils.Local()
	providersRuntime := providers.DefaultRuntime()
	providersRuntime.AutoUpdate = providers.UpdateProvidersConfig{
		Enabled:         true,
		RefreshInterval: 60 * 60,
	}
	s.conf = mqlc.NewConfig(runtime.Schema(), mql.DefaultFeatures)
}

func (s *LocalScannerSuite) BeforeTest(suiteName, testName string) {
	s.job = &Job{
		Inventory: &inventory.Inventory{
			Spec: &inventory.InventorySpec{
				Assets: []*inventory.Asset{
					{
						Connections: []*inventory.Config{
							{
								Type: "k8s",
								Options: map[string]string{
									"path": "./testdata/1pod.yaml",
								},
								Discover: &inventory.Discovery{
									Targets: []string{"pods"},
								},
							},
						},
					},
				},
			},
		},
	}
}

func (s *LocalScannerSuite) TestRunIncognito_SharedQuery() {
	loader := policy.DefaultBundleLoader()
	bundle, err := loader.BundleFromPaths("./testdata/shared-query.mql.yaml")
	s.Require().NoError(err)

	_, err = bundle.CompileExt(context.Background(), policy.BundleCompileConf{
		CompilerConfig: s.conf,
		RemoveFailing:  true,
	})
	s.Require().NoError(err)

	s.job.Bundle = bundle
	bundleMap := bundle.ToMap()

	ctx := context.Background()
	scanner := NewLocalScanner(DisableProgressBar())
	res, err := scanner.RunIncognito(ctx, s.job)
	s.Require().NoError(err)
	s.Require().NotNil(res)

	full := res.GetFull()
	s.Require().NotNil(full)

	s.Equal(1, len(full.Reports))

	for k, r := range full.Reports {
		// Verify the score is 100
		s.Equal(uint32(100), r.GetScore().Value)

		p := full.ResolvedPolicies[k]

		// Get the code id for all the executed queries
		executedQueries := []string{}
		for qCodeId := range p.ExecutionJob.Queries {
			executedQueries = append(executedQueries, qCodeId)
		}

		expectedQueries := []string{
			bundleMap.Queries["//local.cnspec.io/run/local-execution/queries/sshd-01"].CodeId,
		}
		s.ElementsMatch(expectedQueries, executedQueries)
	}
}

func (s *LocalScannerSuite) TestRunIncognito_ExceptionGroups() {
	loader := policy.DefaultBundleLoader()
	bundle, err := loader.BundleFromPaths("./testdata/exception-groups.mql.yaml")
	s.Require().NoError(err)

	_, err = bundle.CompileExt(context.Background(), policy.BundleCompileConf{
		CompilerConfig: s.conf,
		RemoveFailing:  true,
	})
	s.Require().NoError(err)

	s.job.Bundle = bundle
	s.job.PolicyFilters = []string{"asset-policy"}

	ctx := context.Background()
	scanner := NewLocalScanner(DisableProgressBar())
	res, err := scanner.RunIncognito(ctx, s.job)
	s.Require().NoError(err)
	s.Require().NotNil(res)

	full := res.GetFull()
	s.Require().NotNil(full)

	s.Equal(1, len(full.Reports))

	for k, r := range full.Reports {
		// Verify the score is 100
		s.Equal(uint32(100), r.GetScore().Value)

		p := full.ResolvedPolicies[k]

		queryIdToReportingJob := map[string]*policy.ReportingJob{}
		for _, rj := range p.CollectorJob.ReportingJobs {
			_, ok := queryIdToReportingJob[rj.QrId]
			s.Require().False(ok)
			queryIdToReportingJob[rj.QrId] = rj
		}

		// Make sure the ignored query is ignored
		{
			queryRj := queryIdToReportingJob["//local.cnspec.io/run/local-execution/queries/ignored-query"]
			s.Require().NotNil(queryRj)

			parent := queryRj.Notify[0]
			parentJob := p.CollectorJob.ReportingJobs[parent]
			s.Require().NotNil(parentJob)
			s.Equal(policy.ScoringSystem_IGNORE_SCORE, parentJob.ChildJobs[queryRj.Uuid].Scoring)
		}
		// Make sure the ignored query is reported as disabled
		{
			queryRj := queryIdToReportingJob["//local.cnspec.io/run/local-execution/queries/deactivate-query"]
			s.Require().NotNil(queryRj)
			var child string
			for c := range queryRj.ChildJobs {
				child = c
				break
			}
			s.Equal(policy.ScoringSystem_DISABLED, queryRj.ChildJobs[child].Scoring)
		}
	}
}

func (s *LocalScannerSuite) TestRunIncognito_ExceptionGroups_RejectedReview() {
	loader := policy.DefaultBundleLoader()
	bundle, err := loader.BundleFromPaths("./testdata/exception-groups.mql.yaml")
	s.Require().NoError(err)

	bundle.Policies[1].Groups[1].ReviewStatus = policy.ReviewStatus_REJECTED
	bundle.Policies[1].Groups[2].ReviewStatus = policy.ReviewStatus_REJECTED

	_, err = bundle.CompileExt(context.Background(), policy.BundleCompileConf{
		CompilerConfig: s.conf,
		RemoveFailing:  true,
	})
	s.Require().NoError(err)

	s.job.Bundle = bundle
	s.job.PolicyFilters = []string{"asset-policy"}
	bundleMap := bundle.ToMap()

	ctx := context.Background()
	scanner := NewLocalScanner(DisableProgressBar())
	res, err := scanner.RunIncognito(ctx, s.job)
	s.Require().NoError(err)
	s.Require().NotNil(res)

	full := res.GetFull()
	s.Require().NotNil(full)

	s.Equal(1, len(full.Reports))

	for k, r := range full.Reports {
		// Verify the score is 33
		s.Equal(uint32(33), r.GetScore().Value)

		p := full.ResolvedPolicies[k]

		// Get the code id for all the executed queries
		executedQueries := []string{}
		for qCodeId := range p.ExecutionJob.Queries {
			executedQueries = append(executedQueries, qCodeId)
		}

		expectedQueries := []string{
			bundleMap.Queries["//local.cnspec.io/run/local-execution/queries/ignored-query"].CodeId,
			bundleMap.Queries["//local.cnspec.io/run/local-execution/queries/deactivate-query"].CodeId,
			bundleMap.Queries["//local.cnspec.io/run/local-execution/queries/sshd-score-01"].CodeId,
		}
		s.ElementsMatch(expectedQueries, executedQueries)

		queryIdToReportingJob := map[string]*policy.ReportingJob{}
		for _, rj := range p.CollectorJob.ReportingJobs {
			_, ok := queryIdToReportingJob[rj.QrId]
			s.Require().False(ok)
			queryIdToReportingJob[rj.QrId] = rj
		}

		// Make sure the ignored query is ignored
		queryRj := queryIdToReportingJob["//local.cnspec.io/run/local-execution/queries/ignored-query"]
		s.Require().NotNil(queryRj)

		parent := queryRj.Notify[0]
		parentJob := p.CollectorJob.ReportingJobs[parent]
		s.Require().NotNil(parentJob)
		impact, ok := parentJob.ChildJobs[queryRj.Uuid]
		s.Require().True(ok)
		s.Require().Nil(impact)
	}
}

func (s *LocalScannerSuite) TestRunIncognito_QueryExceptions() {
	loader := policy.DefaultBundleLoader()
	bundle, err := loader.BundleFromPaths("./testdata/exceptions.mql.yaml")
	s.Require().NoError(err)

	_, err = bundle.CompileExt(context.Background(), policy.BundleCompileConf{
		CompilerConfig: s.conf,
		RemoveFailing:  true,
	})
	s.Require().NoError(err)

	s.job.Bundle = bundle
	s.job.PolicyFilters = []string{"asset-policy"}

	ctx := context.Background()
	scanner := NewLocalScanner(DisableProgressBar())
	res, err := scanner.RunIncognito(ctx, s.job)
	s.Require().NoError(err)
	s.Require().NotNil(res)

	full := res.GetFull()
	s.Require().NotNil(full)

	s.Equal(1, len(full.Reports))

	for k, r := range full.Reports {
		// Verify the score is 100
		s.Equal(uint32(100), r.GetScore().Value)

		p := full.ResolvedPolicies[k]

		queryIdToReportingJob := map[string]*policy.ReportingJob{}
		for _, rj := range p.CollectorJob.ReportingJobs {
			_, ok := queryIdToReportingJob[rj.QrId]
			s.Require().False(ok)
			queryIdToReportingJob[rj.QrId] = rj
		}

		// Make sure the ignored query is ignored
		queryRj := queryIdToReportingJob["//local.cnspec.io/run/local-execution/queries/ignored-query"]
		s.Require().NotNil(queryRj)

		parent := queryRj.Notify[0]
		parentJob := p.CollectorJob.ReportingJobs[parent]
		s.Require().NotNil(parentJob)
		s.Equal(policy.ScoringSystem_IGNORE_SCORE, parentJob.ChildJobs[queryRj.Uuid].Scoring)
	}
}

func (s *LocalScannerSuite) TestRunIncognito_QueryExceptions_MultipleGroups() {
	loader := policy.DefaultBundleLoader()
	bundle, err := loader.BundleFromPaths("./testdata/exceptions-multiple-groups.mql.yaml")
	s.Require().NoError(err)

	_, err = bundle.CompileExt(context.Background(), policy.BundleCompileConf{
		CompilerConfig: s.conf,
		RemoveFailing:  true,
	})
	s.Require().NoError(err)

	s.job.Bundle = bundle
	s.job.PolicyFilters = []string{"asset-policy"}

	ctx := context.Background()
	scanner := NewLocalScanner(DisableProgressBar())
	res, err := scanner.RunIncognito(ctx, s.job)
	s.Require().NoError(err)
	s.Require().NotNil(res)

	full := res.GetFull()
	s.Require().NotNil(full)

	s.Equal(1, len(full.Reports))

	for k, r := range full.Reports {
		// Verify the score is 100
		s.Equal(uint32(100), r.GetScore().Value)

		p := full.ResolvedPolicies[k]

		queryIdToReportingJob := map[string]*policy.ReportingJob{}
		for _, rj := range p.CollectorJob.ReportingJobs {
			_, ok := queryIdToReportingJob[rj.QrId]
			s.Require().False(ok)
			queryIdToReportingJob[rj.QrId] = rj
		}

		// Make sure the ignored query is ignored
		queryRj := queryIdToReportingJob["//local.cnspec.io/run/local-execution/queries/ignored-query"]
		s.Require().NotNil(queryRj)

		{
			parent := queryRj.Notify[0]
			parentJob := p.CollectorJob.ReportingJobs[parent]
			s.Require().NotNil(parentJob)
			s.Equal(policy.ScoringSystem_IGNORE_SCORE, parentJob.ChildJobs[queryRj.Uuid].Scoring)
		}
		// Make sure the ignored query is reported as disabled
		{
			queryRj := queryIdToReportingJob["//local.cnspec.io/run/local-execution/queries/deactivate-query"]
			s.Require().NotNil(queryRj)
			var child string
			for c := range queryRj.ChildJobs {
				child = c
				break
			}
			s.Equal(policy.ScoringSystem_DISABLED, queryRj.ChildJobs[child].Scoring)
		}
	}
}

func (s *LocalScannerSuite) TestRunIncognito_Frameworks() {
	loader := policy.DefaultBundleLoader()
	bundle, err := loader.BundleFromPaths("./testdata/compliance-bundle.mql.yaml")
	s.Require().NoError(err)

	_, err = bundle.CompileExt(context.Background(), policy.BundleCompileConf{
		CompilerConfig: s.conf,
		RemoveFailing:  true,
	})
	s.Require().NoError(err)

	s.job.Bundle = bundle

	ctx := context.Background()
	scanner := NewLocalScanner(DisableProgressBar())
	res, err := scanner.RunIncognito(ctx, s.job)
	s.Require().NoError(err)
	s.Require().NotNil(res)

	full := res.GetFull()
	s.Require().NotNil(full)

	s.Equal(1, len(full.Reports))

	for _, r := range full.Reports {
		s.Contains(r.Scores, "//local.cnspec.io/run/local-execution/controls/mondoo-test-01")
		s.Contains(r.Scores, "//local.cnspec.io/run/local-execution/controls/mondoo-test-02")
	}
}

func (s *LocalScannerSuite) TestRunIncognito_Frameworks_Exceptions_Deactivate() {
	loader := policy.DefaultBundleLoader()
	bundle, err := loader.BundleFromPaths("./testdata/compliance-bundle.mql.yaml")
	s.Require().NoError(err)

	bundle.Frameworks[0].Groups = append(bundle.Frameworks[0].Groups, &policy.FrameworkGroup{
		Type:     policy.GroupType_DISABLE,
		Controls: []*policy.Control{{Mrn: "//local.cnspec.io/run/local-execution/controls/mondoo-test-01"}},
	})
	bundle.Frameworks[0].Groups = append(bundle.Frameworks[0].Groups, &policy.FrameworkGroup{
		Type:         policy.GroupType_DISABLE,
		ReviewStatus: policy.ReviewStatus_REJECTED,
		Controls:     []*policy.Control{{Mrn: "//local.cnspec.io/run/local-execution/controls/mondoo-test-02"}},
	})

	_, err = bundle.CompileExt(context.Background(), policy.BundleCompileConf{
		CompilerConfig: s.conf,
		RemoveFailing:  true,
	})
	s.Require().NoError(err)

	s.job.Bundle = bundle

	ctx := context.Background()
	scanner := NewLocalScanner(DisableProgressBar())
	res, err := scanner.RunIncognito(ctx, s.job)
	s.Require().NoError(err)
	s.Require().NotNil(res)

	full := res.GetFull()
	s.Require().NotNil(full)

	s.Equal(1, len(full.Reports))

	for _, r := range full.Reports {
		s.NotContains(r.Scores, "//local.cnspec.io/run/local-execution/controls/mondoo-test-01")
		s.Contains(r.Scores, "//local.cnspec.io/run/local-execution/controls/mondoo-test-02")
	}
}

func (s *LocalScannerSuite) TestRunIncognito_Frameworks_Exceptions_OutOfScope() {
	loader := policy.DefaultBundleLoader()
	bundle, err := loader.BundleFromPaths("./testdata/compliance-bundle.mql.yaml")
	s.Require().NoError(err)

	bundle.Frameworks[0].Groups = append(bundle.Frameworks[0].Groups, &policy.FrameworkGroup{
		Type:     policy.GroupType_OUT_OF_SCOPE_GROUP,
		Controls: []*policy.Control{{Mrn: "//local.cnspec.io/run/local-execution/controls/mondoo-test-01"}},
	})
	bundle.Frameworks[0].Groups = append(bundle.Frameworks[0].Groups, &policy.FrameworkGroup{
		Type:         policy.GroupType_OUT_OF_SCOPE_GROUP,
		ReviewStatus: policy.ReviewStatus_REJECTED,
		Controls:     []*policy.Control{{Mrn: "//local.cnspec.io/run/local-execution/controls/mondoo-test-02"}},
	})

	_, err = bundle.CompileExt(context.Background(), policy.BundleCompileConf{
		CompilerConfig: s.conf,
		RemoveFailing:  true,
	})
	s.Require().NoError(err)

	s.job.Bundle = bundle

	ctx := context.Background()
	scanner := NewLocalScanner(DisableProgressBar())
	res, err := scanner.RunIncognito(ctx, s.job)
	s.Require().NoError(err)
	s.Require().NotNil(res)

	full := res.GetFull()
	s.Require().NotNil(full)

	s.Equal(1, len(full.Reports))

	for _, r := range full.Reports {
		s.NotContains(r.Scores, "//local.cnspec.io/run/local-execution/controls/mondoo-test-01")
		s.Contains(r.Scores, "//local.cnspec.io/run/local-execution/controls/mondoo-test-02")
	}
}

func (s *LocalScannerSuite) TestRunIncognito_ContextCancellation() {
	loader := policy.DefaultBundleLoader()
	bundle, err := loader.BundleFromPaths("./testdata/shared-query.mql.yaml")
	s.Require().NoError(err)

	_, err = bundle.CompileExt(context.Background(), policy.BundleCompileConf{
		CompilerConfig: s.conf,
		RemoveFailing:  true,
	})
	s.Require().NoError(err)

	s.job.Bundle = bundle

	// Cancel the context immediately — the scan should exit without hanging
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	scanner := NewLocalScanner(DisableProgressBar())
	_, err = scanner.RunIncognito(ctx, s.job)
	// The scan should return a context error, not hang
	s.Error(err)
}

// --asset-name puts the name on the inventory asset, and the provider then
// names the asset it connects to. The scanned asset must carry the name the
// user asked for, not the provider's.
func (s *LocalScannerSuite) TestRunIncognito_AssetNameOverride() {
	loader := policy.DefaultBundleLoader()
	bundle, err := loader.BundleFromPaths("./testdata/shared-query.mql.yaml")
	s.Require().NoError(err)
	_, err = bundle.CompileExt(context.Background(), policy.BundleCompileConf{
		CompilerConfig: s.conf,
		RemoveFailing:  true,
	})
	s.Require().NoError(err)

	scanNames := func(job *Job) []string {
		job.Bundle = bundle
		res, err := NewLocalScanner(DisableProgressBar()).RunIncognito(context.Background(), job)
		s.Require().NoError(err)
		// a failed connection reports the inventory asset, name and all
		s.Require().Empty(res.GetFull().GetErrors())
		names := []string{}
		for _, a := range res.GetFull().GetAssets() {
			names = append(names, a.Name)
		}
		return names
	}

	// The tar connection names the asset after what it finds, whatever name
	// the inventory asset arrived with.
	s.Run("root asset takes the requested name", func() {
		// absolute: the provider runs in its own process and working directory
		tarFile, err := filepath.Abs("./testdata/asset-name.tar")
		s.Require().NoError(err)
		s.job.Inventory.Spec.Assets[0] = &inventory.Asset{
			Name: "my-asset",
			Connections: []*inventory.Config{{
				Type:    "tar",
				Options: map[string]string{"path": tarFile},
			}},
		}
		s.job.AssetName = "my-asset"
		s.Equal([]string{"my-asset"}, scanNames(s.job))
	})

	s.Run("discovered children keep their own names", func() {
		s.BeforeTest("", "")
		s.job.Inventory.Spec.Assets[0].Name = "my-asset"
		s.job.AssetName = "my-asset"
		names := scanNames(s.job)
		s.Require().Len(names, 1)
		s.NotEqual("my-asset", names[0])
	})
}

func TestGetAssetDetectBundle(t *testing.T) {
	bundle := getAssetDetectBundle()
	require.NotNil(t, bundle)
	require.NotEmpty(t, bundle.CodeV2.Id)
}

func TestLocalScannerSuite(t *testing.T) {
	suite.Run(t, new(LocalScannerSuite))
}

func TestStampScanSource(t *testing.T) {
	newJob := func() *Job {
		return &Job{
			Inventory: &inventory.Inventory{
				Spec: &inventory.InventorySpec{
					Assets: []*inventory.Asset{
						{Name: "asset-1"},
						{Name: "asset-2", Labels: map[string]string{"existing": "value"}},
					},
				},
			},
		}
	}

	t.Run("stamps every asset", func(t *testing.T) {
		scanner := NewLocalScanner(WithScanSource(ScanSourceService))
		job := newJob()
		scanner.stampScanSource(job)

		for _, a := range job.Inventory.Spec.Assets {
			assert.Equal(t, ScanSourceService, a.Labels[LabelScanSource], "asset %q", a.Name)
		}
		// pre-existing labels are preserved
		assert.Equal(t, "value", job.Inventory.Spec.Assets[1].Labels["existing"])
	})

	t.Run("no-op without a scan source", func(t *testing.T) {
		scanner := NewLocalScanner()
		job := newJob()
		scanner.stampScanSource(job)

		for _, a := range job.Inventory.Spec.Assets {
			_, ok := a.Labels[LabelScanSource]
			assert.False(t, ok, "asset %q should not be labeled", a.Name)
		}
	})

	t.Run("no-op without an inventory", func(t *testing.T) {
		scanner := NewLocalScanner(WithScanSource(ScanSourceService))
		assert.NotPanics(t, func() { scanner.stampScanSource(&Job{}) })
	})
}

func TestNewLocalScannerWithOptions(t *testing.T) {
	t.Run("default values", func(t *testing.T) {
		scanner := NewLocalScanner()
		require.NotNil(t, scanner)

		assert.True(t, scanner.autoUpdate)
		assert.Zero(t, scanner.refreshInterval)

		rt, ok := scanner.runtime.(*providers.Runtime)
		require.True(t, ok)
		assert.True(t, rt.AutoUpdate.Enabled)
		assert.Equal(t, defaultRefreshInterval, rt.AutoUpdate.RefreshInterval)
	})

	t.Run("with auto update disabled", func(t *testing.T) {
		scanner := NewLocalScanner(WithAutoUpdate(false))
		require.NotNil(t, scanner)

		require.NotNil(t, scanner.autoUpdate)
		assert.False(t, scanner.autoUpdate)
		assert.Zero(t, scanner.refreshInterval)

		rt, ok := scanner.runtime.(*providers.Runtime)
		require.True(t, ok)
		assert.False(t, rt.AutoUpdate.Enabled)
		assert.Equal(t, defaultRefreshInterval, rt.AutoUpdate.RefreshInterval)
	})

	t.Run("with custom refresh interval", func(t *testing.T) {
		scanner := NewLocalScanner(WithRefreshInterval(1234))
		require.NotNil(t, scanner)

		assert.True(t, scanner.autoUpdate)
		assert.Equal(t, 1234, scanner.refreshInterval)

		rt, ok := scanner.runtime.(*providers.Runtime)
		require.True(t, ok)
		assert.True(t, rt.AutoUpdate.Enabled)
		assert.Equal(t, 1234, rt.AutoUpdate.RefreshInterval)
	})

	t.Run("with scan source", func(t *testing.T) {
		scanner := NewLocalScanner(WithScanSource(ScanSourceInteractive))
		require.NotNil(t, scanner)
		assert.Equal(t, ScanSourceInteractive, scanner.scanSource)
	})

	t.Run("later scan source overrides earlier default", func(t *testing.T) {
		// RunScan prepends an interactive default; callers like `serve` append
		// their own source, which must win.
		scanner := NewLocalScanner(WithScanSource(ScanSourceInteractive), WithScanSource(ScanSourceService))
		require.NotNil(t, scanner)
		assert.Equal(t, ScanSourceService, scanner.scanSource)
	})

	t.Run("with custom runtime ignores auto-update option", func(t *testing.T) {
		// Create a new runtime instance for this test to ensure isolation.
		customRuntime := &providers.Runtime{
			AutoUpdate: providers.UpdateProvidersConfig{
				RefreshInterval: 9999,
				Enabled:         false,
			},
		}
		scanner := NewLocalScanner(WithRuntime(customRuntime), WithAutoUpdate(true), WithRefreshInterval(123))
		require.NotNil(t, scanner)

		assert.Same(t, customRuntime, scanner.runtime)

		rt, ok := scanner.runtime.(*providers.Runtime)
		require.True(t, ok)
		assert.Equal(t, 9999, rt.AutoUpdate.RefreshInterval)
		assert.False(t, rt.AutoUpdate.Enabled, "should not be modified if a custom runtime is provided")
	})
}

// TestClampToServerMax covers the one rule the server ceiling has to obey: it
// is a maximum, never a minimum, and it outranks whatever the client picked --
// including a parallelism the user asked for explicitly.
func TestClampToServerMax(t *testing.T) {
	tests := []struct {
		name        string
		parallelism int
		serverMax   int
		expected    int
	}{
		{name: "no server limit set", parallelism: 8, serverMax: 0, expected: 8},
		{name: "negative server limit is ignored", parallelism: 8, serverMax: -1, expected: 8},
		{name: "server limit above the client value", parallelism: 4, serverMax: 16, expected: 4},
		{name: "server limit equal to the client value", parallelism: 6, serverMax: 6, expected: 6},
		{name: "server limit cuts the client value down", parallelism: 8, serverMax: 2, expected: 2},
		{name: "server can force sequential", parallelism: 8, serverMax: 1, expected: 1},
		{name: "server never raises a sequential scan", parallelism: 1, serverMax: 16, expected: 1},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.expected, clampToServerMax(tc.parallelism, tc.serverMax))
		})
	}
}

// TestScanParametersMaxParallelismDefaultsToUnset pins the wire behavior the
// clamp depends on: a server that says nothing about parallelism must read back
// as zero, which clampToServerMax treats as "no limit" rather than "sequential".
func TestScanParametersMaxParallelismDefaultsToUnset(t *testing.T) {
	var nilParams *policy.ScanParameters
	assert.Equal(t, int32(0), nilParams.GetMaxParallelism(), "a nil response must not throttle the scan")

	empty := &policy.ScanParameters{EnabledFeatures: []string{"some-feature"}}
	assert.Equal(t, int32(0), empty.GetMaxParallelism())
	assert.Equal(t, 8, clampToServerMax(8, int(empty.GetMaxParallelism())))
}

// TestResolveScanParallelismServerOutranksTheClient pins the ordering the
// server ceiling depends on: it is applied after the client has made its
// choice, so it cuts down an explicit --parallelism rather than losing to it.
func TestResolveScanParallelismServerOutranksTheClient(t *testing.T) {
	t.Run("explicit request with no server limit", func(t *testing.T) {
		assert.Equal(t, 20, resolveScanParallelism(20, nil, 0))
	})

	t.Run("server limit cuts an explicit request down", func(t *testing.T) {
		assert.Equal(t, 2, resolveScanParallelism(20, nil, 2),
			"an explicit --parallelism must not escape the server ceiling")
	})

	t.Run("server limit never raises the resolved value", func(t *testing.T) {
		// No roots means no provider opted in, which resolves to sequential.
		assert.Equal(t, 1, resolveScanParallelism(0, nil, 16))
	})
}

// failedScanRecorder is a resolver that only records ReportAssetScanFailed.
type failedScanRecorder struct {
	policy.PolicyResolver
	got []*policy.ReportAssetScanFailedReq
	err error
}

func (r *failedScanRecorder) ReportAssetScanFailed(_ context.Context, req *policy.ReportAssetScanFailedReq) (*policy.Empty, error) {
	r.got = append(r.got, req)
	return &policy.Empty{}, r.err
}

func TestReportAssetScanFailedCarriesTheKind(t *testing.T) {
	r := &failedScanRecorder{}
	scanErr := fmt.Errorf("resolving policies: %w", llx.Unauthenticated(errors.New("token expired")))
	reportAssetScanFailed(context.Background(), r, "//assets/a", scanErr)

	require.Len(t, r.got, 1)
	assert.Equal(t, "//assets/a", r.got[0].AssetMrn)
	assert.Equal(t, "resolving policies: token expired", r.got[0].Error)
	require.NotNil(t, r.got[0].ErrorDetail)
	assert.Equal(t, llx.ErrorKind_ERROR_KIND_UNAUTHENTICATED, r.got[0].ErrorDetail.Kind)

	// Unclassified: the message alone.
	reportAssetScanFailed(context.Background(), r, "//assets/b", errors.New("boom"))
	require.Len(t, r.got, 2)
	assert.Nil(t, r.got[1].ErrorDetail)

	// A server that predates the RPC: nothing to do, and nothing panics.
	r.err = errors.New("not found")
	reportAssetScanFailed(context.Background(), r, "//assets/c", errors.New("boom"))
	assert.Len(t, r.got, 3)
}

func TestIsReportableChildConnectError(t *testing.T) {
	// The no-match arrives the way discovery builds it: the provider's own
	// message, then the sentinel.
	noMatch := fmt.Errorf("no Kubernetes objects found in /tmp/repo: not a match for this provider: %w", discovery.ErrNoMatch)
	duplicate := fmt.Errorf("asset %q: %w", "repo", discovery.ErrDuplicateAsset)

	assert.False(t, isReportableChildConnectError(noMatch))
	assert.False(t, isReportableChildConnectError(duplicate))
	assert.True(t, isReportableChildConnectError(errors.New("connection refused")))
}

func TestCompilesTheSameBundleOften(t *testing.T) {
	assert.True(t, compilesTheSameBundleOften(&inventory.Asset{Connections: []*inventory.Config{{Type: "k8s"}}}),
		"an asset of a cluster scan")
	assert.False(t, compilesTheSameBundleOften(&inventory.Asset{Connections: []*inventory.Config{{Type: "local"}}}))
	assert.False(t, compilesTheSameBundleOften(&inventory.Asset{Connections: []*inventory.Config{{Type: "ssh"}}}))
	assert.False(t, compilesTheSameBundleOften(&inventory.Asset{}))
	assert.False(t, compilesTheSameBundleOften(nil))
}

// Props from the config file arrive with lowercase names (viper lowercases the
// keys of a map it reads), while the policy's property is camelCase. The
// override must still reach the property, under the property's own name.
func TestMapPropOverridesIgnoresCase(t *testing.T) {
	tests := []struct {
		name  string
		props map[string]string
		want  int
	}{
		{name: "exact name", props: map[string]string{"homeDir": "return '/root'"}, want: 1},
		{name: "lowercase name from the config file", props: map[string]string{"homedir": "return '/root'"}, want: 1},
		{name: "unknown name", props: map[string]string{"otherDir": "return '/root'"}, want: 0},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			bundle := sharedTestBundle()
			bundle.Policies[0].Props = []*policy.Property{{
				Uid: "homeDir",
				Mql: "return '/home'",
			}}

			scanner := newTestAssetScanner(t, bundle, "//assets/test-props-case")
			scanner.job.Props = tc.props
			require.NoError(t, scanner.prepareAsset())

			compiled := bundle.CloneVT()
			_, err := compiled.CompileExt(context.Background(), policy.BundleCompileConf{
				CompilerConfig: scanner.services.NewCompilerConfig(),
				Library:        scanner.services.DataLake,
				RemoveFailing:  true,
			})
			require.NoError(t, err)

			req, err := scanner.mapPropOverrides(compiled)
			require.NoError(t, err)
			require.Len(t, req.Props, tc.want)
			if tc.want == 0 {
				return
			}
			// RefreshMRN moves the name into the MRN and clears Uid.
			assert.Equal(t, "//assets/test-props-case/properties/homeDir", req.Props[0].Mrn)
			assert.Equal(t, "return '/root'", req.Props[0].Mql)
			require.Len(t, req.Props[0].For, 1)
			assert.Contains(t, req.Props[0].For[0].Mrn, "homeDir")
		})
	}
}

// A provider that the bundle requires is installed only with auto-update. Without
// it, the missing provider is a warning and nothing asks the registry.
func TestPrepareAsset_RequirementsFollowAutoUpdate(t *testing.T) {
	bundle := sharedTestBundle()
	bundle.Policies[0].Require = []*policy.Requirement{{Provider: "not-installed-required"}}
	scanner := newTestAssetScanner(t, bundle, "//assets/test-1")

	var logs bytes.Buffer
	defer func(l zerolog.Logger) { log.Logger = l }(log.Logger)
	log.Logger = zerolog.New(&logs)
	require.NoError(t, scanner.prepareAsset())
	assert.Contains(t, logs.String(), "failed to ensure policy requirements for policy")
	assert.NotContains(t, logs.String(), "continuing with available providers")
}

func TestDefaultPoliciesRequest(t *testing.T) {
	runtime := testutils.LinuxMock()
	_, res, err := executor.ExecuteQuery(runtime, getAssetDetectBundle(), nil, mql.DefaultFeatures)
	require.NoError(t, err)

	req, err := defaultPoliciesRequest(res)
	require.NoError(t, err)
	assert.Equal(t, "arch", req.Platform)
	assert.Contains(t, req.Family, "linux")

	const assetChecksum = "IA0bVPKFxIh8Z735sqDh7bo/FNIYUQ/B4wLijN+YhiBZePu1x2sZCMcHoETmWM9jocdWbwGykKvNom/7QSm8ew=="
	const platformChecksum = "W+8HW/v60Fx0nqrVz+yTIQjImy4ki4AiqxcedooTPP3jkbCESy77ptEhq9PlrKjgLafHFn8w4vrimU4bwCi6aQ=="
	data := res[assetChecksum].Data.Value.(map[string]any)

	data[platformChecksum] = &llx.RawData{}
	req, err = defaultPoliciesRequest(res)
	require.NoError(t, err)
	assert.Empty(t, req.Platform, "an asset without a platform")

	data[platformChecksum] = &llx.RawData{Error: errors.New("no connection")}
	_, err = defaultPoliciesRequest(res)
	assert.EqualError(t, err, "failed to detect the platform of the asset: no connection")

	data[platformChecksum] = llx.IntData(1)
	_, err = defaultPoliciesRequest(res)
	assert.EqualError(t, err, "the asset detection query has an unexpected result for platform")

	delete(data, platformChecksum)
	_, err = defaultPoliciesRequest(res)
	assert.EqualError(t, err, "the asset detection query has no result for platform")

	res[assetChecksum].Data = &llx.RawData{Error: errors.New("no connection")}
	_, err = defaultPoliciesRequest(res)
	assert.EqualError(t, err, "failed to detect the asset: no connection")

	_, err = defaultPoliciesRequest(nil)
	assert.EqualError(t, err, "the asset detection query has no result")
}
