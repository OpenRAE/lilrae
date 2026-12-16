package adapter

import (
	"context"
	"encoding/json/jsontext"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"
)

// VerificationStatus is the status of a verification report or check.
type VerificationStatus string

// The verification statuses. A check is passed or failed only.
const (
	VerificationPassed  VerificationStatus = "passed"
	VerificationFailed  VerificationStatus = "failed"
	VerificationBlocked VerificationStatus = "blocked"
)

// PrerequisiteStatus is the status of one verification prerequisite.
type PrerequisiteStatus string

// The prerequisite statuses.
const (
	PrerequisiteSatisfied   PrerequisiteStatus = "satisfied"
	PrerequisiteUnsatisfied PrerequisiteStatus = "unsatisfied"
)

// ReportAPIVersion is the API version of a verification report.
const ReportAPIVersion = "1"

// PrerequisiteResult is the result of one prerequisite.
type PrerequisiteResult struct {
	PrerequisiteID string
	Status         PrerequisiteStatus
	Diagnostic     string
}

// VerificationCheck is the result of one check. Category is an identifier.
type VerificationCheck struct {
	CheckID    string
	Status     VerificationStatus
	Diagnostic string
	Category   string
}

// VerificationReport is the report of a verifier run. Core sets the plugin,
// release, entry, and elapsed time values.
type VerificationReport struct {
	Status              VerificationStatus
	Scenario            ScenarioIdentity
	Backend             BackendIdentity
	APIVersion          string
	RunID               string
	AttemptID           string
	ExtensionAPIVersion string
	Prerequisites       []PrerequisiteResult
	Checks              []VerificationCheck
	Diagnostics         []string
}

// ReachabilityObservation is the result of a reachability probe.
type ReachabilityObservation struct {
	Reached     bool
	Tested      []string
	Diagnostics []string
}

// DetectionObservation is the result of an evidence collection.
type DetectionObservation struct {
	Observed    bool
	Diagnostics []string
}

// NetworkTarget is one peer container and its address on a shared network.
type NetworkTarget struct {
	Container string
	Address   string
}

// AlertReadResult is the result of one alert read. LossCategory is empty
// when the read lost no data.
type AlertReadResult struct {
	Records      []map[string]any
	LossCategory string
	Complete     bool
}

// AlertReader reads the alerts of one time window. Operations admits the
// realized nodes of the run.
type AlertReader interface {
	ReadAlerts(ctx context.Context, operations RuntimeOperations, realization jsontext.Value, start, end string) (AlertReadResult, error)
}

// EvidenceRequest is the input of an evidence collection. Core calls Trigger
// once, and again on each poll. The effective deadline is the earlier of
// Deadline and the context deadline.
type EvidenceRequest struct {
	Trigger      func(ctx context.Context) error
	AlertMatches func(alert map[string]any) bool
	AlertReader  AlertReader
	Deadline     time.Time
	PollInterval time.Duration
}

// VerificationOperations are the bounded live operations of a verifier. An
// origin is a semantic container name. A command has 1 to 64 arguments. A
// timeout is a whole number of seconds from 1 to 300.
type VerificationOperations interface {
	ReachabilityFrom(ctx context.Context, origin string) (ReachabilityObservation, error)
	SharedNetworkTargets(ctx context.Context, origin string) ([]NetworkTarget, error)
	TCPReachableFrom(ctx context.Context, origin, address string, port int) (bool, error)
	ExecuteInNode(ctx context.Context, origin string, argv []string, timeout time.Duration) (bool, error)
	CollectEvidence(ctx context.Context, request EvidenceRequest) (DetectionObservation, error)
}

// VerificationContext is the input of a verifier run. Observations holds
// redacted facts only, never credentials. Trial is nil outside a family trial.
type VerificationContext struct {
	RunID               string
	AttemptID           string
	Scenario            ScenarioIdentity
	Backend             BackendIdentity
	ExtensionAPIVersion string
	Deadline            time.Time
	PollInterval        time.Duration
	Operations          VerificationOperations
	Observations        map[string]any
	Trial               *Trial
}

