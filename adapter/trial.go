package adapter

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"fmt"
	"io"
	"log/slog"
	"slices"

	"github.com/OpenRAE/rae/implementations/go/contract/binding"
	"github.com/OpenRAE/rae/implementations/go/processor/trial"
	"github.com/OpenRAE/rae/implementations/go/sdl"

	"github.com/OpenRAE/lilrae/internal/canonical"
)

// maxSnapshotBytes bounds the canonical snapshot of a family trial.
const maxSnapshotBytes = 16 << 20

// FamilyTrialInput holds the sealed owner inputs of one family trial. Source
// is the family that the caller admitted from the acquired bundle. Family is
// the family of the trial owner. Snapshot is nil, or bytes that must equal the
// canonical snapshot. Pack is the pack identity of the bundle.
type FamilyTrialInput struct {
	Pack     *PackIdentity
	Backend  BackendIdentity
	Source   sdl.Scenario
	Family   sdl.Scenario
	Plan     binding.AdmittedTrialPlanV1
	EntryID  string
	Snapshot []byte
}

// TrialIdentity holds the eight safe lineage identifiers of a trial.
type TrialIdentity struct {
	FamilyID       string `json:"family_id"`
	FamilyDigest   string `json:"family_digest"`
	SnapshotDigest string `json:"snapshot_digest"`
	PlanID         string `json:"plan_id"`
	PlanDigest     string `json:"plan_digest"`
	PlanEntryID    string `json:"plan_entry_id"`
	EntryDigest    string `json:"entry_digest"`
	RunID          string `json:"run_id"`
}

// SelectionDigest identifies one variation point selection without its value.
type SelectionDigest struct {
	VariationPointID string `json:"variation_point_id"`
	RecordDigest     string `json:"record_digest"`
}

// ConfigurationDigest identifies one participant configuration without its value.
type ConfigurationDigest struct {
	ParticipantAddress  string `json:"participant_address"`
	ManifestDigest      string `json:"manifest_digest"`
	ConfigurationDigest string `json:"configuration_digest"`
}

// TrialEvidence projects the qualification, the lineage, and the providers of
// a trial without runtime values.
type TrialEvidence struct {
	Target                    FamilyTarget          `json:"target"`
	Trial                     TrialIdentity         `json:"trial"`
	Providers                 []ProviderIdentity    `json:"providers"`
	Selections                []SelectionDigest     `json:"selections"`
	ParticipantConfigurations []ConfigurationDigest `json:"participant_configurations"`
}

// Trial is one admitted family trial. It holds bytes and safe identifiers
// only. Each accessor returns a detached value. Its text forms show no value.
type Trial struct {
	binding        FamilyBinding
	snapshotDigest string
	snapshot       []byte
	configurations []byte
	identity       TrialIdentity
	selections     []SelectionDigest
	configDigests  []ConfigurationDigest
}

// trialProvenance is the safe part of the RAES trial instantiation provenance.
type trialProvenance struct {
	PlanID      string            `json:"plan_id"`
	PlanDigest  string            `json:"plan_digest"`
	EntryID     string            `json:"plan_entry_id"`
	EntryDigest string            `json:"entry_digest"`
	RunID       string            `json:"run_id"`
	Selections  []SelectionDigest `json:"selections"`
}

// AdmitFamilyTrial binds a sealed trial to the acquired source through public
// RAES functions. Any failure gives ErrFamilyTrialInvalid.
func AdmitFamilyTrial(input *FamilyTrialInput) (*Trial, error) {
	admitted, err := admitFamilyTrial(input)
	if err != nil {
		return nil, ErrFamilyTrialInvalid
	}
	return admitted, nil
}

