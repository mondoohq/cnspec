// Copyright Mondoo, Inc. 2024, 2027
// SPDX-License-Identifier: BUSL-1.1

package scans

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mondoo.com/cnspec/policy"
	"go.mondoo.com/cnspec/policy/scan"
	"go.mondoo.com/mql/llx"
	"go.mondoo.com/mql/providers"
	"go.mondoo.com/mql/providers-sdk/v1/inventory"
	"go.mondoo.com/mql/providers-sdk/v1/recording"
	"go.mondoo.com/mql/providers-sdk/v1/testutils"
)

// bundleFixtures holds one sample project per expected whole-bundle score: a
// small Terraform or Kubernetes tree that a policy should score 100 or 0
// against. Unlike the per-check fixtures in fixtures/iac-variants, these
// exercise the bundle end to end, so they catch a new check that fires on a
// clean project.
const bundleFixtures = "./fixtures/bundles"

func tfAsset(dir string) *inventory.Asset {
	return &inventory.Asset{
		Connections: []*inventory.Config{
			{
				Type: "terraform-hcl",
				Options: map[string]string{
					"path": dir,
				},
			},
		},
	}
}

// fsAsset scans a fixture directory as the root filesystem of a host, so OS
// policies read their configuration files from it.
func fsAsset(dir string) *inventory.Asset {
	return &inventory.Asset{
		Connections: []*inventory.Config{{
			Type: "filesystem",
			Options: map[string]string{
				"path": dir,
			},
		}},
	}
}

func k8sAsset(dir string) *inventory.Asset {
	return k8sAssetWithTargets(dir, "pods")
}

func k8sAssetWithTargets(dir string, targets ...string) *inventory.Asset {
	config := &inventory.Config{
		Type: "k8s",
		Options: map[string]string{
			"path": dir,
		},
	}
	if len(targets) > 0 {
		config.Discover = &inventory.Discovery{
			Targets: targets,
		}
	}
	return &inventory.Asset{
		Connections: []*inventory.Config{config},
	}
}

// recordingAsset scans a provider recording, as `cnspec scan <connector>
// --use-recording <file>` does. The recording holds the asset's data, so the
// connection only has to name the asset the recording was made for. It takes
// that name from the recording, so a fixture recorded for another site cannot
// drift from the asset the test scans.
func recordingAsset(rec llx.Recording, connector string) (*inventory.Asset, error) {
	assets := rec.GetAssets()
	if len(assets) != 1 {
		return nil, fmt.Errorf("the recording holds %d assets, want 1", len(assets))
	}
	for _, conn := range assets[0].Connections {
		if conn.Type == connector {
			return &inventory.Asset{
				Connections: []*inventory.Config{{
					Type: connector,
					Host: conn.Host,
				}},
			}, nil
		}
	}
	return nil, fmt.Errorf("the recording has no %s connection", connector)
}

func runBundle(policyBundlePath string, policyMrn string, asset *inventory.Asset, opts ...scan.ScannerOption) (*policy.Report, error) {
	ctx := context.Background()
	policyBundle, err := policy.DefaultBundleLoader().BundleFromPaths(policyBundlePath)
	if err != nil {
		return nil, err
	}

	policyBundle.OwnerMrn = "//policy.api.mondoo.app"

	policyFilters := []string{}
	if policyMrn != "" {
		policyFilters = append(policyFilters, policyMrn)
	}

	scanner := scan.NewLocalScanner(opts...)
	result, err := scanner.RunIncognito(ctx, &scan.Job{
		Inventory: &inventory.Inventory{
			Spec: &inventory.InventorySpec{
				Assets: []*inventory.Asset{asset},
			},
		},
		Bundle:        policyBundle,
		PolicyFilters: policyFilters,
		ReportType:    scan.ReportType_FULL,
	})
	if err != nil {
		return nil, err
	}

	fullResult := result.GetFull()
	if fullResult == nil {
		return nil, errors.New("no full report generated")
	}
	if len(fullResult.Errors) > 0 {
		msg := ""
		for _, e := range fullResult.Errors {
			msg += e + "; "
		}

		return nil, errors.New("errors during scan: " + msg)
	}

	reports := fullResult.Reports
	if len(reports) > 0 {
		for _, report := range reports {
			return report, nil
		}
	}

	return nil, errors.New("no report found")
}

