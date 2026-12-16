package adapter_test

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/OpenRAE/lilrae/adapter"
	"github.com/OpenRAE/lilrae/internal/adaptertest"
)

// corpusPath is the selection corpus that the Python release test
// tests/test_scenario_adapter_conformance.py also reads. Its format notes are
// there.
const corpusPath = "../conformance/testdata/adapter/selection.json"

type corpusDocument struct {
	Corpus int          `json:"corpus"`
	Owner  string       `json:"owner"`
	Cases  []corpusCase `json:"cases"`
}

type corpusCase struct {
	ID         string            `json:"id"`
	Capability string            `json:"capability"`
	Path       string            `json:"path"`
	Candidates []corpusCandidate `json:"candidates"`
	Request    jsontext.Value    `json:"request"`
	Expect     outcome           `json:"expect"`
	Note       string            `json:"note,omitempty"`
}

type corpusCandidate struct {
	ID         string          `json:"id"`
	Capability string          `json:"capability,omitempty"`
	Entry      string          `json:"entry"`
	Release    corpusRelease   `json:"release"`
	Provider   *providerAttrs  `json:"provider,omitempty"`
	Plan       []corpusOperate `json:"plan,omitempty"`
	Repeat     int             `json:"repeat,omitempty"`
}

type corpusRelease struct {
	Name     string              `json:"name"`
	Version  string              `json:"version"`
	Requires []corpusRequirement `json:"requires,omitempty"`
}

type corpusRequirement struct {
	Name    string `json:"name"`
	Minimum string `json:"minimum,omitempty"`
	Below   string `json:"below,omitempty"`
}

type corpusOperate struct {
	CheckID   string         `json:"check_id"`
	ServerID  string         `json:"server_id"`
	ToolName  string         `json:"tool_name"`
	Arguments map[string]any `json:"arguments"`
}

type corpusCheck struct {
	CheckID  string `json:"check_id"`
	ServerID string `json:"server_id"`
	ToolName string `json:"tool_name"`
}

// providerAttrs holds the attributes of one loaded Python provider object. A
// nil pointer is an absent attribute.
type providerAttrs struct {
	ProviderID                   *string                    `json:"provider_id"`
	PluginID                     *string                    `json:"plugin_id"`
	ExtensionAPIVersion          *string                    `json:"extension_api_version"`
	FamilyAPIVersion             *string                    `json:"family_api_version"`
	QualifiedFamilyTargets       []adapter.FamilyTarget     `json:"qualified_family_targets"`
	SupportedPackID              *string                    `json:"supported_pack_id"`
	SupportedPackVersions        []string                   `json:"supported_pack_versions"`
	SupportedPackSetDigests      []string                   `json:"supported_pack_set_digests"`
	BackendTargetName            *string                    `json:"backend_target_name"`
	BackendTargetVersions        []string                   `json:"backend_target_versions"`
	BackendProfiles              []string                   `json:"backend_profiles"`
	BackendTransports            []string                   `json:"backend_transports"`
	QualifiedTargets             *[]adapter.QualifiedTarget `json:"qualified_targets"`
	SupportedResetActionVersions []string                   `json:"supported_reset_action_versions"`
	Checks                       []corpusCheck              `json:"checks"`
	Methods                      []string                   `json:"methods"`
}

type corpusRequest struct {
	Pack           *adapter.PackIdentity      `json:"pack"`
	Backend        adapter.BackendIdentity    `json:"backend"`
	Scenario       adapter.ScenarioIdentity   `json:"scenario"`
	Required       bool                       `json:"required"`
	Installation   *corpusRelease             `json:"installation"`
	Selector       string                     `json:"selector"`
	RegistrationID string                     `json:"registration_id"`
	CaptureRelease *corpusRelease             `json:"capture_release"`
	Target         adapter.FamilyTarget       `json:"target"`
	Providers      []adapter.ProviderIdentity `json:"providers"`
	Installed      map[string]string          `json:"installed"`
	HostRequires   []corpusRequirement        `json:"host_requires"`
	Provenance     resetProvenance            `json:"provenance"`
	ActionVersion  string                     `json:"action_version"`
	Recorded       recordedProvider           `json:"recorded"`
}

