package adapter

import (
	"errors"
	"regexp"
	"unicode/utf8"

	"github.com/OpenRAE/lilrae/internal/canonical"
)

// FamilyAPIVersion is the family metadata version that family selection accepts.
const FamilyAPIVersion = "1"

// maxFamilyTargets bounds the targets of one family claim and the exact
// candidates of one family selector.
const maxFamilyTargets = 64

// maxEncodedTarget bounds the characters of an encoded family target.
const maxEncodedTarget = 4096

var (
	identifierPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)
	digestPattern     = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
)

// PackIdentity identifies one acquired scenario pack release. SetDigest is
// the digest of the pack set.
type PackIdentity struct {
	PackID      string `json:"pack_id"`
	PackVersion string `json:"pack_version"`
	SetDigest   string `json:"set_digest"`
}

// BackendIdentity identifies the backend that serves a plan. A legacy
// identity has an empty Provider. A family target and a verifier identity
// require an identifier in each field except TargetVersion.
type BackendIdentity struct {
	TargetName    string `json:"target_name"`
	TargetVersion string `json:"target_version"`
	Profile       string `json:"profile"`
	Provider      string `json:"provider"`
	Transport     string `json:"transport"`
}

// FamilyTarget qualifies one pack release, one admitted family, and one
// backend together. FamilyDigest is the canonical digest of the admitted family.
type FamilyTarget struct {
	Pack         PackIdentity    `json:"pack"`
	FamilyID     string          `json:"family_id"`
	FamilyDigest string          `json:"family_digest"`
	Backend      BackendIdentity `json:"backend"`
}

// ScenarioIdentity identifies the admitted scenario of a legacy verifier run.
type ScenarioIdentity struct {
	Identity      string `json:"identity"`
	ContentDigest string `json:"content_digest"`
	SourceKind    string `json:"source_kind"`
	Version       string `json:"version"`
}

// QualifiedTarget is one scenario and backend pair that a legacy verifier
// release qualifies as a whole.
type QualifiedTarget struct {
	Scenario ScenarioIdentity `json:"scenario"`
	Backend  BackendIdentity  `json:"backend"`
}

func isIdentifier(value string) bool { return identifierPattern.MatchString(value) }

func isDigest(value string) bool { return digestPattern.MatchString(value) }

// isText reports whether value has 1 to 256 characters.
func isText(value string) bool {
	return value != "" && utf8.ValidString(value) && utf8.RuneCountInString(value) <= 256
}

// valid reports whether each identity field of the target is in its domain.
func (t FamilyTarget) valid() bool {
	return isIdentifier(t.Pack.PackID) && isIdentifier(t.FamilyID) &&
		isIdentifier(t.Backend.TargetName) && isIdentifier(t.Backend.Profile) &&
		isText(t.Pack.PackVersion) && isText(t.Backend.TargetVersion) &&
		isDigest(t.Pack.SetDigest) && isDigest(t.FamilyDigest) &&
		isIdentifier(t.Backend.Provider) && isIdentifier(t.Backend.Transport)
}

func (p PackIdentity) document() map[string]any {
	return map[string]any{"pack_id": p.PackID, "pack_version": p.PackVersion, "set_digest": p.SetDigest}
}

func (b BackendIdentity) document() map[string]any {
	return map[string]any{
		"target_name": b.TargetName, "target_version": b.TargetVersion, "profile": b.Profile,
		"provider": b.Provider, "transport": b.Transport,
	}
}

func (t FamilyTarget) document() map[string]any {
	return map[string]any{
		"pack": t.Pack.document(), "family_id": t.FamilyID, "family_digest": t.FamilyDigest,
		"backend": t.Backend.document(),
	}
}

// EncodeFamilyTarget returns the restart receipt form of a valid target: the
// sorted compact JSON of the target and the family API version. An invalid
// target gives ErrFamilyTargetInvalid.
func EncodeFamilyTarget(target FamilyTarget) (string, error) {
	if !target.valid() {
		return "", ErrFamilyTargetInvalid
	}
	document := target.document()
	document["family_api_version"] = FamilyAPIVersion
	data, err := canonical.SortedCompactJSON(document)
	if err != nil {
		return "", errors.Join(ErrFamilyTargetInvalid, err)
	}
	return string(data), nil
}

// DecodeFamilyTarget reads a restart receipt target. The text has at most 4096
// characters and exactly the five members of the encoding. Any other input
// gives ErrFamilyTargetInvalid.
func DecodeFamilyTarget(text string) (FamilyTarget, error) {
	if !utf8.ValidString(text) || utf8.RuneCountInString(text) > maxEncodedTarget {
		return FamilyTarget{}, ErrFamilyTargetInvalid
	}
	value, err := canonical.DecodeStrict([]byte(text))
	if err != nil {
		return FamilyTarget{}, ErrFamilyTargetInvalid
	}
	document, ok := value.(map[string]any)
	if !ok || len(document) != 5 || document["family_api_version"] != FamilyAPIVersion {
		return FamilyTarget{}, ErrFamilyTargetInvalid
	}
	var target FamilyTarget
	pack, packOK := stringMembers(document["pack"], "pack_id", "pack_version", "set_digest")
	backend, backendOK := stringMembers(document["backend"], "target_name", "target_version", "profile", "provider", "transport")
	familyID, idOK := document["family_id"].(string)
	familyDigest, digestOK := document["family_digest"].(string)
	if !packOK || !backendOK || !idOK || !digestOK {
		return FamilyTarget{}, ErrFamilyTargetInvalid
	}
	target.Pack = PackIdentity{PackID: pack[0], PackVersion: pack[1], SetDigest: pack[2]}
	target.FamilyID, target.FamilyDigest = familyID, familyDigest
	target.Backend = BackendIdentity{
		TargetName: backend[0], TargetVersion: backend[1], Profile: backend[2],
		Provider: backend[3], Transport: backend[4],
	}
	if !target.valid() {
		return FamilyTarget{}, ErrFamilyTargetInvalid
	}
	return target, nil
}

// stringMembers returns the string values of an object that has exactly the
// named members.
func stringMembers(value any, names ...string) ([]string, bool) {
	object, ok := value.(map[string]any)
	if !ok || len(object) != len(names) {
		return nil, false
	}
	values := make([]string, len(names))
	for i, name := range names {
		text, isString := object[name].(string)
		if !isString {
			return nil, false
		}
		values[i] = text
	}
	return values, true
}
