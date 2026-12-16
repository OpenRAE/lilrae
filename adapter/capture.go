package adapter

import (
	"context"
	"encoding/json/jsontext"
	"errors"

	"github.com/OpenRAE/rae/implementations/go/contract/binding"
)

// The refusals of the capture source context.
var (
	// ErrCaptureOutputNotGranted refuses a generated output that the contribution does not grant.
	ErrCaptureOutputNotGranted = errors.New("capture-output-not-granted")
	// ErrCaptureOutputNotAdmitted refuses a generated output without exactly
	// one realized artifact and output.
	ErrCaptureOutputNotAdmitted = errors.New("capture-output-not-admitted")
	// ErrCaptureOutputUnavailable reports a granted output that core cannot read.
	ErrCaptureOutputUnavailable = errors.New("capture-output-unavailable")
)

// AcquisitionPhase names the phase of one native evidence acquisition.
type AcquisitionPhase string

// The acquisition phases.
const (
	// PhasePreparation is the startup preparation acquisition. A source can
	// prepare enrollment in this phase only.
	PhasePreparation AcquisitionPhase = "preparation"
	// PhaseMeasurement is the trial measurement acquisition.
	PhaseMeasurement AcquisitionPhase = "measurement"
)

// CollectorStatus is the outcome status of one collector or source.
type CollectorStatus string

// The collector statuses.
const (
	StatusOK                  CollectorStatus = "ok"
	StatusEmptyOK             CollectorStatus = "empty-ok"
	StatusSourceUnavailable   CollectorStatus = "source-unavailable"
	StatusStartupFailure      CollectorStatus = "startup-failure"
	StatusMidRunLoss          CollectorStatus = "mid-run-loss"
	StatusTruncation          CollectorStatus = "truncation"
	StatusClockSkew           CollectorStatus = "clock-skew"
	StatusTimeout             CollectorStatus = "timeout"
	StatusFinalizationFailure CollectorStatus = "finalization-failure"
)

// CaptureVisibility is the visibility class of a collector registration.
type CaptureVisibility string

// The capture visibility classes.
const (
	VisibilityParticipantVisible CaptureVisibility = "participant-visible"
	VisibilityDisclosed          CaptureVisibility = "disclosed"
	VisibilityEvaluatorOnly      CaptureVisibility = "evaluator-only"
	VisibilityApparatusOnly      CaptureVisibility = "apparatus-only"
)

// CaptureContext is the input of a capture provider. Trial is nil outside a
// family trial.
type CaptureContext struct {
	Pack    PackIdentity
	Backend BackendIdentity
	Trial   *Trial
}

// CaptureResumeContext is the input of a capture resume. It is rebuilt from a
// receipt and holds no secret value. TrialIdentity holds the eight lineage
// identifiers of Trial.Identity.
type CaptureResumeContext struct {
	Target        FamilyTarget
	TrialIdentity map[string]string
}

// GeneratedOutputReference names one generated output of one realized artifact.
type GeneratedOutputReference struct {
	Artifact string
	Output   string
}

// CollectorRegistration declares one collector. CaptureOffer is the RAES
// ObservationCaptureOfferModel JSON, or nil. The caller checks it with the
// RAES backend manifest schema. A nil ClockAccuracyMS declares no accuracy.
type CollectorRegistration struct {
	RegistrationID         string
	ImplementationVersion  string
	ContractVersion        string
	ChannelKind            string
	CaptureKind            string
	CaptureScope           string
	WindowKinds            []string
	MediaTypes             []string
	RequiredArtifactRoles  []string
	SupportedSensitivities []string
	SupportsRedaction      bool
	IntegrityModes         []string
	SealingModes           []string
	SupportsRetention      bool
	SupportsLossDisclosure bool
	VisibilityClass        CaptureVisibility
	RedactionPolicies      []string
	RetentionPolicies      []string
	CaptureOffer           jsontext.Value
	ClockAccuracyMS        *int
}

// CaptureContribution is the capture contribution of a pack.
// RuntimeAdapter and PropositionInterpreter are nil when absent.
type CaptureContribution struct {
	Registrations              []CollectorRegistration
	NativeRegistrationIDs      []string
	MeasurementRegistrationIDs []string
	RuntimeEnvironmentKeys     []string
	TranscriptRegistrationID   string
	RuntimeAdapter             CaptureRuntimeAdapter
	PropositionInterpreter     PropositionInterpreter
	GeneratedOutputRefs        []GeneratedOutputReference
}

// CaptureProvider resolves the capture contribution of a pack.
type CaptureProvider interface {
	Resolve(ctx context.Context, input CaptureContext) (CaptureContribution, error)
}

// CaptureResumer is the optional member that rebinds a family capture at
// finalization. A family contribution with a transcript registration requires it.
type CaptureResumer interface {
	ResumeCapture(ctx context.Context, input CaptureResumeContext) (CaptureContribution, error)
}

// CaptureSourceContext is the input of a native source factory. Environment
// values are secrets. Realization is the RAES realization JSON of the run.
type CaptureSourceContext struct {
	Operations  RuntimeOperations
	Realization jsontext.Value
	Environment map[string]Secret
	Trial       *Trial
	Phase       AcquisitionPhase
	Outputs     GeneratedOutputReader
	Enrollment  EnrollmentRetainer
}