type resetProvenance struct {
	Distribution        string `json:"distribution"`
	DistributionVersion string `json:"distribution_version"`
	EntryPoint          string `json:"entry_point"`
	FamilyTarget        string `json:"family_target"`
}

type recordedProvider struct {
	ProviderID          string `json:"provider_id"`
	Distribution        string `json:"distribution"`
	DistributionVersion string `json:"distribution_version"`
}

// outcome is the one result of a case.
type outcome struct {
	Selected  string     `json:"selected,omitempty"`
	Absent    string     `json:"absent,omitempty"`
	Error     string     `json:"error,omitempty"`
	Blocked   string     `json:"blocked,omitempty"`
	Qualified *qualified `json:"qualified,omitempty"`
}

type qualified struct {
	Installation corpusRelease              `json:"installation"`
	Providers    []adapter.ProviderIdentity `json:"providers"`
}

func readCorpus(t *testing.T) corpusDocument {
	t.Helper()
	data, err := os.ReadFile(filepath.FromSlash(corpusPath))
	if err != nil {
		t.Fatalf("read corpus: %v", err)
	}
	var document corpusDocument
	if err := json.Unmarshal(data, &document, json.RejectUnknownMembers(true)); err != nil {
		t.Fatalf("decode corpus: %v", err)
	}
	return document
}

// installation is the compiled registry of one case and the case ID of each
// fake provider.
type installation struct {
	registry *adapter.Registry
	ids      map[any]string
	smoke    map[string][]string
}

func (in *installation) idOf(provider any) string {
	id, ok := in.ids[provider]
	if !ok {
		return "<unknown provider>"
	}
	return id
}

func expanded(candidates []corpusCandidate) []corpusCandidate {
	var out []corpusCandidate
	for i := range candidates {
		item := &candidates[i]
		if item.Repeat == 0 {
			out = append(out, *item)
			continue
		}
		for number := 1; number <= item.Repeat; number++ {
			copied := *item
			copied.ID = fmt.Sprintf("%s-%d", item.ID, number)
			out = append(out, copied)
		}
	}
	return out
}

func requirements(items []corpusRequirement) []adapter.Requirement {
	out := make([]adapter.Requirement, 0, len(items))
	for _, item := range items {
		out = append(out, adapter.Requirement{Name: item.Name, Minimum: item.Minimum, Below: item.Below})
	}
	return out
}

func release(value *corpusRelease) *adapter.Release {
	if value == nil {
		return nil
	}
	return &adapter.Release{Name: value.Name, Version: value.Version}
}