func admitFamilyTrial(input *FamilyTrialInput) (*Trial, error) {
	if input == nil || input.Pack == nil || input.Source == nil || input.Family == nil {
		return nil, ErrFamilyTrialInvalid
	}
	familyDigest, err := sdl.CanonicalDigest(input.Family)
	if err != nil {
		return nil, fmt.Errorf("family digest: %w", err)
	}
	sourceDigest, err := sdl.CanonicalDigest(input.Source)
	if err != nil || sourceDigest != familyDigest {
		return nil, ErrFamilyTrialInvalid
	}
	scenario, err := trial.InstantiateEntry(input.Plan, input.EntryID, input.Family)
	if err != nil {
		return nil, fmt.Errorf("instantiate trial entry: %w", err)
	}
	familyID, provenance, err := readProvenance(scenario)
	if err != nil {
		return nil, err
	}
	snapshot, err := sdl.CanonicalBytes(scenario)
	if err != nil || len(snapshot) > maxSnapshotBytes || (input.Snapshot != nil && !bytes.Equal(input.Snapshot, snapshot)) {
		return nil, ErrFamilyTrialInvalid
	}
	snapshotDigest, err := sdl.CanonicalDigest(scenario)
	if err != nil {
		return nil, fmt.Errorf("snapshot digest: %w", err)
	}
	configurations, digests, err := sealedConfigurations(input.Plan, provenance)
	if err != nil {
		return nil, err
	}
	target := FamilyTarget{Pack: *input.Pack, FamilyID: familyID, FamilyDigest: familyDigest, Backend: input.Backend}
	return &Trial{
		binding:        FamilyBinding{Target: target},
		snapshotDigest: snapshotDigest,
		snapshot:       snapshot,
		configurations: configurations,
		identity: TrialIdentity{
			FamilyID: familyID, FamilyDigest: familyDigest, SnapshotDigest: snapshotDigest,
			PlanID: provenance.PlanID, PlanDigest: provenance.PlanDigest, PlanEntryID: provenance.EntryID,
			EntryDigest: provenance.EntryDigest, RunID: provenance.RunID,
		},
		selections:    provenance.Selections,
		configDigests: digests,
	}, nil
}

// readProvenance reads the family ID and the trial provenance of an
// instantiated scenario. The plan, entry, and run IDs must be identifiers.
func readProvenance(scenario sdl.InstantiatedScenario) (string, trialProvenance, error) {
	model, err := sdl.ModelBytes(scenario)
	if err != nil {
		return "", trialProvenance{}, fmt.Errorf("scenario model: %w", err)
	}
	var document struct {
		Provenance struct {
			Trial *struct {
				trialProvenance

				FamilyID string `json:"scenario_family_id"`
			} `json:"trial"`
		} `json:"instantiation_provenance"`
	}
	if err := json.Unmarshal(model, &document, json.RejectUnknownMembers(false)); err != nil {
		return "", trialProvenance{}, fmt.Errorf("decode trial provenance: %w", err)
	}
	found := document.Provenance.Trial
	if found == nil || !isIdentifier(found.PlanID) || !isIdentifier(found.EntryID) || !isIdentifier(found.RunID) {
		return "", trialProvenance{}, ErrFamilyTrialInvalid
	}
	if found.Selections == nil {
		found.Selections = []SelectionDigest{}
	}
	return found.FamilyID, found.trialProvenance, nil
}

// sealedConfigurations returns the RFC 8785 JSON of the participant
// configurations of the instantiated entry, and their digests. The entry
// digest binds them to the trial provenance.
func sealedConfigurations(plan binding.AdmittedTrialPlanV1, provenance trialProvenance) ([]byte, []ConfigurationDigest, error) {
	entries, _ := plan.Entries.Value()
	entry, found := entries[provenance.EntryID]
	if !found {
		return nil, nil, ErrFamilyTrialInvalid
	}
	if digest, _ := entry.EntryDigest.Value(); digest != provenance.EntryDigest {
		return nil, nil, ErrFamilyTrialInvalid
	}
	raw, err := json.Marshal(entry.ParticipantConfigurations)
	if err != nil {
		return nil, nil, fmt.Errorf("encode participant configurations: %w", err)
	}
	value, err := canonical.DecodeStrict(raw)
	if err != nil {
		return nil, nil, err
	}
	if value == nil {
		value = []any{}
	}
	encoded, err := canonical.RFC8785(value)
	if err != nil {
		return nil, nil, err
	}
	var digests []ConfigurationDigest
	if err := json.Unmarshal(encoded, &digests, json.RejectUnknownMembers(false)); err != nil {
		return nil, nil, fmt.Errorf("decode configuration digests: %w", err)
	}
	if digests == nil {
		digests = []ConfigurationDigest{}
	}
	return encoded, digests, nil
}

