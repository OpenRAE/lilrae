package adapter

import (
	"maps"
	"slices"
)

// Group is the persisted group name of one capability. Trial evidence and
// receipts hold it.
type Group string

// The capability groups.
const (
	GroupServing             Group = "aptl.pack_backend_interactions"
	GroupRuntimeParameters   Group = "aptl.scenario_runtime_parameters"
	GroupStartup             Group = "aptl.scenario_startup"
	GroupCapture             Group = "aptl.scenario_capture"
	GroupVerifier            Group = "aptl.scenario_verifiers"
	GroupParticipantDesktop  Group = "aptl.participant_desktop"
	GroupParticipantMCPSmoke Group = "aptl.participant_mcp_smoke_plans"
	GroupEvidencePayload     Group = "aptl.evidence_payload"
)

// The callable API versions.
const (
	// ProviderAPIVersion is the callable API of every capability except the verifier.
	ProviderAPIVersion = "1"
	// VerifierAPIVersion is the callable API of a verifier.
	VerifierAPIVersion = "2"
)

// ProviderIdentity is the safe identity of one selected provider. Trial
// evidence persists it with these member names.
type ProviderIdentity struct {
	Group               Group  `json:"group"`
	EntryPoint          string `json:"entry_point"`
	ProviderID          string `json:"provider_id"`
	Distribution        string `json:"distribution"`
	DistributionVersion string `json:"distribution_version"`
	ExtensionAPIVersion string `json:"extension_api_version"`
}

// Release gives the release of the identity.
func (p ProviderIdentity) Release() Release {
	return Release{Name: p.Distribution, Version: p.DistributionVersion}
}

// LegacyClaim is the legacy compatibility metadata of a registration. Each
// capability reads only its own fields:
//
//   - Serving and capture read every field except Targets.
//   - Runtime parameters, startup, and participant desktop read PackID,
//     PackVersions, and SetDigests.
//   - A verifier reads Targets.
//
// An empty Transports list matches each transport.
type LegacyClaim struct {
	PackID         string
	PackVersions   []string
	SetDigests     []string
	TargetName     string
	TargetVersions []string
	Profiles       []string
	Transports     []string
	Targets        []QualifiedTarget
}

// FamilyClaim is the family metadata of a registration. APIVersion must be
// FamilyAPIVersion. Targets holds 1 to 64 unique valid targets.
type FamilyClaim struct {
	APIVersion string
	Targets    []FamilyTarget
}

// Registration registers one provider under one entry name. ProviderID is the
// plugin ID of a verifier. A nil Legacy declares no legacy claim, and a nil
// Family declares no family claim. A nil Provider is malformed metadata.
// ResetActionVersions gives the cleanup action versions that this release can
// reset for another release version. Only startup reads it.
type Registration[P any] struct {
	Entry               string
	ProviderID          string
	APIVersion          string
	Legacy              *LegacyClaim
	Family              *FamilyClaim
	ResetActionVersions []string
	Provider            P
}

// SmokeDeclaration is the provider form of an MCP smoke registration.
// APIVersion must be SmokeAPIVersion.
type SmokeDeclaration struct {
	APIVersion string
	Checks     []SmokeCheck
	Provider   SmokeProvider
}

// SmokeRegistration registers one MCP smoke plan. A nil Declaration makes
// Plan the static plan.
type SmokeRegistration struct {
	Entry       string
	Plan        []SmokeOperation
	Declaration *SmokeDeclaration
}

// PayloadRegistration registers one evidence payload validator under one
// collector registration ID.
type PayloadRegistration struct {
	Entry     string
	Validator PayloadValidator
}

// Distribution is one compiled adapter release and its registrations.
// Requires holds the release-set requirements of the release.
type Distribution struct {
	Release           Release
	Requires          []Requirement
	Serving           []Registration[ServingProvider]
	RuntimeParameters []Registration[RuntimeParameterProvider]
	Startup           []Registration[StartupProvider]
	Capture           []Registration[CaptureProvider]
	Verifiers         []Registration[Verifier]
	Desktops          []Registration[DesktopProvider]
	SmokePlans        []SmokeRegistration
	PayloadValidators []PayloadRegistration
}

// candidate is one registration and the release that holds it.
type candidate[P any] struct {
	registration Registration[P]
	release      Release
	requires     []Requirement
}

// Selection is one selected provider and its safe identity.
type Selection[P any] struct {
	Provider P
	Identity ProviderIdentity
}

