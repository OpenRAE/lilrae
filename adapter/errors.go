package adapter

import "errors"

// The selection, admission, and receipt errors. The text of each error is the
// stable code of the Python release. Callers branch with errors.Is. An error
// never holds provider error text or a trial value.
var (
	// ErrProviderMalformed reports invalid metadata of an exact candidate.
	ErrProviderMalformed = errors.New("provider-malformed")
	// ErrProviderAmbiguous reports more than one compatible candidate.
	ErrProviderAmbiguous = errors.New("provider-ambiguous")
	// ErrProviderMissing reports a required provider without a compatible candidate.
	ErrProviderMissing = errors.New("provider-missing")
	// ErrProviderIncompatible reports participant desktop candidates of which none is compatible.
	ErrProviderIncompatible = errors.New("provider-incompatible")
	// ErrProviderInstallationMismatch reports a participant desktop or MCP smoke
	// candidate from a release other than the pinned family release.
	ErrProviderInstallationMismatch = errors.New("provider-installation-mismatch")
	// ErrProviderResolveFailed is the code that a caller gives a failed legacy callback.
	ErrProviderResolveFailed = errors.New("provider-resolve-failed")
	// ErrProviderResultInvalid is the code that a caller gives an invalid legacy callback result.
	ErrProviderResultInvalid = errors.New("provider-result-invalid")
	// ErrHookOperationUnavailable reports a hook context without a core step.
	ErrHookOperationUnavailable = errors.New("provider-hook-operation-unavailable")
	// ErrResetAuthorityAmbiguous reports more than one candidate with reset authority.
	ErrResetAuthorityAmbiguous = errors.New("provider-reset-authority-ambiguous")
	// ErrResetAuthorityUnavailable reports that no candidate has reset authority.
	ErrResetAuthorityUnavailable = errors.New("provider-reset-authority-unavailable")

	// ErrFamilyProviderMissing reports a family capability without a matching candidate.
	ErrFamilyProviderMissing = errors.New("family-provider-missing")
	// ErrFamilyProviderAmbiguous reports more than one matching family candidate.
	ErrFamilyProviderAmbiguous = errors.New("family-provider-ambiguous")
	// ErrFamilyProviderMetadataInvalid reports invalid family metadata of an exact candidate.
	ErrFamilyProviderMetadataInvalid = errors.New("family-provider-metadata-invalid")
	// ErrFamilyProviderInstallationMismatch reports selections from more than one
	// release, or a selection that the trial pins do not permit.
	ErrFamilyProviderInstallationMismatch = errors.New("family-provider-installation-mismatch")
	// ErrFamilyProviderDiscoveryFailed reports more than 64 exact family candidates.
	ErrFamilyProviderDiscoveryFailed = errors.New("family-provider-discovery-failed")
	// ErrFamilyPackageVersionsInconsistent reports a release-set requirement
	// that excludes an installed release.
	ErrFamilyPackageVersionsInconsistent = errors.New("family-package-versions-inconsistent")
	// ErrFamilyContextMismatch reports a callback context that differs from the trial target.
	ErrFamilyContextMismatch = errors.New("family-context-mismatch")
	// ErrFamilyProviderResultInvalid is the code that a caller gives a failed
	// family callback or an invalid family callback result.
	ErrFamilyProviderResultInvalid = errors.New("family-provider-result-invalid")
	// ErrFamilyRuntimeParametersInvalid is the code that a caller gives any
	// failure of family runtime parameter resolution.
	ErrFamilyRuntimeParametersInvalid = errors.New("family-runtime-parameters-invalid")
	// ErrFamilyTargetInvalid reports an invalid family target or target encoding.
	ErrFamilyTargetInvalid = errors.New("family-target-invalid")
	// ErrFamilyTrialInvalid reports a trial that does not bind to its source.
	ErrFamilyTrialInvalid = errors.New("family-trial-invalid")
	// ErrFamilyCaptureResumeInvalid reports a capture resume without exactly
	// one recorded provider.
	ErrFamilyCaptureResumeInvalid = errors.New("family-capture-resume-invalid")

	// ErrSmokeSelectorInvalid reports an MCP smoke selector that is not an identifier.
	ErrSmokeSelectorInvalid = errors.New("participant smoke selector is invalid")
	// ErrSmokePlanNotUnique reports zero or several MCP smoke entries.
	ErrSmokePlanNotUnique = errors.New("exactly one compatible participant smoke plan must be installed")
	// ErrSmokePlanMalformed reports an invalid static MCP smoke plan.
	ErrSmokePlanMalformed = errors.New("participant smoke plan is malformed")
	// ErrSmokeProviderMalformed reports invalid MCP smoke provider metadata.
	ErrSmokeProviderMalformed = errors.New("participant smoke provider is malformed")

	// ErrPayloadValidatorNotUnique reports that the archive has no unique
	// payload validator. The exporter drops the blob with the invalid-transcript limitation.
	ErrPayloadValidatorNotUnique = errors.New("archive validator is not unique")
)

// VerifierRefusalError is a legacy verifier selection refusal. Diagnostic
// holds the bounded text of the blocked report.
type VerifierRefusalError struct {
	Diagnostic string
}

// Error returns the diagnostic.
func (e *VerifierRefusalError) Error() string { return e.Diagnostic }