// Target returns the qualified target of the trial.
func (t *Trial) Target() FamilyTarget { return t.binding.Target }

// SnapshotDigest returns the canonical digest of the instantiated scenario.
func (t *Trial) SnapshotDigest() string { return t.snapshotDigest }

// Snapshot returns a copy of the canonical snapshot bytes. The bytes can hold secrets.
func (t *Trial) Snapshot() []byte { return bytes.Clone(t.snapshot) }

// Binding returns a copy of the qualification of the trial.
func (t *Trial) Binding() FamilyBinding { return cloneBinding(t.binding) }

// Pin returns a copy of the trial with the pins of a qualification of the
// same target. Another target gives ErrFamilyContextMismatch.
func (t *Trial) Pin(qualification FamilyBinding) (*Trial, error) {
	if qualification.Target != t.binding.Target {
		return nil, ErrFamilyContextMismatch
	}
	pinned := *t
	pinned.binding = cloneBinding(qualification)
	return &pinned, nil
}

// Scenario admits the snapshot again and returns a detached instantiated scenario.
//
//nolint:ireturn // RAES issues the instantiated scenario only as its opaque interface.
func (t *Trial) Scenario(ctx context.Context) (sdl.InstantiatedScenario, error) {
	scenario, err := sdl.AdmitSnapshotWithContext(ctx, t.snapshot, t.snapshotDigest)
	if err != nil {
		return nil, fmt.Errorf("admit trial snapshot: %w", err)
	}
	return scenario, nil
}

// ParticipantConfigurations decodes fresh participant configuration results.
// The values can hold secrets.
func (t *Trial) ParticipantConfigurations() ([]binding.ParticipantConfigurationResultV1, error) {
	var results []binding.ParticipantConfigurationResultV1
	if err := json.Unmarshal(t.configurations, &results); err != nil {
		return nil, fmt.Errorf("decode participant configurations: %w", err)
	}
	return results, nil
}

// Identity returns the eight safe lineage identifiers.
func (t *Trial) Identity() TrialIdentity { return t.identity }

// Evidence returns the evidence projection of the trial.
func (t *Trial) Evidence() TrialEvidence {
	providers := slices.Clone(t.binding.Providers)
	if providers == nil {
		providers = []ProviderIdentity{}
	}
	return TrialEvidence{
		Target:                    t.binding.Target,
		Trial:                     t.identity,
		Providers:                 providers,
		Selections:                slices.Clone(t.selections),
		ParticipantConfigurations: slices.Clone(t.configDigests),
	}
}

// Format writes a fixed text that holds no trial value.
func (*Trial) Format(state fmt.State, _ rune) {
	io.WriteString(state, "adapter.Trial"+redacted) //nolint:errcheck,gosec // G104: fmt's State writes to an internal buffer and cannot fail.
}

// LogValue returns a fixed value that holds no trial value.
func (*Trial) LogValue() slog.Value { return slog.StringValue("adapter.Trial" + redacted) }

func cloneBinding(value FamilyBinding) FamilyBinding {
	if value.Installation != nil {
		installation := *value.Installation
		value.Installation = &installation
	}
	value.Providers = slices.Clone(value.Providers)
	return value
}
