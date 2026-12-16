package adapter

import (
	"regexp"
	"strings"

	"golang.org/x/mod/semver"
)

// Release identifies one compiled adapter release. The composition root
// supplies the name and the version from build-owned metadata.
type Release struct {
	Name    string
	Version string
}

// Requirement constrains one release by name. Minimum is an inclusive lower
// bound and Below is an exclusive upper bound. An empty bound does not apply.
// Versions use semantic versioning without the leading "v".
type Requirement struct {
	Name    string
	Minimum string
	Below   string
}

// ReleaseSet holds the installed versions of the release-set members and the
// host requirements on them. The composition root supplies both: the LilRAE
// version from the release build, and the RAES and env-packs versions from
// the Go build information.
type ReleaseSet struct {
	// Installed maps a release name to its installed version.
	Installed map[string]string
	// HostRequires holds the requirements of the LilRAE host release.
	HostRequires []Requirement
}

// isReleaseSetMember reports whether a normalized name is one of the releases
// that one family trial requires to be consistent.
func isReleaseSetMember(name string) bool {
	switch name {
	case "lilrae", "raes", "raes-env-packs":
		return true
	default:
		return false
	}
}

var nameSeparators = regexp.MustCompile(`[-_.]+`)

// normalizedName gives the normalized form of a release name: lower case,
// with each run of "-", "_", and "." replaced by one "-".
func normalizedName(name string) string {
	return nameSeparators.ReplaceAllString(strings.ToLower(name), "-")
}

// checkReleaseSet refuses an installed release that a host or adapter
// requirement excludes. A requirement on another name does not apply.
func (s ReleaseSet) checkReleaseSet(adapterRequires []Requirement) error {
	installed := make(map[string]string, len(s.Installed))
	for name, version := range s.Installed {
		installed[normalizedName(name)] = version
	}
	for _, requirement := range append(append([]Requirement(nil), s.HostRequires...), adapterRequires...) {
		if requirement.Name == "" {
			return ErrFamilyPackageVersionsInconsistent
		}
		name := normalizedName(requirement.Name)
		if !isReleaseSetMember(name) {
			continue
		}
		version, found := installed[name]
		if !found || !requirement.includes(version) {
			return ErrFamilyPackageVersionsInconsistent
		}
	}
	return nil
}

// includes reports whether the requirement includes version. Prerelease
// versions take part. An exclusive bound also excludes the prereleases of
// its own release, unless the bound is itself a prerelease.
func (r Requirement) includes(version string) bool {
	installed := "v" + version
	if !semver.IsValid(installed) {
		return false
	}
	if r.Minimum != "" {
		minimum := "v" + r.Minimum
		if !semver.IsValid(minimum) || semver.Compare(installed, minimum) < 0 {
			return false
		}
	}
	if r.Below == "" {
		return true
	}
	below := "v" + r.Below
	if !semver.IsValid(below) || semver.Compare(installed, below) >= 0 {
		return false
	}
	release := strings.TrimSuffix(semver.Canonical(installed), semver.Prerelease(installed))
	return semver.Prerelease(installed) == "" || semver.Prerelease(below) != "" ||
		semver.Compare(release, below) != 0
}
