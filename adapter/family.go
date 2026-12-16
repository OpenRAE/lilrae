package adapter

import "slices"

// FamilyBinding is the qualification of one family trial: the target, the
// pinned release, and the five pinned provider identities. A nil
// Installation and empty Providers pin nothing.
type FamilyBinding struct {
	Target       FamilyTarget
	Installation *Release
	Providers    []ProviderIdentity
}

// familyCapability is one row of the family capability table.
type familyCapability struct {
	group    Group
	selector string
	api      string
}

// familyCapabilities gives the five capabilities of one family admission, in
// qualification order.
func familyCapabilities(target FamilyTarget) [5]familyCapability {
	pack := target.Pack.PackID
	serving := pack + "." + target.Backend.TargetName
	return [5]familyCapability{
		{GroupServing, serving, ProviderAPIVersion},
		{GroupRuntimeParameters, pack, ProviderAPIVersion},
		{GroupStartup, pack, ProviderAPIVersion},
		{GroupCapture, serving, ProviderAPIVersion},
		{GroupVerifier, target.FamilyID + "." + target.Backend.TargetName, VerifierAPIVersion},
	}
}

func capabilityOf(target FamilyTarget, group Group) familyCapability {
	for _, row := range familyCapabilities(target) {
		if row.group == group {
			return row
		}
	}
	return familyCapability{}
}

// validClaim reports whether family metadata is valid: the family API and 1
// to 64 unique valid targets.
func validClaim(claim *FamilyClaim) bool {
	if claim.APIVersion != FamilyAPIVersion || len(claim.Targets) == 0 || len(claim.Targets) > maxFamilyTargets {
		return false
	}
	seen := make(map[FamilyTarget]bool, len(claim.Targets))
	for i := range claim.Targets {
		target := &claim.Targets[i]
		if !target.valid() || seen[*target] {
			return false
		}
		seen[*target] = true
	}
	return true
}

// selectFamily applies the family selection rules to the exact candidates of
// one capability.
func selectFamily[P any](candidates []candidate[P], row familyCapability, target FamilyTarget) (candidate[P], error) {
	matches := exact(candidates, row.selector)
	if len(matches) > maxFamilyTargets {
		return candidate[P]{}, ErrFamilyProviderDiscoveryFailed
	}
	var compatible []candidate[P]
	for _, item := range matches {
		registration := item.registration
		if registration.Family == nil {
			continue
		}
		if !validClaim(registration.Family) || !target.valid() {
			return candidate[P]{}, ErrFamilyProviderMetadataInvalid
		}
		if !slices.Contains(registration.Family.Targets, target) {
			continue
		}
		if registration.APIVersion != row.api || !hasProvider(registration) ||
			!isIdentifier(registration.ProviderID) || !isIdentifier(item.release.Name) ||
			!isText(item.release.Version) {
			return candidate[P]{}, ErrFamilyProviderMetadataInvalid
		}
		compatible = append(compatible, item)
	}
	switch len(compatible) {
	case 0:
		return candidate[P]{}, ErrFamilyProviderMissing
	case 1:
		return compatible[0], nil
	default:
		return candidate[P]{}, ErrFamilyProviderAmbiguous
	}
}

// QualifyFamily selects the five family capabilities of a target before any
// preparation. All five must come from one release, and the release-set check
// must pass for that release. The result pins the release and the five
// provider identities.
func (r *Registry) QualifyFamily(target FamilyTarget) (FamilyBinding, error) {
	rows := familyCapabilities(target)
	var identities [5]ProviderIdentity
	var errs [5]error
	var requires []Requirement
	identities[0], requires, errs[0] = familyIdentity(r.serving, rows[0], target)
	identities[1], _, errs[1] = familyIdentity(r.runtimeParameters, rows[1], target)
	identities[2], _, errs[2] = familyIdentity(r.startup, rows[2], target)
	identities[3], _, errs[3] = familyIdentity(r.capture, rows[3], target)
	identities[4], _, errs[4] = familyIdentity(r.verifiers, rows[4], target)
	for _, err := range errs {
		if err != nil {
			return FamilyBinding{}, err
		}
	}
	installation := identities[0].Release()
	for _, item := range identities[1:] {
		if item.Release() != installation {
			return FamilyBinding{}, ErrFamilyProviderInstallationMismatch
		}
	}
	if err := r.releaseSet.checkReleaseSet(requires); err != nil {
		return FamilyBinding{}, err
	}
	return FamilyBinding{Target: target, Installation: &installation, Providers: identities[:]}, nil
}

func familyIdentity[P any](candidates []candidate[P], row familyCapability, target FamilyTarget) (ProviderIdentity, []Requirement, error) {
	item, err := selectFamily(candidates, row, target)
	if err != nil {
		return ProviderIdentity{}, nil, err
	}
	return identity(row.group, item, row.api), item.requires, nil
}

// resolveFamily selects one capability of a qualified trial and checks the pins.
func resolveFamily[P any](candidates []candidate[P], group Group, binding FamilyBinding) (Selection[P], error) {
	row := capabilityOf(binding.Target, group)
	item, err := selectFamily(candidates, row, binding.Target)
	if err != nil {
		return Selection[P]{}, err
	}
	found := identity(group, item, row.api)
	if binding.Installation != nil && *binding.Installation != item.release {
		return Selection[P]{}, ErrFamilyProviderInstallationMismatch
	}
	if len(binding.Providers) > 0 && !slices.Contains(binding.Providers, found) {
		return Selection[P]{}, ErrFamilyProviderInstallationMismatch
	}
	return Selection[P]{Provider: item.registration.Provider, Identity: found}, nil
}