func TestKyvernoMappedKubernetesChecks(t *testing.T) {
	loader := policy.DefaultBundleLoader()

	securityBundle, err := loader.BundleFromPaths(bundlePath("mondoo-kubernetes-security.mql.yaml"))
	require.NoError(t, err)
	securityQueries := bundleQueriesByUID(t, securityBundle)

	clusterAdmin := securityQueries["mondoo-kubernetes-security-rbac-no-cluster-admin-bindings"]
	assert.Contains(t, clusterAdmin, `roleRef["kind"] == "ClusterRole" && roleRef["name"] == "cluster-admin"`)
	assert.NotContains(t, clusterAdmin, `rolebindings.none(roleRef["name"] == "cluster-admin")`)

	secretRead := securityQueries["mondoo-kubernetes-security-rbac-no-secret-read-verbs"]
	assert.Contains(t, secretRead, `_["resources"].containsNone(["secrets", "*"])`)
	assert.Contains(t, secretRead, `_["verbs"].containsNone(["get", "list", "watch", "*"])`)

	escalation := securityQueries["mondoo-kubernetes-security-rbac-no-escalation-verbs"]
	assert.Contains(t, escalation, `_["verbs"].containsNone(["bind", "escalate", "impersonate", "*"])`)
	assert.NotContains(t, escalation, `_["apiGroups"].containsNone(["rbac.authorization.k8s.io", "*"])`)
	assert.NotContains(t, escalation, `_["resources"].containsNone(["roles", "clusterroles", "*"])`)

	nodesProxy := securityQueries["mondoo-kubernetes-security-rbac-no-nodes-proxy"]
	assert.Contains(t, nodesProxy, `_["resources"].containsNone(["nodes/proxy", "*"])`)
	assert.Contains(t, nodesProxy, `_["apiGroups"].containsNone(["", "*"])`)

	kyvernoBundle, err := loader.BundleFromPaths(bundlePath("mondoo-kubernetes-kyverno.mql.yaml"))
	require.NoError(t, err)
	kyvernoQueries := bundleQueriesByUID(t, kyvernoBundle)

	expired := kyvernoQueries["mondoo-kubernetes-kyverno-policyexceptions-not-expired"]
	assert.Contains(t, expired, `statusReasons.any(_ == /^expired:/)`)

	orphaned := kyvernoQueries["mondoo-kubernetes-kyverno-policyexceptions-not-orphaned"]
	assert.Contains(t, orphaned, `statusReasons.any(_ == /^orphaned:/ || _ == /^invalid:/)`)

	unmappedExceptions := kyvernoQueries["mondoo-kubernetes-kyverno-policyexceptions-mapped-to-mondoo"]
	assert.Contains(t, unmappedExceptions, `statusReasons.any(_ == /^unmapped:/)`)

	broad := kyvernoQueries["mondoo-kubernetes-kyverno-policyexceptions-not-broad"]
	assert.Contains(t, broad, `statusReasons.any(_ == /^broad:/)`)

	mappedResults := kyvernoQueries["mondoo-kubernetes-kyverno-policyreports-no-mapped-failing-results"]
	assert.Contains(t, mappedResults, `result == "warn"`)

	unmappedResults := kyvernoQueries["mondoo-kubernetes-kyverno-policyreports-no-unmapped-failing-results"]
	assert.Contains(t, unmappedResults, `result == "warn"`)

	bestPracticesBundle, err := loader.BundleFromPaths(bundlePath("mondoo-kubernetes-best-practices.mql.yaml"))
	require.NoError(t, err)
	bestPracticesQueries := bundleQueriesByUID(t, bestPracticesBundle)

	servicePorts := bestPracticesQueries["mondoo-kubernetes-best-practices-service-ports-approved-range"]
	assert.Contains(t, servicePorts, `k8s.service.type != "NodePort"`)
	assert.Contains(t, servicePorts, `_['nodePort']`)
	assert.NotContains(t, servicePorts, `_['port'] >= 32000`)

	ingressClass := bestPracticesQueries["mondoo-kubernetes-best-practices-ingress-approved-class-annotation"]
	assert.Contains(t, ingressClass, `k8s.ingress.annotations["kubernetes.io/ingress.class"]`)
	assert.Contains(t, ingressClass, `if (k8s.ingress.ingressClassName != empty && k8s.ingress.ingressClassName != "")`)
	assert.Contains(t, ingressClass, `k8s.ingress.ingressClassName.in(["HAProxy", "nginx"])`)
	assert.Contains(t, ingressClass, `defaultIngressClasses = k8s.ingressClasses.where(annotations["ingressclass.kubernetes.io/is-default-class"] == "true")`)
	assert.Contains(t, ingressClass, `defaultIngressClasses.length == 1`)
}