// Verifier verifies the live state of a scenario.
type Verifier interface {
	Run(ctx context.Context, input *VerificationContext) (VerificationReport, error)
}

// Verifier selects the legacy verifier of a scenario on a backend. The
// selector is the scenario identity, ".", and the target name. A refusal is a
// *VerifierRefusalError with the blocked diagnostic.
func (r *Registry) Verifier(scenario ScenarioIdentity, backend BackendIdentity) (Selection[Verifier], error) {
	selector := scenario.Identity + "." + backend.TargetName
	want := QualifiedTarget{Scenario: scenario, Backend: backend}
	var compatible []candidate[Verifier]
	var reasons []string
	for _, item := range exact(r.verifiers, selector) {
		registration := item.registration
		if familyOnly(registration) {
			continue
		}
		if !validVerifierMetadata(item) {
			return Selection[Verifier]{}, &VerifierRefusalError{Diagnostic: "verifier-metadata-invalid"}
		}
		if registration.APIVersion != VerifierAPIVersion {
			reasons = append(reasons, "incompatible extension api version")
			continue
		}
		if !validQualifiedTargets(registration.Legacy) {
			return Selection[Verifier]{}, &VerifierRefusalError{Diagnostic: "verifier-metadata-invalid"}
		}
		if slices.Contains(registration.Legacy.Targets, want) {
			compatible = append(compatible, item)
			continue
		}
		reasons = append(reasons, nearestMismatch(registration.ProviderID, registration.Legacy.Targets, want))
	}
	return verifierOutcome(selector, scenario.Identity, compatible, reasons)
}

// verifierOutcome gives the selection of exactly one compatible verifier, or
// the refusal with the Python diagnostic text.
func verifierOutcome(selector, scenario string, compatible []candidate[Verifier], reasons []string) (Selection[Verifier], error) {
	switch len(compatible) {
	case 1:
		return selected(GroupVerifier, compatible[0], VerifierAPIVersion), nil
	case 0:
		detail := ""
		if len(reasons) > 0 {
			detail = " (" + strings.Join(reasons, "; ") + ")"
		}
		return Selection[Verifier]{}, &VerifierRefusalError{Diagnostic: fmt.Sprintf(
			"no compatible scenario verifier is installed for selector %s%s", pythonRepr(selector), detail)}
	default:
		names := make([]string, 0, len(compatible))
		for _, item := range compatible {
			names = append(names, item.registration.ProviderID)
		}
		slices.Sort(names)
		return Selection[Verifier]{}, &VerifierRefusalError{Diagnostic: fmt.Sprintf(
			"several scenario verifiers claim scenario %s: %s. Exactly one must be installed.",
			pythonRepr(scenario), strings.Join(names, ", "))}
	}
}

// validVerifierMetadata checks the verifier value, the plugin ID, the API
// text, the entry name, and the release identity.
func validVerifierMetadata(item candidate[Verifier]) bool {
	registration := item.registration
	return hasProvider(registration) && isIdentifier(registration.ProviderID) &&
		isText(registration.APIVersion) && isIdentifier(registration.Entry) &&
		isIdentifier(item.release.Name) && isText(item.release.Version)
}

// validQualifiedTargets checks 1 to 64 unique targets with valid identities.
func validQualifiedTargets(claim *LegacyClaim) bool {
	if claim == nil || len(claim.Targets) == 0 || len(claim.Targets) > maxFamilyTargets {
		return false
	}
	seen := make(map[QualifiedTarget]bool, len(claim.Targets))
	for i := range claim.Targets {
		target := &claim.Targets[i]
		if !validScenarioIdentity(target.Scenario) || !validVerifierBackend(target.Backend) || seen[*target] {
			return false
		}
		seen[*target] = true
	}
	return true
}