// FamilyServing selects the serving provider of a qualified trial. The context
// pack and backend must equal the target.
func (r *Registry) FamilyServing(binding FamilyBinding, pack PackIdentity, backend BackendIdentity) (Selection[ServingProvider], error) {
	if pack != binding.Target.Pack || backend != binding.Target.Backend {
		return Selection[ServingProvider]{}, ErrFamilyContextMismatch
	}
	return resolveFamily(r.serving, GroupServing, binding)
}

// FamilyStartup selects the startup provider of a qualified trial. The bundle
// pack must equal the target pack.
func (r *Registry) FamilyStartup(binding FamilyBinding, pack PackIdentity) (Selection[StartupProvider], error) {
	if pack != binding.Target.Pack {
		return Selection[StartupProvider]{}, ErrFamilyContextMismatch
	}
	return resolveFamily(r.startup, GroupStartup, binding)
}

// FamilyCapture selects the capture provider of a qualified trial. The context
// pack and backend must equal the target.
func (r *Registry) FamilyCapture(binding FamilyBinding, pack PackIdentity, backend BackendIdentity) (Selection[CaptureProvider], error) {
	if pack != binding.Target.Pack || backend != binding.Target.Backend {
		return Selection[CaptureProvider]{}, ErrFamilyContextMismatch
	}
	return resolveFamily(r.capture, GroupCapture, binding)
}

// FamilyVerifier selects the verifier of a qualified trial. The scenario
// identity and the content digest must equal the family ID and digest, and
// the backend must equal the target backend.
func (r *Registry) FamilyVerifier(binding FamilyBinding, scenario ScenarioIdentity, backend BackendIdentity) (Selection[Verifier], error) {
	target := binding.Target
	if scenario.Identity != target.FamilyID || scenario.ContentDigest != target.FamilyDigest || backend != target.Backend {
		return Selection[Verifier]{}, ErrFamilyContextMismatch
	}
	return resolveFamily(r.verifiers, GroupVerifier, binding)
}

// FamilyRuntimeParameters selects the runtime parameter provider of a target
// before the plan is sealed. No pin applies. The caller admits the acquired
// source and compares its family ID and digest with the target first.
func (r *Registry) FamilyRuntimeParameters(target FamilyTarget) (Selection[RuntimeParameterProvider], error) {
	return resolveFamily(r.runtimeParameters, GroupRuntimeParameters, FamilyBinding{Target: target})
}

// CaptureResume selects the recorded capture provider for transcript
// finalization. The recorded provider ID and release must be equal, else
// ErrFamilyProviderInstallationMismatch. Any other failure, including a
// provider without the CaptureResumer member, gives ErrFamilyCaptureResumeInvalid.
func (r *Registry) CaptureResume(target FamilyTarget, recorded ProviderIdentity) (Selection[CaptureResumer], error) {
	item, err := selectFamily(r.capture, capabilityOf(target, GroupCapture), target)
	if err != nil {
		return Selection[CaptureResumer]{}, ErrFamilyCaptureResumeInvalid
	}
	if item.release != recorded.Release() || item.registration.ProviderID != recorded.ProviderID {
		return Selection[CaptureResumer]{}, ErrFamilyProviderInstallationMismatch
	}
	resumer, ok := item.registration.Provider.(CaptureResumer)
	if !ok {
		return Selection[CaptureResumer]{}, ErrFamilyCaptureResumeInvalid
	}
	return Selection[CaptureResumer]{Provider: resumer, Identity: identity(GroupCapture, item, ProviderAPIVersion)}, nil
}

// familyStartupReset selects the reset authority of a family start. The
// record must name the pack and its entry. The selection must come from the
// recorded release name. A release version change needs a declared reset
// action version. Any failure gives ErrResetAuthorityUnavailable.
func (r *Registry) familyStartupReset(pack PackIdentity, record ResetRecord, actionVersion string) (Selection[StartupResetter], error) {
	target, err := DecodeFamilyTarget(record.FamilyTarget)
	if err != nil || target.Pack != pack || record.EntryPoint != pack.PackID {
		return Selection[StartupResetter]{}, ErrResetAuthorityUnavailable
	}
	item, err := selectFamily(r.startup, familyCapability{GroupStartup, record.EntryPoint, ProviderAPIVersion}, target)
	if err != nil || item.release.Name != record.Distribution {
		return Selection[StartupResetter]{}, ErrResetAuthorityUnavailable
	}
	if item.release.Version != record.DistributionVersion &&
		!slices.Contains(item.registration.ResetActionVersions, actionVersion) {
		return Selection[StartupResetter]{}, ErrResetAuthorityUnavailable
	}
	resetter, ok := item.registration.Provider.(StartupResetter)
	if !ok {
		return Selection[StartupResetter]{}, ErrResetAuthorityUnavailable
	}
	return Selection[StartupResetter]{Provider: resetter, Identity: identity(GroupStartup, item, ProviderAPIVersion)}, nil
}
