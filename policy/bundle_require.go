// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package policy

import (
	"maps"
	"slices"
	"sync"

	"github.com/rs/zerolog/log"
	"go.mondoo.com/mql/providers"
	"go.mondoo.com/mql/utils/multierr"
)

// HasRequirements returns true if any policy or querypack in the bundle has provider requirements defined.
func (p *Bundle) HasRequirements() bool {
	for _, policy := range p.Policies {
		if len(policy.Require) > 0 {
			return true
		}
	}
	for _, pack := range p.Packs {
		if len(pack.Require) > 0 {
			return true
		}
	}
	return false
}

// EnsureRequirements makes sure that all required providers for the policies
// in the bundle are installed. Policies that do not specify any requirements
// are skipped (use the policy-missing-require lint rule to warn about those).
func (p *Bundle) EnsureRequirements(autoUpdate bool) error {
	existing, err := providers.ListActive()
	if err != nil {
		return err
	}

	for _, policy := range p.Policies {
		for _, require := range policy.Require {
			// we only pull requirements that are providers for now, expand when we add more types
			if require.Provider == "" {
				continue
			}
			if _, err := providers.EnsureProvider(providers.ProviderLookup{ID: require.Id, ProviderName: require.Provider}, autoUpdate, existing); err != nil {
				if !autoUpdate {
					// only warn if auto update is disabled, as the user might want to manually install providers
					log.Warn().Str("provider", require.Provider).Msgf("failed to ensure policy requirements for policy %q", policy.Name)
				} else {
					return multierr.Wrap(err, "failed to validate policy '"+policy.Name+"'")
				}
			}
		}
	}

	for _, pack := range p.Packs {
		for _, require := range pack.Require {
			if require.Provider == "" {
				continue
			}
			if _, err := providers.EnsureProvider(providers.ProviderLookup{ID: require.Id, ProviderName: require.Provider}, autoUpdate, existing); err != nil {
				if !autoUpdate {
					log.Warn().Str("provider", require.Provider).Msgf("failed to ensure querypack requirements for querypack %q", pack.Name)
				} else {
					return multierr.Wrap(err, "failed to validate querypack '"+pack.Name+"'")
				}
			}
		}
	}

	return nil
}

// A scan against the platform gets the bundle of its space, which can require
// many providers. Most of them do not apply to the scanned asset. So the scan
// installs the requirements in steps:
//
//  1. EnsureRequirementSchemas, before the scan: the schema of each required
//     provider, without its binary. The asset filters compile with that.
//     A scan that knows which providers its filters read installs the schema
//     of those only, when a filter runs (EnsureProviderSchemas).
//  2. The filters run. A filter that starts a provider completes its
//     installation (providers.TryProviderUpdate in the provider coordinator).
//  3. EnsureProviderBinaries, after the policy is resolved: the binary of
//     each provider that a policy which applies to the asset requires.

// requirement is a provider that a policy or query pack of a bundle requires.
type requirement struct {
	provider *Requirement
	// owner names the policy or query pack for messages.
	owner string
	// ownerMrn is the MRN of the policy or query pack.
	ownerMrn string
}

// requirements returns the provider requirements of the policies and query
// packs of the bundle.
func (p *Bundle) requirements() []requirement {
	res := []requirement{}
	for _, policy := range p.Policies {
		for _, require := range policy.Require {
			// we only pull requirements that are providers for now
			if require.Provider != "" {
				res = append(res, requirement{provider: require, owner: "policy '" + policy.Name + "'", ownerMrn: policy.Mrn})
			}
		}
	}
	for _, pack := range p.Packs {
		for _, require := range pack.Require {
			if require.Provider != "" {
				res = append(res, requirement{provider: require, owner: "querypack '" + pack.Name + "'", ownerMrn: pack.Mrn})
			}
		}
	}
	return res
}

func (r requirement) lookup() providers.ProviderLookup {
	return providers.ProviderLookup{ID: r.provider.Id, ProviderName: r.provider.Provider}
}

