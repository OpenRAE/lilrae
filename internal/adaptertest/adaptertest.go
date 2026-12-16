// Package adaptertest gives typed fake scenario adapter providers for tests.
// Each fake counts its calls and returns the values that the test sets. The
// fakes are safe for concurrent use when the test does not change the set
// values during the calls.
package adaptertest

import (
	"context"
	"sync/atomic"

	"github.com/OpenRAE/lilrae/adapter"
)

// Calls counts the calls of one fake member.
type Calls struct {
	n atomic.Int64
}

// Count returns the number of calls.
func (c *Calls) Count() int { return int(c.n.Load()) }

func (c *Calls) add() { c.n.Add(1) }

// Serving is a fake serving provider.
type Serving struct {
	Calls

	Result adapter.ServingResult
	Err    error
}

// Resolve counts the call and returns the set result.
func (f *Serving) Resolve(context.Context, adapter.ServingContext) (adapter.ServingResult, error) {
	f.add()
	return f.Result, f.Err
}

// RuntimeParameters is a fake runtime parameter provider.
type RuntimeParameters struct {
	Calls

	Result map[string]any
	Err    error
}

// Resolve counts the call and returns the set result.
func (f *RuntimeParameters) Resolve(context.Context, adapter.Bundle) (map[string]any, error) {
	f.add()
	return f.Result, f.Err
}

// Startup is a fake startup provider without optional members.
type Startup struct {
	Calls

	Plan adapter.StartupPlan
	Err  error
}

// Resolve counts the call and returns the set plan.
func (f *Startup) Resolve(context.Context, adapter.Bundle) (adapter.StartupPlan, error) {
	f.add()
	return f.Plan, f.Err
}

// ResettableStartup is a fake startup provider with the reset member.
type ResettableStartup struct {
	Startup

	ResetCalls Calls
	ResetErr   error
}

// Reset counts the call and returns the set error.
func (f *ResettableStartup) Reset(context.Context, *adapter.HookContext) error {
	f.ResetCalls.add()
	return f.ResetErr
}

// Capture is a fake capture provider without optional members.
type Capture struct {
	Calls

	Result adapter.CaptureContribution
	Err    error
}

// Resolve counts the call and returns the set contribution.
func (f *Capture) Resolve(context.Context, adapter.CaptureContext) (adapter.CaptureContribution, error) {
	f.add()
	return f.Result, f.Err
}

// ResumableCapture is a fake capture provider with the resume member.
type ResumableCapture struct {
	Capture

	ResumeCalls Calls
	ResumeErr   error
}

// ResumeCapture counts the call and returns the set contribution.
func (f *ResumableCapture) ResumeCapture(context.Context, adapter.CaptureResumeContext) (adapter.CaptureContribution, error) {
	f.ResumeCalls.add()
	return f.Result, f.ResumeErr
}

// Verifier is a fake verifier.
type Verifier struct {
	Calls

	Report adapter.VerificationReport
	Err    error
}

// Run counts the call and returns the set report.
func (f *Verifier) Run(context.Context, *adapter.VerificationContext) (adapter.VerificationReport, error) {
	f.add()
	return f.Report, f.Err
}

// Desktop is a fake participant desktop provider.
type Desktop struct {
	Calls

	Spec adapter.DesktopSpec
	Err  error
}

// Resolve counts the call and returns the set specification.
func (f *Desktop) Resolve(context.Context, adapter.Bundle) (adapter.DesktopSpec, error) {
	f.add()
	return f.Spec, f.Err
}

// Smoke is a fake MCP smoke provider.
type Smoke struct {
	Calls

	Operations []adapter.SmokeOperation
	Err        error
}

// Resolve counts the call and returns the set operations.
func (f *Smoke) Resolve(context.Context, *adapter.SmokeContext) ([]adapter.SmokeOperation, error) {
	f.add()
	return f.Operations, f.Err
}

// Payload is a fake evidence payload validator.
type Payload struct {
	Calls

	Err error
}

// Validate counts the call and returns the set error.
func (f *Payload) Validate(context.Context, any) error {
	f.add()
	return f.Err
}
