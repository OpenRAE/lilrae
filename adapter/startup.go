package adapter

import "context"

// StartupCapability names one optional lifecycle capability of a startup plan.
type StartupCapability string

// The startup capabilities.
const (
	CapabilitySSH                StartupCapability = "ssh"
	CapabilityHostTools          StartupCapability = "host_tools"
	CapabilityMCP                StartupCapability = "mcp"
	CapabilityNativeEvidence     StartupCapability = "native_evidence"
	CapabilityParticipantDesktop StartupCapability = "participant_desktop"
)

// StartupHook names one hook that a startup plan declares. A declared hook
// requires its optional provider member.
type StartupHook string

// The startup hooks.
const (
	// HookStackEnvironment requires StackEnvironmentPreparer.
	HookStackEnvironment StartupHook = "stack_environment"
	// HookReset requires StartupResetter.
	HookReset StartupHook = "reset"
)

// PreparationPhase names the lifecycle phase of a stack environment hook call.
type PreparationPhase string

// The preparation phases in the order of use.
const (
	PhaseEnvironment            PreparationPhase = "environment"
	PhasePreStartConfiguration  PreparationPhase = "pre_start_configuration"
	PhasePreStartStorage        PreparationPhase = "pre_start_storage"
	PhasePreStartTrust          PreparationPhase = "pre_start_trust"
	PhasePreStartServiceTrust   PreparationPhase = "pre_start_service_trust"
	PhasePreStartArtifacts      PreparationPhase = "pre_start_artifacts"
	PhasePostStartReadiness     PreparationPhase = "post_start_readiness"
	PhasePostStartConfiguration PreparationPhase = "post_start_configuration"
)

// EnvironmentAlias copies the operator environment value of Source to Target.
// It holds names only.
type EnvironmentAlias struct {
	Target string
	Source string
}

// EnvironmentFixture is one project environment value. Value is a secret.
type EnvironmentFixture struct {
	Name  string
	Value Secret
}

// AccountCredentialFixture refers to one part of an authored secret fixture
// credential. Part is "username" or "secret". The caller resolves it to an
// EnvironmentFixture.
type AccountCredentialFixture struct {
	Name         string
	Account      string
	CredentialID string
	Part         string
}

// ContainerEnvironmentBinding gives Variable the container name of the node
// with the semantic name.
type ContainerEnvironmentBinding struct {
	Variable     string
	SemanticName string
}

// MCPServerCredentials names the environment keys of one MCP server.
type MCPServerCredentials struct {
	ServerID        string
	EnvironmentKeys []string
}

// EnvironmentGrant grants one consumer of the pack one project environment
// variable. It holds locators only. SourceKind must be "project-env-file".
type EnvironmentGrant struct {
	Pack           string
	Consumer       string
	Variable       string
	SourceKind     string
	SourceVariable string
}

// StartupPlan declares the startup contribution of a pack. It invokes no
// lifecycle effect. A nil MinimumMaxMapCount declares no requirement.
type StartupPlan struct {
	SeedScript                string
	RequiredProfiles          []string
	ActivationProfiles        []string
	EnvironmentAliases        []EnvironmentAlias
	EnvironmentFixtures       []EnvironmentFixture
	AccountCredentialFixtures []AccountCredentialFixture
	ContainerEnvironment      []ContainerEnvironmentBinding
	LifecycleCapabilities     []StartupCapability
	StartupHooks              []StartupHook
	SeedEnvironmentKeys       []string
	MCPBuildScript            string
	MCPServerKeys             []MCPServerCredentials
	NativeMCPIngress          bool
	MinimumMaxMapCount        *int
	EnvironmentGrants         []EnvironmentGrant
}

// StartupProvider resolves the startup plan of a pack.
type StartupProvider interface {
	Resolve(ctx context.Context, bundle Bundle) (StartupPlan, error)
}

