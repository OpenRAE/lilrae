package adapter

import (
	"context"
	"errors"
	"math"
	"regexp"
	"slices"

	"github.com/OpenRAE/lilrae/internal/canonical"
)

// SmokeAPIVersion is the callable API version of an MCP smoke provider.
const SmokeAPIVersion = "1"

// ErrSmokeTargetNotAdmitted reports a smoke target that the admission does not
// hold exactly once. A provider returns it to report the target as not admitted.
var ErrSmokeTargetNotAdmitted = errors.New("participant smoke target is not admitted")

// SmokeOperation is one MCP tool call of a participant smoke plan. Validates
// receives the result object of the tool call and reports whether it passes.
type SmokeOperation struct {
	CheckID   string
	ServerID  string
	ToolName  string
	Arguments map[string]any
	Validates func(result map[string]any) bool
}

// SmokeCheck declares one check that a smoke provider can emit.
type SmokeCheck struct {
	CheckID  string
	ServerID string
	ToolName string
}

// ReadinessCheck is one admitted readiness check of the profile. OperationID
// names the profile readiness operation. It is not an MCP tool name.
type ReadinessCheck struct {
	CheckID     string
	ServerID    string
	OperationID string
}

// ToolGrant gives the tool names that the profile grants on one MCP server.
type ToolGrant struct {
	ServerID  string
	ToolNames []string
}

// AdmittedServicePort is one declared service port of an admitted node.
type AdmittedServicePort struct {
	Name     string
	Port     int
	Protocol string
}

// AdmittedAddress is one static address of an admitted node on one network.
type AdmittedAddress struct {
	Network string
	Address string
}

// AdmittedNode is one node of the admitted run.
type AdmittedNode struct {
	Name      string
	Services  []AdmittedServicePort
	Addresses []AdmittedAddress
}

// SmokeContext is the admitted input of an MCP smoke provider.
type SmokeContext struct {
	ExtensionAPIVersion string
	ProfileID           string
	ScenarioID          string
	Pack                *PackIdentity
	Nodes               []AdmittedNode
	Grants              []ToolGrant
	Checks              []ReadinessCheck
}

// Node returns the first admitted node with the name.
func (c *SmokeContext) Node(name string) (AdmittedNode, bool) {
	for _, node := range c.Nodes {
		if node.Name == name {
			return node, true
		}
	}
	return AdmittedNode{}, false
}

// Address returns the one address of the node on the network. Zero or several
// addresses, or an absent node, give ErrSmokeTargetNotAdmitted.
func (c *SmokeContext) Address(node, network string) (string, error) {
	admitted, found := c.Node(node)
	if !found {
		return "", ErrSmokeTargetNotAdmitted
	}
	var addresses []string
	for _, item := range admitted.Addresses {
		if item.Network == network {
			addresses = append(addresses, item.Address)
		}
	}
	if len(addresses) != 1 {
		return "", ErrSmokeTargetNotAdmitted
	}
	return addresses[0], nil
}

// SmokeProvider resolves the smoke operations of a profile from admitted inputs.
type SmokeProvider interface {
	Resolve(ctx context.Context, input *SmokeContext) ([]SmokeOperation, error)
}

// ErrSmokeInstallationMismatch reports an MCP smoke plan from a release other
// than the pinned family release.
var ErrSmokeInstallationMismatch = errors.New("participant smoke plan installation mismatch")

// maxSmokeOperations bounds the operations of a smoke plan and the checks of
// a smoke provider.
const maxSmokeOperations = 64

// maxSmokeArgumentBytes bounds the Python JSON text of the arguments of one operation.
const maxSmokeArgumentBytes = 64 * 1024

var smokeIDPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,127}$`)

func isSmokeID(value string) bool { return smokeIDPattern.MatchString(value) }

// SmokePlan is the selected MCP smoke plan. A static plan sets Operations.
// A provider plan sets Provider and Checks. The caller resolves a provider
// plan with admitted inputs, and validates its result with
// ValidateSmokeOperations.
type SmokePlan struct {
	Operations []SmokeOperation
	Provider   SmokeProvider
	Checks     []SmokeCheck
	Identity   ProviderIdentity
}

// SmokePlan selects the one MCP smoke plan of a selector: the profile ID, ".",
// and the scenario catalog ID. Zero or several entries give
// ErrSmokePlanNotUnique. A non-nil installation is the pinned family release.
func (r *Registry) SmokePlan(selector string, installation *Release) (SmokePlan, error) {
	if !isSmokeID(selector) {
		return SmokePlan{}, ErrSmokeSelectorInvalid
	}
	var matches []smokeCandidate
	for _, item := range r.smoke {
		if item.registration.Entry == selector {
			matches = append(matches, item)
		}
	}
	if len(matches) != 1 {
		return SmokePlan{}, ErrSmokePlanNotUnique
	}
	item := matches[0]
	if installation != nil && item.release != *installation {
		return SmokePlan{}, ErrSmokeInstallationMismatch
	}
	identity := ProviderIdentity{
		Group: GroupParticipantMCPSmoke, EntryPoint: selector,
		Distribution: item.release.Name, DistributionVersion: item.release.Version,
	}
	declaration := item.registration.Declaration
	if declaration == nil {
		operations, err := ValidateSmokeOperations(item.registration.Plan)
		if err != nil {
			return SmokePlan{}, err
		}
		return SmokePlan{Operations: operations, Identity: identity}, nil
	}
	if declaration.APIVersion != SmokeAPIVersion || declaration.Provider == nil || !validSmokeChecks(declaration.Checks) {
		return SmokePlan{}, ErrSmokeProviderMalformed
	}
	identity.ExtensionAPIVersion = SmokeAPIVersion
	return SmokePlan{Provider: declaration.Provider, Checks: slices.Clone(declaration.Checks), Identity: identity}, nil
}

func validSmokeChecks(checks []SmokeCheck) bool {
	if len(checks) == 0 || len(checks) > maxSmokeOperations {
		return false
	}
	seen := make(map[string]bool, len(checks))
	for _, check := range checks {
		if !isSmokeID(check.CheckID) || !isSmokeID(check.ServerID) || !isSmokeID(check.ToolName) || seen[check.CheckID] {
			return false
		}
		seen[check.CheckID] = true
	}
	return true
}

// ValidateSmokeOperations validates a smoke plan and returns host-owned
// copies. The plan has 1 to 64 operations with unique check IDs. Each
// identifier is lower case. Each operation has a validator. The arguments
// hold the JSON values that encoding gives back, and the Python JSON text of
// the arguments has at most 64 KiB. Any failure gives ErrSmokePlanMalformed.
func ValidateSmokeOperations(operations []SmokeOperation) ([]SmokeOperation, error) {
	if len(operations) == 0 || len(operations) > maxSmokeOperations {
		return nil, ErrSmokePlanMalformed
	}
	copies := make([]SmokeOperation, 0, len(operations))
	seen := make(map[string]bool, len(operations))
	for _, operation := range operations {
		if !isSmokeID(operation.CheckID) || !isSmokeID(operation.ServerID) || !isSmokeID(operation.ToolName) ||
			operation.Validates == nil || seen[operation.CheckID] {
			return nil, ErrSmokePlanMalformed
		}
		seen[operation.CheckID] = true
		arguments, err := hostArguments(operation.Arguments)
		if err != nil {
			return nil, err
		}
		operation.Arguments = arguments
		copies = append(copies, operation)
	}
	return copies, nil
}

// hostArguments returns a decoded copy of the arguments. It measures the
// text that Python json.dumps gives with its default separators.
func hostArguments(arguments map[string]any) (map[string]any, error) {
	if arguments == nil {
		arguments = map[string]any{}
	}
	separators, finite := pythonSeparators(arguments)
	if !finite {
		return nil, ErrSmokePlanMalformed
	}
	encoded, err := canonical.SortedCompactJSON(arguments)
	if err != nil || len(encoded)+separators > maxSmokeArgumentBytes {
		return nil, ErrSmokePlanMalformed
	}
	decoded, err := canonical.DecodeStrict(encoded)
	if err != nil {
		return nil, ErrSmokePlanMalformed
	}
	copied, ok := decoded.(map[string]any)
	if !ok {
		return nil, ErrSmokePlanMalformed
	}
	return copied, nil
}

// pythonSeparators counts the spaces that the default Python separators add
// to the compact form, and reports whether each float is finite.
func pythonSeparators(value any) (int, bool) {
	switch v := value.(type) {
	case float64:
		return 0, !math.IsNaN(v) && !math.IsInf(v, 0)
	case []any:
		count := max(len(v)-1, 0)
		for _, item := range v {
			inner, finite := pythonSeparators(item)
			if !finite {
				return 0, false
			}
			count += inner
		}
		return count, true
	case map[string]any:
		count := max(2*len(v)-1, 0)
		for _, item := range v {
			inner, finite := pythonSeparators(item)
			if !finite {
				return 0, false
			}
			count += inner
		}
		return count, true
	default:
		return 0, true
	}
}