// Registry holds the compiled adapter releases. It never changes after
// construction, so concurrent use is safe.
type Registry struct {
	releaseSet        ReleaseSet
	serving           []candidate[ServingProvider]
	runtimeParameters []candidate[RuntimeParameterProvider]
	startup           []candidate[StartupProvider]
	capture           []candidate[CaptureProvider]
	verifiers         []candidate[Verifier]
	desktops          []candidate[DesktopProvider]
	smoke             []smokeCandidate
	payloads          []payloadCandidate
}

type smokeCandidate struct {
	registration SmokeRegistration
	release      Release
}

type payloadCandidate struct {
	registration PayloadRegistration
	release      Release
}

// NewRegistry builds the registry from explicit values. It copies each slice
// and map. It does not validate metadata: selection validates the metadata of
// the exact candidates of one selector only.
func NewRegistry(releaseSet ReleaseSet, distributions ...Distribution) *Registry {
	registry := &Registry{releaseSet: ReleaseSet{
		Installed:    maps.Clone(releaseSet.Installed),
		HostRequires: slices.Clone(releaseSet.HostRequires),
	}}
	for i := range distributions {
		release := &distributions[i]
		requires := slices.Clone(release.Requires)
		registry.serving = appendCandidates(registry.serving, release.Release, requires, release.Serving)
		registry.runtimeParameters = appendCandidates(registry.runtimeParameters, release.Release, requires, release.RuntimeParameters)
		registry.startup = appendCandidates(registry.startup, release.Release, requires, release.Startup)
		registry.capture = appendCandidates(registry.capture, release.Release, requires, release.Capture)
		registry.verifiers = appendCandidates(registry.verifiers, release.Release, requires, release.Verifiers)
		registry.desktops = appendCandidates(registry.desktops, release.Release, requires, release.Desktops)
		for _, item := range release.SmokePlans {
			registry.smoke = append(registry.smoke, smokeCandidate{registration: cloneSmoke(item), release: release.Release})
		}
		for _, item := range release.PayloadValidators {
			registry.payloads = append(registry.payloads, payloadCandidate{registration: item, release: release.Release})
		}
	}
	return registry
}

func appendCandidates[P any](to []candidate[P], release Release, requires []Requirement, items []Registration[P]) []candidate[P] {
	for _, item := range items {
		to = append(to, candidate[P]{registration: cloneRegistration(item), release: release, requires: requires})
	}
	return to
}

func cloneRegistration[P any](item Registration[P]) Registration[P] {
	item.ResetActionVersions = slices.Clone(item.ResetActionVersions)
	if item.Legacy != nil {
		legacy := *item.Legacy
		legacy.PackVersions = slices.Clone(legacy.PackVersions)
		legacy.SetDigests = slices.Clone(legacy.SetDigests)
		legacy.TargetVersions = slices.Clone(legacy.TargetVersions)
		legacy.Profiles = slices.Clone(legacy.Profiles)
		legacy.Transports = slices.Clone(legacy.Transports)
		legacy.Targets = slices.Clone(legacy.Targets)
		item.Legacy = &legacy
	}
	if item.Family != nil {
		family := *item.Family
		family.Targets = slices.Clone(family.Targets)
		item.Family = &family
	}
	return item
}

func cloneSmoke(item SmokeRegistration) SmokeRegistration {
	item.Plan = slices.Clone(item.Plan)
	for i := range item.Plan {
		item.Plan[i].Arguments = maps.Clone(item.Plan[i].Arguments)
	}
	if item.Declaration != nil {
		declaration := *item.Declaration
		declaration.Checks = slices.Clone(declaration.Checks)
		item.Declaration = &declaration
	}
	return item
}

// exact returns the candidates with the entry name.
func exact[P any](candidates []candidate[P], entry string) []candidate[P] {
	var matches []candidate[P]
	for _, item := range candidates {
		if item.registration.Entry == entry {
			matches = append(matches, item)
		}
	}
	return matches
}

// hasProvider reports whether a registration holds a provider value.
func hasProvider[P any](registration Registration[P]) bool {
	return any(registration.Provider) != nil
}

// familyOnly reports whether a registration declares family metadata and no
// legacy claim. Legacy selection skips such a candidate.
func familyOnly[P any](registration Registration[P]) bool {
	return registration.Family != nil && registration.Legacy == nil
}

func identity[P any](group Group, item candidate[P], api string) ProviderIdentity {
	return ProviderIdentity{
		Group:               group,
		EntryPoint:          item.registration.Entry,
		ProviderID:          item.registration.ProviderID,
		Distribution:        item.release.Name,
		DistributionVersion: item.release.Version,
		ExtensionAPIVersion: api,
	}
}

// validItems reports whether each item of a claim list is not empty.
func validItems(items []string) bool {
	return !slices.Contains(items, "")
}