// HookContext is the input of a startup hook. Operations admits the scenario
// node names of a family trial, and no node for a family reset. Phase and
// Operation are empty for a reset. Target is set for a family reset only.
type HookContext struct {
	Operations RuntimeOperations
	Phase      PreparationPhase
	Operation  func(ctx context.Context) (*StepResult, error)
	Trial      *Trial
	Target     *FamilyTarget
}

// RunOperation runs the core step of the hook. A context without a step gives
// ErrHookOperationUnavailable.
func (c *HookContext) RunOperation(ctx context.Context) (*StepResult, error) {
	if c.Operation == nil {
		return nil, ErrHookOperationUnavailable
	}
	return c.Operation(ctx)
}

// StackEnvironmentPreparer is the optional stack environment hook. The hook
// must call RunOperation to run the core step. A nil result is a pass.
type StackEnvironmentPreparer interface {
	PrepareStackEnvironment(ctx context.Context, hook *HookContext) (*StepResult, error)
}

// StartupResetter is the optional pending cleanup reset hook.
type StartupResetter interface {
	Reset(ctx context.Context, hook *HookContext) error
}

// HealthProbe declares a Compose health check of one service. Test starts
// with "CMD". The times are whole seconds.
type HealthProbe struct {
	Service            string
	Test               []string
	IntervalSeconds    int
	TimeoutSeconds     int
	Retries            int
	StartPeriodSeconds int
}

// HealthDependency makes Service wait until Dependency is healthy.
type HealthDependency struct {
	Service    string
	Dependency string
}

// ComposeStartupPolicy is the health overlay of a Compose realization.
type ComposeStartupPolicy struct {
	Probes       []HealthProbe
	Dependencies []HealthDependency
}

// ComposeStartupPolicyProvider is the optional Compose startup policy member.
// It must be pure and deterministic.
type ComposeStartupPolicyProvider interface {
	ComposeStartupPolicy(ctx context.Context) (ComposeStartupPolicy, error)
}

// ServiceFileMount mounts one project file read-only at Target in Service.
type ServiceFileMount struct {
	Service     string
	ProjectFile string
	Target      string
}

// ServiceEnvironmentFile adds one project environment file to Service.
type ServiceEnvironmentFile struct {
	Service     string
	ProjectFile string
}

// ServiceContainerNameEnvironment sets Variable in Service to the container
// name of TargetService.
type ServiceContainerNameEnvironment struct {
	Service       string
	Variable      string
	TargetService string
}

// ComposeServicePolicy is the service overlay of a Compose realization.
type ComposeServicePolicy struct {
	Mounts                   []ServiceFileMount
	EnvironmentFiles         []ServiceEnvironmentFile
	ContainerNameEnvironment []ServiceContainerNameEnvironment
}

// ComposeServicePolicyProvider is the optional Compose service policy member.
// Core calls it more than once, so it must be pure and deterministic.
type ComposeServicePolicyProvider interface {
	ComposeServicePolicy(ctx context.Context) (ComposeServicePolicy, error)
}

// RuntimeRealizer is the optional post-start runtime realization member. Trial
// is nil outside a family trial. A non-empty result reports failures.
type RuntimeRealizer interface {
	RealizeRuntime(ctx context.Context, operations RuntimeOperations, nodes []NodeRealization, trial *Trial) ([]string, error)
}

// ConcernPath is the RAES payload path of one runtime concern.
type ConcernPath []string

// ObservedConcern pairs one concern path with its reading.
type ObservedConcern struct {
	Path    ConcernPath
	Reading ConcernReading
}

// RuntimeObserver is the optional runtime observation member.
// ObservedRuntimeConcerns maps each RAES concern kind to its RAES observation
// strength. Core discards every reading of a node when one reading is invalid.
type RuntimeObserver interface {
	ObservedRuntimeConcerns() map[string]string
	ObserveRuntime(ctx context.Context, operations RuntimeOperations, node NodeRealization, trial *Trial) ([]ObservedConcern, error)
}

// RuntimeSelectionReporter is the optional member that reports value-free
// runtime selections.
type RuntimeSelectionReporter interface {
	RuntimeSelections() []RuntimeSelection
}