// MayPrepare reports whether the source can prepare enrollment.
func (c *CaptureSourceContext) MayPrepare() bool { return c.Phase == PhasePreparation }

// GeneratedOutputReader reads one granted generated output.
type GeneratedOutputReader interface {
	ReadGeneratedOutput(ctx context.Context, ref GeneratedOutputReference) ([]byte, error)
}

// EnrollmentRetainer records the agent IDs of observed nodes and returns the
// IDs that were retained before the call. A nil map reports that no record
// is available.
type EnrollmentRetainer interface {
	RetainEnrollmentIDs(ctx context.Context, observed map[string]string) (map[string]string, error)
}

// SourceResult is the result of one windowed source fetch. Records and Chunks
// can hold secrets. ObserverEffect and the source references of
// SourcePipeline must hold no secret, as core does not redact them.
type SourceResult struct {
	Status         CollectorStatus
	Records        []map[string]any
	DroppedCount   int
	SourceMinTime  string
	SourceMaxTime  string
	Chunks         [][]byte
	MediaType      string
	ObserverEffect string
	SourcePipeline map[string]any
}

// WindowedSource fetches the native evidence of one time window. The bounds
// are RFC 3339 times.
type WindowedSource interface {
	Fetch(ctx context.Context, start, end string) (SourceResult, error)
}

// CaptureBinding pins one collector registration to one capture requirement.
type CaptureBinding struct {
	CaptureSpecID              string
	RequirementID              string
	WindowRefs                 []string
	RegistrationID             string
	ImplementationVersion      string
	ContractVersion            string
	EffectiveConfigDigest      string
	ChannelRefID               string
	ChannelRefVersion          *string
	ChannelKind                string
	CaptureKind                string
	CaptureScope               string
	ExpectedMediaTypes         []string
	RequiredArtifactRoles      []string
	Sensitivity                string
	RedactionRequired          bool
	IntegrityRequirements      []string
	RetentionPolicy            *string
	LossDisclosureRequired     bool
	VisibilityClass            CaptureVisibility
	AcceptedLimitation         *string
	ComparabilityDisclosureRef *string
	RedactionPolicy            *string
	OutputContract             string
}

// Clock gives RFC 3339 times to a collector.
type Clock interface {
	Now() string
}

// CollectorContext is the input of a collector start.
type CollectorContext struct {
	PlannedTrialID         string
	RunID                  string
	AttemptID              string
	Binding                CaptureBinding
	ProgressTimeoutSeconds float64
	Clock                  Clock
}

// CollectorOutcome is the result of a collector stop. Chunks can hold secrets.
type CollectorOutcome struct {
	Status         CollectorStatus
	StartedAt      string
	FinishedAt     string
	Chunks         [][]byte
	MediaType      string
	EventCount     int
	DroppedCount   int
	SourceMinTime  string
	SourceMaxTime  string
	ObserverEffect string
	Detail         string
	SourcePipeline map[string]any
}

// CollectorHandle is the opaque state of one started collector.
type CollectorHandle any

// Collector collects the evidence of one registration.
type Collector interface {
	RegistrationID() string
	Start(ctx context.Context, input CollectorContext) (CollectorHandle, error)
	Stop(ctx context.Context, handle CollectorHandle) (CollectorOutcome, error)
}

// TranscriptCounts gives the expected entry and frame counts of a retained
// transcript. A nil count is not checked.
type TranscriptCounts struct {
	Entries *int
	Frames  *int
}

// CaptureRuntimeAdapter gives the native sources and the transcript members
// of a capture contribution.
type CaptureRuntimeAdapter interface {
	// NativeSources maps registration IDs to sources for one acquisition.
	NativeSources(ctx context.Context, input *CaptureSourceContext) (map[string]WindowedSource, error)
	// BindingFromProjection rebuilds the transcript binding from its persisted
	// projection, as decoded JSON.
	BindingFromProjection(ctx context.Context, projection map[string]any) (CaptureBinding, error)
	// FinalizedTranscriptCollector receives the decoded broker export, or nil
	// when the export does not match the authority.
	FinalizedTranscriptCollector(ctx context.Context, binding CaptureBinding, export any, activatedAt string) (Collector, error)
	// ValidateRetainedTranscript receives the decoded retained transcript.
	ValidateRetainedTranscript(ctx context.Context, payload any, counts TranscriptCounts) error
}

// TrialEndObserver is the optional runtime adapter member that observes the
// end of a trial body. Core contains its errors.
type TrialEndObserver interface {
	ObserveTrialEnd(ctx context.Context, startedAt, endedAt string) error
}

// PropositionInput is one observed-state assertion that core asks the
// interpreter to evaluate. Polarity is "positive" or "negative". Payload is
// the proposition operation payload of the RAES evaluation plan.
type PropositionInput struct {
	AssertionAddress   string
	PropositionAddress string
	Polarity           string
	Payload            map[string]any
	EvidenceRecords    []binding.ExperimentEvidenceRecordV1
}

// PropositionInterpreter evaluates observed-state propositions from native
// evidence. CapabilityIDs gives the evidence requirement references that the
// interpreter covers. A nil result leaves the core fallback in place.
type PropositionInterpreter interface {
	CapabilityIDs() []string
	Interpret(ctx context.Context, input PropositionInput) (*binding.PropositionTruthResultV1, error)
}