func validScenarioIdentity(scenario ScenarioIdentity) bool {
	return isIdentifier(scenario.Identity) && isIdentifier(scenario.SourceKind) &&
		isText(scenario.Version) && isDigest(scenario.ContentDigest)
}

func validVerifierBackend(backend BackendIdentity) bool {
	return isIdentifier(backend.TargetName) && isText(backend.TargetVersion) && isIdentifier(backend.Profile) &&
		isIdentifier(backend.Provider) && isIdentifier(backend.Transport)
}

// mismatches gives the reasons that one declared target does not admit the
// run, in the fixed order.
func mismatches(declared, want *QualifiedTarget) []string {
	checks := []struct {
		differs bool
		reason  string
	}{
		{declared.Scenario.Identity != want.Scenario.Identity, "does not support scenario " + pythonRepr(want.Scenario.Identity)},
		{declared.Scenario.SourceKind != want.Scenario.SourceKind, "does not support scenario source " + pythonRepr(want.Scenario.SourceKind)},
		{declared.Scenario.Version != want.Scenario.Version, "does not support scenario version " + pythonRepr(want.Scenario.Version)},
		{declared.Scenario.ContentDigest != want.Scenario.ContentDigest, "is pinned to different scenario content than the admitted scenario"},
		{declared.Backend.TargetName != want.Backend.TargetName, "does not support backend " + pythonRepr(want.Backend.TargetName)},
		{declared.Backend.TargetVersion != want.Backend.TargetVersion, "does not support backend version " + pythonRepr(want.Backend.TargetVersion)},
		{declared.Backend.Profile != want.Backend.Profile, "does not support backend profile " + pythonRepr(want.Backend.Profile)},
		{declared.Backend.Provider != want.Backend.Provider, "does not support backend provider " + pythonRepr(want.Backend.Provider)},
		{declared.Backend.Transport != want.Backend.Transport, "does not support backend transport " + pythonRepr(want.Backend.Transport)},
	}
	var reasons []string
	for _, check := range checks {
		if check.differs {
			reasons = append(reasons, check.reason)
		}
	}
	return reasons
}

// nearestMismatch gives the first reason of the declared target with the
// fewest mismatches. The first such target wins a tie.
func nearestMismatch(pluginID string, targets []QualifiedTarget, want QualifiedTarget) string {
	nearest := mismatches(&targets[0], &want)
	for i := 1; i < len(targets); i++ {
		if reasons := mismatches(&targets[i], &want); len(reasons) < len(nearest) {
			nearest = reasons
		}
	}
	if len(nearest) == 0 {
		return fmt.Sprintf("plugin %s is not qualified for this range", pythonRepr(pluginID))
	}
	return fmt.Sprintf("plugin %s %s", pythonRepr(pluginID), nearest[0])
}

// pythonRepr gives the Python repr of a text value, as the Python release
// writes it into a diagnostic.
func pythonRepr(text string) string {
	quote := byte('\'')
	if strings.ContainsRune(text, '\'') && !strings.ContainsRune(text, '"') {
		quote = '"'
	}
	var b strings.Builder
	b.WriteByte(quote)
	for _, r := range text {
		switch {
		case r == '\\':
			b.WriteString(`\\`)
		case r == rune(quote):
			b.WriteByte('\\')
			b.WriteRune(r)
		case r == '\n':
			b.WriteString(`\n`)
		case r == '\r':
			b.WriteString(`\r`)
		case r == '\t':
			b.WriteString(`\t`)
		case r < 0x20 || r == 0x7f:
			fmt.Fprintf(&b, `\x%02x`, r)
		case !unicode.IsPrint(r) && r <= 0xff:
			fmt.Fprintf(&b, `\x%02x`, r)
		case !unicode.IsPrint(r) && r <= 0xffff:
			fmt.Fprintf(&b, `\u%04x`, r)
		case !unicode.IsPrint(r):
			fmt.Fprintf(&b, `\U%08x`, r)
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte(quote)
	return b.String()
}
