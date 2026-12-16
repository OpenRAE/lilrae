package adapter

import "context"

// ServingContext is the input of a serving interaction provider. It holds the
// pack, the backend, and the sorted admitted component addresses only.
type ServingContext struct {
	Pack               PackIdentity
	Backend            BackendIdentity
	ComponentAddresses []string
}

// GroupMembership gives the operator groups of one admitted component address.
type GroupMembership struct {
	ComponentAddress string
	Groups           []string
}

// ServingResult maps each admitted component address to its operator groups.
// The caller requires one membership for each address of the context.
type ServingResult struct {
	Memberships []GroupMembership
}

// ServingProvider resolves the operator group membership of a pack on a backend.
type ServingProvider interface {
	Resolve(ctx context.Context, input ServingContext) (ServingResult, error)
}

// Bundle is the view of an admitted scenario bundle that the runtime
// parameter, startup, and participant desktop providers receive. Pack is nil
// for a project tree. Trial is nil outside a family trial.
type Bundle struct {
	Pack  *PackIdentity
	Trial *Trial
}

// RuntimeParameterProvider resolves the runtime parameters of a pack before
// the plan is sealed. A nil map omits the parameters. The values are per-run
// secrets: the caller keeps them out of logs and errors.
type RuntimeParameterProvider interface {
	Resolve(ctx context.Context, bundle Bundle) (map[string]any, error)
}

// DesktopConsole names one console service of a node for the participant desktop.
type DesktopConsole struct {
	Label   string
	Node    string
	Service string
}

// DesktopCredential refers to one declared account credential. It holds no
// secret value.
type DesktopCredential struct {
	Label        string
	Account      string
	CredentialID string
}

// DesktopSpec declares the participant desktop of a pack. Guide is a relative
// asset path, or empty when the pack has no guide. Each host name is a node name.
type DesktopSpec struct {
	Consoles    []DesktopConsole
	Credentials []DesktopCredential
	Guide       string
	Hostnames   []string
}

// DesktopProvider resolves the participant desktop declaration of a pack.
type DesktopProvider interface {
	Resolve(ctx context.Context, bundle Bundle) (DesktopSpec, error)
}

// PayloadValidator validates the decoded JSON value of one retained evidence
// payload. An error makes the payload invalid.
type PayloadValidator interface {
	Validate(ctx context.Context, payload any) error
}

// PayloadValidator selects the payload validator of one collector
// registration ID. No exact entry gives a false result: the payload is not
// validated. A non-nil captureRelease is the capture release that the family
// archive records, and it keeps only the entries of that release. Then
// exactly one entry with a validator must remain, else
// ErrPayloadValidatorNotUnique: the payload is invalid.
func (r *Registry) PayloadValidator(registrationID string, captureRelease *Release) (Selection[PayloadValidator], bool, error) {
	var matches []payloadCandidate
	found := false
	for _, item := range r.payloads {
		if item.registration.Entry != registrationID {
			continue
		}
		found = true
		if captureRelease == nil || item.release == *captureRelease {
			matches = append(matches, item)
		}
	}
	if !found {
		return Selection[PayloadValidator]{}, false, nil
	}
	if len(matches) != 1 || matches[0].registration.Validator == nil {
		return Selection[PayloadValidator]{}, false, ErrPayloadValidatorNotUnique
	}
	item := matches[0]
	return Selection[PayloadValidator]{Provider: item.registration.Validator, Identity: ProviderIdentity{
		Group: GroupEvidencePayload, EntryPoint: registrationID,
		Distribution: item.release.Name, DistributionVersion: item.release.Version,
	}}, true, nil
}
