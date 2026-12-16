// Package adapter is the public scenario adapter API of LilRAE.
//
// It defines one provider interface and its callback values for each of the
// eight capabilities, the provider registry, legacy and family provider
// selection, the release-set check, and the admitted family trial.
//
// The cmd/lilrae composition root builds one Registry from explicit compiled
// Distribution values. No package state and no init registration exist.
// Installed providers are trusted code without a sandbox. The callers limit
// the values and the operations that they give a provider.
//
// Selection errors are sentinel values. The text of each sentinel is the
// stable code of the Python release. A caller maps each callback error to its
// own code, so a provider cannot choose a core code.
package adapter
