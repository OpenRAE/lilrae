package adapter

import (
	"context"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"time"
)

// The refusals and failures of runtime operations. A refusal occurs before
// any backend call.
var (
	// ErrRuntimeNodeNotAdmitted refuses an operation on a node that the
	// operations do not admit.
	ErrRuntimeNodeNotAdmitted = errors.New("runtime-node-not-admitted")
	// ErrRuntimeOperationInvalid refuses an operation with an invalid command,
	// payload, time window, or timeout.
	ErrRuntimeOperationInvalid = errors.New("runtime-operation-invalid")
	// ErrRuntimeOperationFailed reports a backend failure after the operation started.
	ErrRuntimeOperationFailed = errors.New("runtime-operation-failed")
)

// RuntimeTimeoutError reports an operation that did not complete in its
// timeout, or a read that was interrupted. It holds the partial output.
type RuntimeTimeoutError struct {
	Stdout      string
	Stderr      string
	Interrupted bool
}

// Error returns the stable code of the timeout or the interruption.
func (e *RuntimeTimeoutError) Error() string {
	if e.Interrupted {
		return "runtime-operation-interrupted"
	}
	return "runtime-operation"
}

// Secret holds a secret text value. The fmt and slog forms do not show it.
type Secret string

const redacted = "[REDACTED]"

// Format writes a fixed mask for each verb.
func (Secret) Format(state fmt.State, _ rune) {
	io.WriteString(state, redacted) //nolint:errcheck,gosec // G104: fmt's State writes to an internal buffer and cannot fail.
}

// LogValue returns a fixed mask.
func (Secret) LogValue() slog.Value { return slog.StringValue(redacted) }

// MarshalJSON returns only the mask.
func (Secret) MarshalJSON() ([]byte, error) { return []byte(`"` + redacted + `"`), nil }

// Reveal returns the value for delivery to its consumer.
func (s Secret) Reveal() string { return string(s) }

// CommandResult is the result of a completed container command.
type CommandResult struct {
	ExitCode int
	Stdout   string
	Stderr   string
}

// StreamExit is the end state of a streamed command. ReturnCode is nil when
// the command has no exit status. FailedPipe reports a failed read, so the
// written output can be incomplete.
type StreamExit struct {
	ReturnCode *int
	TimedOut   bool
	FailedPipe bool
}

// LogWindow bounds a log read. Each bound is empty or an ISO 8601 time with a
// time zone.
type LogWindow struct {
	Since string
	Until string
}

// NetworkState is one network attachment of an inspected container.
type NetworkState struct {
	IPAddress string
	Aliases   []string
}

// ContainerState is the filtered projection of a container inspection. A nil
// field was absent or outside its domain. It holds no environment, mount, or
// configuration value.
type ContainerState struct {
	Status       string
	Running      *bool
	Paused       *bool
	Restarting   *bool
	OOMKilled    *bool
	Dead         *bool
	ExitCode     *int
	RestartCount *int
	Networks     map[string]NetworkState
}

// StepOutcome is the outcome of a lifecycle step.
type StepOutcome string

// The lifecycle step outcomes.
const (
	StepReady            StepOutcome = "ready"
	StepDegradedUsable   StepOutcome = "degraded_usable"
	StepDegradedUnusable StepOutcome = "degraded_unusable"
	StepFailed           StepOutcome = "failed"
)

// StepResult is the result of a core lifecycle step that a hook or an
// operation passes through.
type StepResult struct {
	Success bool
	Message string
	Error   string
	Outcome StepOutcome
}

// RuntimeOperations are the bounded container operations of admitted nodes.
// A name is an admitted node name, container name, or alias. A command has 1
// to 64 arguments. A timeout is a whole number of seconds from 1 to 300.
type RuntimeOperations interface {
	ContainerExec(ctx context.Context, name string, command []string, timeout time.Duration) (CommandResult, error)
	ContainerExecWithInput(ctx context.Context, name string, command []string, payload string, timeout time.Duration) (CommandResult, error)
	// ContainerImageDigest returns an empty digest when the image has none.
	ContainerImageDigest(ctx context.Context, name string) (string, error)
	ContainerInspect(ctx context.Context, name string) (ContainerState, error)
	ContainerLogsCapture(ctx context.Context, name string, window LogWindow, timeout time.Duration) (CommandResult, error)
	ContainerLogsStream(ctx context.Context, name string, window LogWindow, stdout, stderr io.Writer) (StreamExit, error)
	ContainerExecStream(ctx context.Context, name string, command []string, stdout, stderr io.Writer) (StreamExit, error)
	ContainerRestart(ctx context.Context, name string) (StepResult, error)
}

// ServicePort is one declared service of a realized node.
type ServicePort struct {
	Name     string
	Port     int
	Protocol string
}

// NetworkAttachment is one network of a realized node. IPv4Address and CIDR
// are empty when the plan does not fix them.
type NetworkAttachment struct {
	Network     string
	IPv4Address string
	CIDR        string
}

// NodeRealization is the view of one realized node that runtime callbacks
// receive. Runtime is the RAES-admitted runtime configuration JSON of the
// node, or nil.
type NodeRealization struct {
	Address       string
	Name          string
	ServiceName   string
	ContainerName string
	Aliases       []string
	Networks      []NetworkAttachment
	Services      []ServicePort
	OS            string
	OSVersion     string
	Runtime       jsontext.Value
}

// ConcernReading is one native observation of a runtime concern. Kind and
// Source are RAES terms. Value is the secret-safe RAES realization value.
type ConcernReading struct {
	Kind   string
	Value  jsontext.Value
	Source string
}

// RuntimeSelection reports one value-free runtime choice of a provider.
type RuntimeSelection struct {
	Node      string
	Subject   string
	Choice    string
	Reference string
}