func TestKyvernoMappedKubernetesBundlesCompile(t *testing.T) {
	loader := policy.DefaultBundleLoader()
	ctx := context.Background()

	runtime := kyvernoScanRuntime(t)
	for _, bundleFile := range []string{
		"mondoo-kubernetes-kyverno.mql.yaml",
		"mondoo-kubernetes-security.mql.yaml",
		"mondoo-kubernetes-best-practices.mql.yaml",
	} {
		t.Run(bundleFile, func(t *testing.T) {
			bundle, err := loader.BundleFromPaths(bundlePath(bundleFile))
			require.NoError(t, err)

			compiled, err := bundle.Compile(ctx, runtime.Schema(), nil)
			require.NoError(t, err)
			require.NotNil(t, compiled)
		})
	}
}

func kyvernoScanRuntime(t *testing.T) *providers.Runtime {
	t.Helper()

	runtime := providers.DefaultRuntime()
	schema, ok := runtime.Schema().(providers.ExtensibleSchema)
	require.True(t, ok, "provider runtime schema must support adding source schemas")
	for _, provider := range []string{"core", "network", "os", "k8s"} {
		path := filepath.Join(contentDir, "testdata", "schema", "providers", provider, "resources", provider+".lr")
		schema.Add(provider, testutils.MustLoadSchema(testutils.SchemaProvider{Path: path}))
	}
	return runtime
}

func bundleQueriesByUID(t *testing.T, bundle *policy.Bundle) map[string]string {
	t.Helper()

	queries := map[string]string{}
	for _, query := range bundle.Queries {
		queries[query.Uid] = query.Mql
	}
	return queries
}

func TestKubernetesBestPracticesIngressClassUsesEffectiveValue(t *testing.T) {
	const (
		policyMrn = "//policy.api.mondoo.app/policies/mondoo-kubernetes-best-practices"
		checkUID  = "mondoo-kubernetes-best-practices-ingress-approved-class-annotation"
	)

	tests := []struct {
		name      string
		dir       string
		targets   []string
		wantScore uint32
	}{
		{
			name:      "legacy annotation accepted when spec class is absent",
			dir:       filepath.Join(contentDir, "testdata", "mondoo-kubernetes-best-practices-ingress-pass"),
			targets:   []string{"ingresses"},
			wantScore: 100,
		},
		{
			name:      "spec class wins over approved legacy annotation",
			dir:       filepath.Join(contentDir, "testdata", "mondoo-kubernetes-best-practices-ingress-fail"),
			targets:   []string{"ingresses"},
			wantScore: 70,
		},
	}

	for i := range tests {
		test := tests[i]
		t.Run(test.name, func(t *testing.T) {
			report, err := runBundle(
				bundlePath("mondoo-kubernetes-best-practices.mql.yaml"),
				policyMrn,
				k8sAssetWithTargets(test.dir, test.targets...),
			)
			require.NoError(t, err)

			score := reportScoreByUID(t, report, checkUID)
			assert.Equal(t, test.wantScore, score.Value)
		})
	}
}

func TestKubernetesBestPracticesPodNotBestEffort(t *testing.T) {
	const (
		policyMrn = "//policy.api.mondoo.app/policies/mondoo-kubernetes-best-practices"
		checkUID  = "mondoo-kubernetes-best-practices-pod-not-besteffort"
	)

	tests := []struct {
		name      string
		dir       string
		wantScore uint32
	}{
		{
			name:      "cpu request on a container",
			dir:       filepath.Join(contentDir, "testdata", "mondoo-kubernetes-best-practices-pod-not-besteffort-pass"),
			wantScore: 100,
		},
		{
			name:      "ephemeral storage only or empty resource maps",
			dir:       filepath.Join(contentDir, "testdata", "mondoo-kubernetes-best-practices-pod-not-besteffort-fail"),
			wantScore: 70,
		},
	}

	for i := range tests {
		test := tests[i]
		t.Run(test.name, func(t *testing.T) {
			report, err := runBundle(
				bundlePath("mondoo-kubernetes-best-practices.mql.yaml"),
				policyMrn,
				k8sAssetWithTargets(test.dir, "pods"),
			)
			require.NoError(t, err)

			score := reportScoreByUID(t, report, checkUID)
			assert.Equal(t, test.wantScore, score.Value)
		})
	}
}