func deref(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

func has(methods []string, name string) bool { return slices.Contains(methods, name) }

// registration converts the attributes of one Python provider object to a
// registration without its provider value.
func registration[P any](entry string, attrs *providerAttrs, verifier bool) adapter.Registration[P] {
	out := adapter.Registration[P]{
		Entry:               entry,
		ProviderID:          deref(attrs.ProviderID),
		APIVersion:          deref(attrs.ExtensionAPIVersion),
		ResetActionVersions: attrs.SupportedResetActionVersions,
	}
	if verifier {
		out.ProviderID = deref(attrs.PluginID)
	}
	if attrs.SupportedPackID != nil || attrs.QualifiedTargets != nil {
		out.Legacy = &adapter.LegacyClaim{
			PackID:         deref(attrs.SupportedPackID),
			PackVersions:   attrs.SupportedPackVersions,
			SetDigests:     attrs.SupportedPackSetDigests,
			TargetName:     deref(attrs.BackendTargetName),
			TargetVersions: attrs.BackendTargetVersions,
			Profiles:       attrs.BackendProfiles,
			Transports:     attrs.BackendTransports,
		}
		if attrs.QualifiedTargets != nil {
			out.Legacy.Targets = *attrs.QualifiedTargets
		}
	}
	if attrs.FamilyAPIVersion != nil {
		out.Family = &adapter.FamilyClaim{APIVersion: *attrs.FamilyAPIVersion, Targets: attrs.QualifiedFamilyTargets}
	}
	return out
}

func accept(map[string]any) bool { return true }

// fake gives the fake provider of one candidate, or nil when the Python
// object lacks the selection method of its capability.
func (in *installation) fake(capability string, item *corpusCandidate) any {
	methods := item.Provider.Methods
	var value any
	switch {
	case capability == "startup" && has(methods, "resolve") && has(methods, "reset"):
		value = &adaptertest.ResettableStartup{}
	case capability == "capture" && has(methods, "resolve") && has(methods, "resume_capture"):
		value = &adaptertest.ResumableCapture{}
	case capability == "verifier" && has(methods, "run"):
		value = &adaptertest.Verifier{}
	case capability == "evidence-payload" && has(methods, "validate"):
		value = &adaptertest.Payload{}
	case has(methods, "resolve"):
		value = map[string]any{
			"serving":               &adaptertest.Serving{},
			"runtime-parameters":    &adaptertest.RuntimeParameters{},
			"startup":               &adaptertest.Startup{},
			"capture":               &adaptertest.Capture{},
			"participant-desktop":   &adaptertest.Desktop{},
			"participant-mcp-smoke": &adaptertest.Smoke{},
		}[capability]
	}
	if value != nil {
		in.ids[value] = item.ID
	}
	return value
}

// as gives the fake as a provider type, or the zero value for no fake.
func as[P any](fake any) P { //nolint:ireturn // P is the provider interface of one capability.
	if value, ok := fake.(P); ok {
		return value
	}
	var zero P
	return zero
}

func entry[P any](item *corpusCandidate, fake any, verifier bool) adapter.Registration[P] {
	value := registration[P](item.Entry, item.Provider, verifier)
	value.Provider = as[P](fake)
	return value
}

func (in *installation) add(distribution *adapter.Distribution, capability string, item *corpusCandidate) error {
	if capability == "participant-mcp-smoke" {
		in.smoke[item.Entry] = append(in.smoke[item.Entry], item.ID)
		distribution.SmokePlans = append(distribution.SmokePlans, in.smokeRegistration(item))
		return nil
	}
	fake := in.fake(capability, item)
	switch capability {
	case "serving":
		distribution.Serving = append(distribution.Serving, entry[adapter.ServingProvider](item, fake, false))
	case "runtime-parameters":
		distribution.RuntimeParameters = append(distribution.RuntimeParameters, entry[adapter.RuntimeParameterProvider](item, fake, false))
	case "startup":
		distribution.Startup = append(distribution.Startup, entry[adapter.StartupProvider](item, fake, false))
	case "capture":
		distribution.Capture = append(distribution.Capture, entry[adapter.CaptureProvider](item, fake, false))
	case "verifier":
		distribution.Verifiers = append(distribution.Verifiers, entry[adapter.Verifier](item, fake, true))
	case "participant-desktop":
		distribution.Desktops = append(distribution.Desktops, entry[adapter.DesktopProvider](item, fake, false))
	case "evidence-payload":
		distribution.PayloadValidators = append(distribution.PayloadValidators, adapter.PayloadRegistration{
			Entry: item.Entry, Validator: as[adapter.PayloadValidator](fake),
		})
	default:
		return fmt.Errorf("unknown capability %q", capability)
	}
	return nil
}

func (in *installation) smokeRegistration(item *corpusCandidate) adapter.SmokeRegistration {
	if item.Provider == nil {
		plan := make([]adapter.SmokeOperation, 0, len(item.Plan))
		for _, operation := range item.Plan {
			plan = append(plan, adapter.SmokeOperation{
				CheckID: operation.CheckID, ServerID: operation.ServerID, ToolName: operation.ToolName,
				Arguments: operation.Arguments, Validates: accept,
			})
		}
		return adapter.SmokeRegistration{Entry: item.Entry, Plan: plan}
	}
	attrs := item.Provider
	declaration := &adapter.SmokeDeclaration{APIVersion: deref(attrs.ExtensionAPIVersion)}
	for _, check := range attrs.Checks {
		declaration.Checks = append(declaration.Checks, adapter.SmokeCheck{
			CheckID: check.CheckID, ServerID: check.ServerID, ToolName: check.ToolName,
		})
	}
	declaration.Provider = as[adapter.SmokeProvider](in.fake("participant-mcp-smoke", item))
	return adapter.SmokeRegistration{Entry: item.Entry, Declaration: declaration}
}

func newInstallation(c *corpusCase, releaseSet adapter.ReleaseSet) (*installation, error) {
	in := &installation{ids: map[any]string{}, smoke: map[string][]string{}}
	var distributions []adapter.Distribution
	candidates := expanded(c.Candidates)
	for i := range candidates {
		item := &candidates[i]
		capability := c.Capability
		if item.Capability != "" {
			capability = item.Capability
		}
		distribution := adapter.Distribution{
			Release:  adapter.Release{Name: item.Release.Name, Version: item.Release.Version},
			Requires: requirements(item.Release.Requires),
		}
		if err := in.add(&distribution, capability, item); err != nil {
			return nil, err
		}
		distributions = append(distributions, distribution)
	}
	in.registry = adapter.NewRegistry(releaseSet, distributions...)
	return in, nil
}

// failure converts a selection error to the result of a case. The archive
// collector of the Python release reports a payload validator that is not
// unique as an invalid transcript.
func failure(err error) outcome {
	var refusal *adapter.VerifierRefusalError
	switch {
	case errors.As(err, &refusal):
		return outcome{Blocked: refusal.Diagnostic}
	case errors.Is(err, adapter.ErrPayloadValidatorNotUnique):
		return outcome{Error: "invalid-transcript"}
	default:
		return outcome{Error: err.Error()}
	}
}

// chosen gives the result of a selection: the error, the absence, or the
// case ID of the selected fake.
func (in *installation) chosen(provider any, ok bool, absent string, err error) outcome {
	switch {
	case err != nil:
		return failure(err)
	case !ok:
		return outcome{Absent: absent}
	default:
		return outcome{Selected: in.idOf(provider)}
	}
}

func evaluate(c *corpusCase) (outcome, error) {
	var request corpusRequest
	if err := json.Unmarshal(c.Request, &request, json.RejectUnknownMembers(true)); err != nil {
		return outcome{}, fmt.Errorf("decode request: %w", err)
	}
	releaseSet := adapter.ReleaseSet{Installed: request.Installed, HostRequires: requirements(request.HostRequires)}
	in, err := newInstallation(c, releaseSet)
	if err != nil {
		return outcome{}, err
	}
	switch c.Path {
	case "legacy":
		return in.legacy(c.Capability, &request)
	case "family":
		return in.family(c.Capability, &request)
	case "legacy-reset", "family-reset":
		provenance := request.Provenance
		selection, err := in.registry.StartupReset(*request.Pack, adapter.ResetRecord{
			Distribution: provenance.Distribution, DistributionVersion: provenance.DistributionVersion,
			EntryPoint: provenance.EntryPoint, FamilyTarget: provenance.FamilyTarget,
		}, request.ActionVersion)
		return in.chosen(selection.Provider, true, "", err), nil
	case "capture-resume":
		recorded := request.Recorded
		selection, err := in.registry.CaptureResume(request.Target, adapter.ProviderIdentity{
			ProviderID: recorded.ProviderID, Distribution: recorded.Distribution,
			DistributionVersion: recorded.DistributionVersion,
		})
		return in.chosen(selection.Provider, true, "", err), nil
	case "qualify":
		binding, err := in.registry.QualifyFamily(request.Target)
		if err != nil {
			return failure(err), nil
		}
		return outcome{Qualified: &qualified{
			Installation: corpusRelease{Name: binding.Installation.Name, Version: binding.Installation.Version},
			Providers:    binding.Providers,
		}}, nil
	default:
		return outcome{}, fmt.Errorf("unknown path %q", c.Path)
	}
}

func (in *installation) legacy(capability string, request *corpusRequest) (outcome, error) {
	registry := in.registry
	switch capability {
	case "serving":
		selection, ok, err := registry.Serving(*request.Pack, request.Backend)
		return in.chosen(selection.Provider, ok, "default", err), nil
	case "runtime-parameters":
		selection, ok, err := registry.RuntimeParameters(request.Pack)
		return in.chosen(selection.Provider, ok, "omitted", err), nil
	case "startup":
		selection, ok, err := registry.Startup(request.Pack)
		return in.chosen(selection.Provider, ok, "omitted", err), nil
	case "capture":
		selection, err := registry.Capture(*request.Pack, request.Backend)
		return in.chosen(selection.Provider, true, "", err), nil
	case "verifier":
		selection, err := registry.Verifier(request.Scenario, request.Backend)
		return in.chosen(selection.Provider, true, "", err), nil
	case "participant-desktop":
		selection, ok, err := registry.ParticipantDesktop(request.Pack, request.Required, release(request.Installation))
		return in.chosen(selection.Provider, ok, "omitted", err), nil
	case "participant-mcp-smoke":
		plan, err := registry.SmokePlan(request.Selector, release(request.Installation))
		if err != nil {
			return failure(err), nil
		}
		if plan.Provider != nil {
			return outcome{Selected: in.idOf(plan.Provider)}, nil
		}
		ids := in.smoke[request.Selector]
		if len(ids) != 1 {
			return outcome{}, errors.New("a static plan was selected from several candidates")
		}
		return outcome{Selected: ids[0]}, nil
	case "evidence-payload":
		selection, ok, err := registry.PayloadValidator(request.RegistrationID, release(request.CaptureRelease))
		return in.chosen(selection.Provider, ok, "not-validated", err), nil
	default:
		return outcome{}, fmt.Errorf("unknown capability %q", capability)
	}
}

func (in *installation) family(capability string, request *corpusRequest) (outcome, error) {
	registry := in.registry
	target := request.Target
	binding := adapter.FamilyBinding{Target: target, Installation: release(request.Installation), Providers: request.Providers}
	switch capability {
	case "serving":
		selection, err := registry.FamilyServing(binding, target.Pack, target.Backend)
		return in.chosen(selection.Provider, true, "", err), nil
	case "runtime-parameters":
		// Runtime parameters are selected before qualification pins a release.
		if binding.Installation != nil || len(binding.Providers) > 0 {
			return outcome{}, errors.New("a runtime parameter case cannot pin a release")
		}
		selection, err := registry.FamilyRuntimeParameters(target)
		return in.chosen(selection.Provider, true, "", err), nil
	case "startup":
		selection, err := registry.FamilyStartup(binding, target.Pack)
		return in.chosen(selection.Provider, true, "", err), nil
	case "capture":
		selection, err := registry.FamilyCapture(binding, target.Pack, target.Backend)
		return in.chosen(selection.Provider, true, "", err), nil
	case "verifier":
		scenario := adapter.ScenarioIdentity{Identity: target.FamilyID, ContentDigest: target.FamilyDigest}
		selection, err := registry.FamilyVerifier(binding, scenario, target.Backend)
		return in.chosen(selection.Provider, true, "", err), nil
	default:
		return outcome{}, fmt.Errorf("unknown capability %q", capability)
	}
}

// TestSelectionCorpus checks that the Go registry gives the result of each
// case of the corpus that the Python release passes.
func TestSelectionCorpus(t *testing.T) {
	t.Parallel()
	document := readCorpus(t)
	if document.Corpus != 1 || len(document.Cases) == 0 {
		t.Fatalf("corpus version %d with %d cases, want version 1 with cases", document.Corpus, len(document.Cases))
	}
	for i := range document.Cases {
		c := &document.Cases[i]
		t.Run(c.ID, func(t *testing.T) {
			t.Parallel()
			got, err := evaluate(c)
			if err != nil {
				t.Fatalf("evaluate: %v", err)
			}
			if diff := cmp.Diff(c.Expect, got); diff != "" {
				t.Errorf("result mismatch (-want +got):\n%s", diff)
			}
		})
	}
}
