package adapter

import "slices"

// Serving selects the legacy serving provider of a pack on a backend. The
// selector is the pack ID, ".", and the target name. A false result without
// an error selects the core default: no exact candidate, or no compatible one.
func (r *Registry) Serving(pack PackIdentity, backend BackendIdentity) (Selection[ServingProvider], bool, error) {
	matches := exact(r.serving, pack.PackID+"."+backend.TargetName)
	var compatible []candidate[ServingProvider]
	for _, item := range matches {
		ok, err := servingCompatible(item.registration, pack, backend)
		if err != nil {
			return Selection[ServingProvider]{}, false, err
		}
		if ok {
			compatible = append(compatible, item)
		}
	}
	switch len(compatible) {
	case 0:
		return Selection[ServingProvider]{}, false, nil
	case 1:
		return selected(GroupServing, compatible[0], ProviderAPIVersion), true, nil
	default:
		return Selection[ServingProvider]{}, false, ErrProviderAmbiguous
	}
}

// servingCompatible checks the identity first, then the scalar claims, then
// the lists. It checks the provider value of a matching claim only.
func servingCompatible(registration Registration[ServingProvider], pack PackIdentity, backend BackendIdentity) (bool, error) {
	if !isIdentifier(registration.ProviderID) || registration.APIVersion == "" {
		return false, ErrProviderMalformed
	}
	claim := registration.Legacy
	if claim == nil || registration.APIVersion != ProviderAPIVersion ||
		claim.PackID != pack.PackID || claim.TargetName != backend.TargetName {
		return false, nil
	}
	ok, err := backendListsMatch(claim, pack, backend)
	if err != nil || !ok {
		return false, err
	}
	if !hasProvider(registration) {
		return false, ErrProviderMalformed
	}
	return true, nil
}

// backendListsMatch validates all five claim lists, then matches them. An
// empty transport list matches each transport.
func backendListsMatch(claim *LegacyClaim, pack PackIdentity, backend BackendIdentity) (bool, error) {
	for _, items := range [][]string{claim.PackVersions, claim.SetDigests, claim.TargetVersions, claim.Profiles, claim.Transports} {
		if !validItems(items) {
			return false, ErrProviderMalformed
		}
	}
	return slices.Contains(claim.PackVersions, pack.PackVersion) &&
		slices.Contains(claim.SetDigests, pack.SetDigest) &&
		slices.Contains(claim.TargetVersions, backend.TargetVersion) &&
		slices.Contains(claim.Profiles, backend.Profile) &&
		(len(claim.Transports) == 0 || slices.Contains(claim.Transports, backend.Transport)), nil
}

// Capture selects the legacy capture provider of a pack on a backend. Zero
// compatible candidates give ErrProviderMissing.
func (r *Registry) Capture(pack PackIdentity, backend BackendIdentity) (Selection[CaptureProvider], error) {
	var compatible []candidate[CaptureProvider]
	for _, item := range exact(r.capture, pack.PackID+"."+backend.TargetName) {
		registration := item.registration
		if familyOnly(registration) {
			continue
		}
		if !isIdentifier(registration.ProviderID) || !hasProvider(registration) || registration.Legacy == nil {
			return Selection[CaptureProvider]{}, ErrProviderMalformed
		}
		claim := registration.Legacy
		lists, err := backendListsMatch(claim, pack, backend)
		if err != nil {
			return Selection[CaptureProvider]{}, err
		}
		if lists && registration.APIVersion == ProviderAPIVersion &&
			claim.PackID == pack.PackID && claim.TargetName == backend.TargetName {
			compatible = append(compatible, item)
		}
	}
	switch len(compatible) {
	case 0:
		return Selection[CaptureProvider]{}, ErrProviderMissing
	case 1:
		return selected(GroupCapture, compatible[0], ProviderAPIVersion), nil
	default:
		return Selection[CaptureProvider]{}, ErrProviderAmbiguous
	}
}

// packMalformed reports invalid pack claim metadata: no claim, another API or
// pack ID, or no provider value. checkDigests also checks the digest list.
func packMalformed[P any](registration Registration[P], packID string, checkDigests bool) bool {
	claim := registration.Legacy
	return claim == nil || registration.APIVersion != ProviderAPIVersion || claim.PackID != packID ||
		!hasProvider(registration) || !validItems(claim.PackVersions) ||
		(checkDigests && !validItems(claim.SetDigests))
}

// packCompatible matches the pack version and the set digest of a pack claim.
// It checks the digest list only after the version matches.
func packCompatible[P any](registration Registration[P], pack PackIdentity, checkDigests bool) (bool, error) {
	if familyOnly(registration) {
		return false, nil
	}
	if packMalformed(registration, pack.PackID, checkDigests) {
		return false, ErrProviderMalformed
	}
	claim := registration.Legacy
	if !slices.Contains(claim.PackVersions, pack.PackVersion) {
		return false, nil
	}
	if !validItems(claim.SetDigests) {
		return false, ErrProviderMalformed
	}
	return slices.Contains(claim.SetDigests, pack.SetDigest), nil
}