func TestKubernetesBestPracticesNamespaceDNSBaseline(t *testing.T) {
	const (
		policyMrn = "//policy.api.mondoo.app/policies/mondoo-kubernetes-best-practices"
		allowDNS  = "mondoo-kubernetes-best-practices-namespace-allow-dns-networkpolicy"
		denyAll   = "mondoo-kubernetes-best-practices-namespace-default-deny-networkpolicy"
	)

	report, err := runBundle(
		bundlePath("mondoo-kubernetes-best-practices.mql.yaml"),
		policyMrn,
		k8sAssetWithTargets(filepath.Join(contentDir, "testdata", "mondoo-kubernetes-best-practices-networkpolicy-baseline"), "namespaces"),
	)
	require.NoError(t, err)

	assert.Equal(t, uint32(100), reportScoreByUID(t, report, allowDNS).Value, "the allow-dns baseline policy recommended by the check must satisfy it while keeping an empty podSelector")
	assert.Equal(t, uint32(100), reportScoreByUID(t, report, denyAll).Value)
}

func reportScoreByUID(t *testing.T, report *policy.Report, uid string) *policy.Score {
	t.Helper()

	for mrn, score := range report.Scores {
		if strings.HasSuffix(mrn, "/queries/"+uid) {
			require.NotNil(t, score)
			return score
		}
	}

	t.Fatalf("score for query %q not found", uid)
	return nil
}