// EnsureRequirementSchemas makes sure that the resource schema of each
// provider that the bundle requires is installed. It installs a missing
// provider schema-only, without its binary. A provider that is installed
// stays as it is.
//
// Without auto-update it installs nothing, as EnsureRequirements.
func (p *Bundle) EnsureRequirementSchemas(autoUpdate bool) error {
	installRequirements.Lock()
	defer installRequirements.Unlock()

	existing, err := providers.ListActive()
	if err != nil {
		return err
	}

	for _, r := range p.requirements() {
		if existing.Lookup(r.lookup()) != nil {
			continue
		}
		if !autoUpdate {
			// only warn if auto update is disabled, as the user might want to manually install providers
			log.Warn().Str("provider", r.provider.Provider).Msg("provider is not installed, required by " + r.owner)
			continue
		}
		installed, err := providers.InstallSchemaOnly(r.provider.Provider, "")
		if err != nil {
			return multierr.Wrap(err, "failed to install the schema of provider '"+r.provider.Provider+"', required by "+r.owner)
		}
		existing.Add(installed)
	}
	return nil
}

// RequiredProviders returns the names of the providers that the given
// policies and query packs of the bundle require, sorted and without
// duplicates.
func (p *Bundle) RequiredProviders(ownerMrns map[string]struct{}) []string {
	names := map[string]struct{}{}
	for _, r := range p.requirements() {
		if _, ok := ownerMrns[r.ownerMrn]; ok {
			names[r.provider.Provider] = struct{}{}
		}
	}
	return slices.Sorted(maps.Keys(names))
}

// EnsureProviderSchemas makes sure that the resource schema of each of the
// named providers is installed. It installs a missing provider schema-only,
// without its binary. A provider that is installed stays as it is.
//
// Without auto-update it installs nothing, and warns for each missing
// provider.
func EnsureProviderSchemas(names []string, autoUpdate bool) error {
	if len(names) == 0 {
		return nil
	}

	installRequirements.Lock()
	defer installRequirements.Unlock()

	existing, err := providers.ListActive()
	if err != nil {
		return err
	}

	for _, name := range names {
		if existing.Lookup(providers.ProviderLookup{ProviderName: name}) != nil {
			continue
		}
		if !autoUpdate {
			log.Warn().Str("provider", name).Msg("provider is not installed, an asset filter reads it")
			continue
		}
		installed, err := providers.InstallSchemaOnly(name, "")
		if err != nil {
			return multierr.Wrap(err, "failed to install the schema of provider '"+name+"', which an asset filter reads")
		}
		existing.Add(installed)
	}
	return nil
}

// installRequirements guards the installation of providers: several assets
// of one scan run at the same time and can need one provider.
// It is one lock for the process, because it guards the providers folder,
// which every scanner of the process installs into.
var installRequirements sync.Mutex

// EnsureProviderBinaries makes sure that each of the named providers is
// installed with its binary. It completes a provider that is installed
// schema-only, and installs one that is missing.
//
// Without auto-update it installs nothing: a provider without a binary then
// fails when a query starts it.
func EnsureProviderBinaries(names []string, autoUpdate bool) error {
	if !autoUpdate || len(names) == 0 {
		return nil
	}

	installRequirements.Lock()
	defer installRequirements.Unlock()

	// Another asset can have installed a provider while this one waited for
	// the lock. An installation clears the list of providers that mql keeps,
	// so this reads what is on disk now.
	existing, err := providers.ListActive()
	if err != nil {
		return err
	}

	for _, name := range names {
		provider, err := providers.EnsureProvider(providers.ProviderLookup{ProviderName: name}, true, existing)
		if err != nil {
			return multierr.Wrap(err, "failed to install provider '"+name+"'")
		}
		if provider.HasBinary {
			continue
		}
		if _, err := providers.TryProviderUpdate(provider, providers.UpdateProvidersConfig{Enabled: true}); err != nil {
			return multierr.Wrap(err, "failed to install the binary of provider '"+name+"'")
		}
	}
	return nil
}