// packSelection selects one compatible pack candidate. eager checks the
// digest list of each candidate before the version matches.
func packSelection[P any](candidates []candidate[P], pack PackIdentity, eager bool) ([]candidate[P], error) {
	var compatible []candidate[P]
	for _, item := range exact(candidates, pack.PackID) {
		ok, err := packCompatible(item.registration, pack, eager)
		if err != nil {
			return nil, err
		}
		if ok {
			compatible = append(compatible, item)
		}
	}
	return compatible, nil
}

func optionalSelection[P any](group Group, compatible []candidate[P]) (Selection[P], bool, error) {
	switch len(compatible) {
	case 0:
		return Selection[P]{}, false, nil
	case 1:
		return selected(group, compatible[0], ProviderAPIVersion), true, nil
	default:
		return Selection[P]{}, false, ErrProviderAmbiguous
	}
}

// RuntimeParameters selects the legacy runtime parameter provider of a pack.
// A nil pack, or no compatible candidate, gives a false result.
func (r *Registry) RuntimeParameters(pack *PackIdentity) (Selection[RuntimeParameterProvider], bool, error) {
	if pack == nil {
		return Selection[RuntimeParameterProvider]{}, false, nil
	}
	compatible, err := packSelection(r.runtimeParameters, *pack, true)
	if err != nil {
		return Selection[RuntimeParameterProvider]{}, false, err
	}
	return optionalSelection(GroupRuntimeParameters, compatible)
}

// Startup selects the legacy startup provider of a pack. A nil pack, or no
// compatible candidate, gives a false result.
func (r *Registry) Startup(pack *PackIdentity) (Selection[StartupProvider], bool, error) {
	if pack == nil {
		return Selection[StartupProvider]{}, false, nil
	}
	compatible, err := packSelection(r.startup, *pack, false)
	if err != nil {
		return Selection[StartupProvider]{}, false, err
	}
	return optionalSelection(GroupStartup, compatible)
}

// ParticipantDesktop selects the participant desktop provider of a pack. A
// false result reports an optional absence. A required absence gives
// ErrProviderMissing. Exact candidates of which none is compatible give
// ErrProviderIncompatible. A non-nil installation is the pinned family
// release: a candidate from another release gives ErrProviderInstallationMismatch.
func (r *Registry) ParticipantDesktop(pack *PackIdentity, required bool, installation *Release) (Selection[DesktopProvider], bool, error) {
	absent := func() (Selection[DesktopProvider], bool, error) {
		if required {
			return Selection[DesktopProvider]{}, false, ErrProviderMissing
		}
		return Selection[DesktopProvider]{}, false, nil
	}
	if pack == nil {
		return absent()
	}
	matches := exact(r.desktops, pack.PackID)
	if len(matches) == 0 {
		return absent()
	}
	compatible, err := packSelection(matches, *pack, true)
	if err != nil {
		return Selection[DesktopProvider]{}, false, err
	}
	switch {
	case len(compatible) == 0:
		return Selection[DesktopProvider]{}, false, ErrProviderIncompatible
	case len(compatible) > 1:
		return Selection[DesktopProvider]{}, false, ErrProviderAmbiguous
	case installation != nil && compatible[0].release != *installation:
		return Selection[DesktopProvider]{}, false, ErrProviderInstallationMismatch
	default:
		return selected(GroupParticipantDesktop, compatible[0], ProviderAPIVersion), true, nil
	}
}

// ResetRecord is the provider record of a pending startup reset receipt.
// FamilyTarget is the encoded family target, or empty for a legacy start.
type ResetRecord struct {
	Distribution        string
	DistributionVersion string
	EntryPoint          string
	FamilyTarget        string
}

// StartupReset selects the reset authority of a pending cleanup reset. A
// legacy record selects by the recorded entry name. It requires a compatible
// pack claim, a reset member, and either the recorded release or a declared
// reset action version. A family record follows the family reset rules.
func (r *Registry) StartupReset(pack PackIdentity, record ResetRecord, actionVersion string) (Selection[StartupResetter], error) {
	if record.FamilyTarget != "" {
		return r.familyStartupReset(pack, record, actionVersion)
	}
	var authorized []Selection[StartupResetter]
	for _, item := range exact(r.startup, record.EntryPoint) {
		ok, err := packCompatible(item.registration, pack, false)
		if err != nil {
			return Selection[StartupResetter]{}, err
		}
		resetter, isResetter := item.registration.Provider.(StartupResetter)
		if !ok || !isResetter {
			continue
		}
		recorded := item.release.Name == record.Distribution && item.release.Version == record.DistributionVersion
		if recorded || slices.Contains(item.registration.ResetActionVersions, actionVersion) {
			authorized = append(authorized, Selection[StartupResetter]{
				Provider: resetter, Identity: identity(GroupStartup, item, ProviderAPIVersion),
			})
		}
	}
	switch len(authorized) {
	case 0:
		return Selection[StartupResetter]{}, ErrResetAuthorityUnavailable
	case 1:
		return authorized[0], nil
	default:
		return Selection[StartupResetter]{}, ErrResetAuthorityAmbiguous
	}
}

func selected[P any](group Group, item candidate[P], api string) Selection[P] {
	return Selection[P]{Provider: item.registration.Provider, Identity: identity(group, item, api)}
}