func TestBundles(t *testing.T) {
	type TestCase struct {
		provider   string
		bundleFile string
		testDir    string
		policyMrn  string
		score      uint32
		// failingChecks, when set, is how many of the policy's checks must
		// fail. Highest impact scoring makes the bundle score show only the
		// worst check, so a fail fixture that stopped failing the others
		// would go unnoticed without it.
		failingChecks int
	}

	tests := []TestCase{
		{
			provider:   "k8s",
			bundleFile: "mondoo-kubernetes-security.mql.yaml",
			testDir:    "mondoo-kubernetes-security-pass",
			policyMrn:  "//policy.api.mondoo.app/policies/mondoo-kubernetes-security",
			score:      100,
		},
		{
			provider:   "k8s",
			bundleFile: "mondoo-kubernetes-security.mql.yaml",
			testDir:    "mondoo-kubernetes-security-fail",
			policyMrn:  "//policy.api.mondoo.app/policies/mondoo-kubernetes-security",
			score:      0x0,
		},
		// cnspec scan terraform hcl fixtures/bundles/mondoo-aws-security-tf-pass -f mondoo-aws-security.mql.yaml
		{
			provider:   "terraform",
			bundleFile: "mondoo-aws-security.mql.yaml",
			testDir:    "mondoo-aws-security-tf-pass",
			policyMrn:  "//policy.api.mondoo.app/policies/mondoo-aws-security",
			score:      100,
		},
		{
			provider:   "terraform",
			bundleFile: "mondoo-aws-security.mql.yaml",
			testDir:    "mondoo-aws-security-tf-fail",
			policyMrn:  "//policy.api.mondoo.app/policies/mondoo-aws-security",
			score:      0,
		},
		// cnspec scan terraform hcl fixtures/bundles/mondoo-azure-security-tf-pass -f mondoo-azure-security.mql.yaml
		// TODO: enrich azure tests with HCL test cases
		//{
		//	provider:   "terraform",
		//	bundleFile: "mondoo-azure-security.mql.yaml",
		//	testDir:    "mondoo-azure-security-tf-pass",
		//	policyMrn:  "//policy.api.mondoo.app/policies/mondoo-azure-security",
		//	score:      0x5,
		//},
		//{
		//	provider:   "terraform",
		//	bundleFile: "mondoo-azure-security.mql.yaml",
		//	testDir:    "mondoo-azure-security-tf-fail",
		//	policyMrn:  "//policy.api.mondoo.app/policies/mondoo-azure-security",
		//	score:      0,
		//},
		// cnspec scan terraform hcl fixtures/bundles/mondoo-gcp-security-tf-pass -f mondoo-gcp-security.mql.yaml
		{
			provider:   "terraform",
			bundleFile: "mondoo-gcp-security.mql.yaml",
			testDir:    "mondoo-gcp-security-tf-pass",
			policyMrn:  "//policy.api.mondoo.app/policies/mondoo-gcp-security",
			score:      100,
		},
		{
			provider:   "terraform",
			bundleFile: "mondoo-gcp-security.mql.yaml",
			testDir:    "mondoo-gcp-security-tf-fail",
			policyMrn:  "//policy.api.mondoo.app/policies/mondoo-gcp-security",
			score:      0,
		},
		// cnspec scan fs fixtures/bundles/mondoo-haproxy-security-pass -f mondoo-haproxy-security.mql.yaml
		{
			provider:   "os",
			bundleFile: "mondoo-haproxy-security.mql.yaml",
			testDir:    "mondoo-haproxy-security-pass",
			policyMrn:  "//policy.api.mondoo.app/policies/mondoo-haproxy-security",
			score:      100,
		},
		{
			provider:   "os",
			bundleFile: "mondoo-haproxy-security.mql.yaml",
			testDir:    "mondoo-haproxy-security-fail",
			policyMrn:  "//policy.api.mondoo.app/policies/mondoo-haproxy-security",
			// Highest impact scoring: the impact 80 checks that fail score 20.
			score: 20,
		},
		// cnspec scan fs fixtures/bundles/mondoo-traefik-security-pass -f mondoo-traefik-security.mql.yaml
		{
			provider:   "os",
			bundleFile: "mondoo-traefik-security.mql.yaml",
			testDir:    "mondoo-traefik-security-pass",
			policyMrn:  "//policy.api.mondoo.app/policies/mondoo-traefik-security",
			score:      100,
		},
		{
			provider:   "os",
			bundleFile: "mondoo-traefik-security.mql.yaml",
			testDir:    "mondoo-traefik-security-fail",
			policyMrn:  "//policy.api.mondoo.app/policies/mondoo-traefik-security",
			// Highest impact scoring: the impact 95 API check fails and scores 5.
			score: 5,
		},
		// The WordPress fixtures are recordings for the wordpress provider, as a
		// site writes them. Each is for its own site (www.example.com passes,
		// legacy.example.com fails); the test scans the site its recording names:
		// cnspec scan wordpress --use-recording fixtures/bundles/mondoo-wordpress-security-pass/recording.json -f mondoo-wordpress-security.mql.yaml
		// cnspec scan wordpress --use-recording fixtures/bundles/mondoo-wordpress-security-fail/recording.json -f mondoo-wordpress-security.mql.yaml
		{
			provider:   "wordpress",
			bundleFile: "mondoo-wordpress-security.mql.yaml",
			testDir:    "mondoo-wordpress-security-pass",
			policyMrn:  "//policy.api.mondoo.app/policies/mondoo-wordpress-security",
			score:      100,
		},
		{
			provider:   "wordpress",
			bundleFile: "mondoo-wordpress-security.mql.yaml",
			testDir:    "mondoo-wordpress-security-fail",
			policyMrn:  "//policy.api.mondoo.app/policies/mondoo-wordpress-security",
			// Highest impact scoring: the impact 85 checks that fail score 15.
			score:         15,
			failingChecks: 20,
		},
	}

	for i := range tests {
		test := tests[i]
		t.Run(test.testDir, func(t *testing.T) {
			fixtureDir := filepath.Join(bundleFixtures, test.testDir)

			var asset *inventory.Asset
			var opts []scan.ScannerOption
			switch test.provider {
			case "terraform":
				asset = tfAsset(fixtureDir)
			case "k8s":
				asset = k8sAsset(fixtureDir)
			case "os":
				asset = fsAsset(fixtureDir)
			case "wordpress":
				rec, err := recording.NewWithFile(filepath.Join(fixtureDir, "recording.json"), recording.RecordingOptions{})
				require.NoError(t, err)
				asset, err = recordingAsset(rec, "wordpress")
				require.NoError(t, err)
				opts = append(opts, scan.WithRecording(rec))
			default:
				t.Fatalf("unknown provider type: %s", test.provider)
			}
			report, err := runBundle(bundlePath(test.bundleFile), test.policyMrn, asset, opts...)
			require.NoError(t, err)

			score := report.Scores[test.policyMrn]
			if !assert.Equal(t, test.score, score.Value) {
				// Log all failing checks to make regressions from new checks easy to diagnose
				var failingChecks []string
				for mrn, s := range report.Scores {
					if mrn == test.policyMrn || s == nil || s.ScoreCompletion == 0 || s.Weight == 0 {
						continue
					}
					if s.Value < 100 {
						failingChecks = append(failingChecks, fmt.Sprintf("  score=%d  %s", s.Value, mrn))
					}
				}
				sort.Strings(failingChecks)
				t.Logf("Failing checks (%d):\n%s", len(failingChecks), strings.Join(failingChecks, "\n"))
			}

			if test.failingChecks > 0 {
				var failed []string
				for mrn, s := range report.Scores {
					if strings.HasPrefix(mrn, "//policy.api.mondoo.app/queries/") && s != nil && s.Value < 100 {
						failed = append(failed, mrn)
					}
				}
				sort.Strings(failed)
				assert.Len(t, failed, test.failingChecks, "failing checks:\n%s", strings.Join(failed, "\n"))
			}
		})
	}
}
