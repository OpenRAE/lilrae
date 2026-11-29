package projectenv

import (
	"fmt"
	"strconv"

	"github.com/OpenRAE/lilrae/internal/config"
)

// Origin records how a binding was selected, without recording its value.
type Origin string

// Origins of a declared environment binding.
const (
	Authored        Origin = "authored"
	Generated       Origin = "generated"
	Granted         Origin = "granted"
	AdapterSupplied Origin = "adapter-supplied"
)

// Binding holds one selected value for the declared consumer.
type Binding struct {
	Name   string `json:"name"`
	Origin Origin `json:"origin"`
	Value  Value  `json:"value"`
}

// Target names the admitted pack and consumer. ContentIdentity carries the
// admitted pack's full identity. A project-tree target has no pack identity.
type Target struct {
	Pack            string
	ContentIdentity string
	Consumer        string
}

// OutputRef identifies an admitted generated artifact and its named output.
type OutputRef struct {
	Producer string
	Output   string
}

// Output holds the value of an admitted generated output for one consumer.
type Output struct {
	Ref      OutputRef
	Consumer string
	Value    Value
}

// Variable is one normalized declaration for the admitted consumer.
// Generated and External are mutually exclusive and exclude an authored value.
type Variable struct {
	Name      string
	Authored  Value
	Generated *OutputRef
	External  bool
	Policy    Policy
}

// AdapterValue names an admitted literal fixture or an alias of a project key.
type AdapterValue struct {
	Name    string
	Literal Value
	Alias   *config.CredentialSource
}

// Adapter holds the admitted adapter's in-memory fixture and alias declarations.
// Its grants select declarations by their former project-environment key names.
type Adapter struct {
	ContentIdentity string
	Values          []AdapterValue
	Grants          []config.EnvironmentGrant
}

// ProcessInput authorizes a named input for interpolation by one exact target.
// Direct source grants alone do not grant interpolation authority.
type ProcessInput struct {
	Target Target
	Source config.CredentialSource
}

// Request carries selections from the admitted plan and operator policy.
type Request struct {
	Target        Target
	Variables     []Variable
	Grants        []config.EnvironmentGrant
	Adapter       Adapter
	Outputs       []Output
	Interpolation []ProcessInput
}

// BindingError identifies the zero-based declaration index of a refused batch.
// It contains a safe category and no input text.
type BindingError struct {
	Index int
	cause error
}

// Error reports the index and refusal category.
func (e BindingError) Error() string {
	return "environment declaration index " + strconv.Itoa(e.Index) + ": " + fmt.Sprint(e.cause)
}

// Unwrap returns the refusal category.
func (e BindingError) Unwrap() error { return e.cause }

// Bind validates and resolves all declarations in order. A refusal supplies
// no partial binding list and changes no project or process state.
func (r Resolver) Bind(request Request) ([]Binding, error) {
	if request.Target.Consumer == "" {
		return nil, ErrInvalidSelection
	}
	b := binder{resolver: r, request: request}
	b.resolver.process = snapshotLookup(r.lookup)
	bindings := make([]Binding, 0, len(request.Variables))
	seen := make(map[string]bool, len(request.Variables))
	for index, variable := range request.Variables {
		if seen[variable.Name] {
			return nil, BindingError{Index: index, cause: ErrInvalidSelection}
		}
		seen[variable.Name] = true
		binding, err := b.bindOne(variable)
		if err != nil {
			return nil, BindingError{Index: index, cause: err}
		}
		bindings = append(bindings, binding)
	}
	return bindings, nil
}

type binder struct {
	resolver Resolver
	request  Request
	project  map[string]Value
}

func (b *binder) bindOne(variable Variable) (Binding, error) {
	if !variable.valid() {
		return Binding{}, ErrInvalidSelection
	}
	binding := Binding{Name: variable.Name, Origin: Authored, Value: variable.Authored}
	var err error
	if variable.External {
		variable.Policy.Required = true
		binding.Origin, binding.Value, err = b.external(variable.Name)
	} else if variable.Generated != nil {
		binding.Origin = Generated
		binding.Value, err = b.generated(*variable.Generated)
	}
	if err != nil {
		return Binding{}, err
	}
	if err := variable.Policy.check(binding.Value); err != nil {
		return Binding{}, err
	}
	return binding, nil
}

func (v Variable) valid() bool {
	if v.Name == "" || (v.External && v.Generated != nil) {
		return false
	}
	return v.Authored.raw == "" || (!v.External && v.Generated == nil)
}

func (b *binder) generated(ref OutputRef) (Value, error) {
	if ref.Producer == "" || ref.Output == "" {
		return Value{}, ErrInvalidSelection
	}
	var selected *Output
	for i := range b.request.Outputs {
		output := &b.request.Outputs[i]
		if output.Consumer != b.request.Target.Consumer || output.Ref != ref {
			continue
		}
		if selected != nil {
			return Value{}, ErrInvalidSelection
		}
		selected = output
	}
	if selected == nil {
		return Value{}, ErrUnavailable
	}
	return selected.Value, nil
}

func (b *binder) external(name string) (Origin, Value, error) {
	target := b.request.Target
	source, ok, err := selectGrant(b.request.Grants, target, name)
	if err != nil {
		return "", Value{}, err
	}
	if ok {
		value, sourceErr := b.sourceValue(source)
		return Granted, value, sourceErr
	}
	adapter := b.request.Adapter
	if target.ContentIdentity == "" || target.ContentIdentity != adapter.ContentIdentity {
		return "", Value{}, ErrUnavailable
	}
	source, ok, err = selectGrant(adapter.Grants, target, name)
	if err != nil {
		return "", Value{}, err
	}
	if !ok || source.Kind != config.SourceProjectEnvFile {
		return "", Value{}, ErrUnavailable
	}
	value, sourceErr := b.adapterValue(source.Variable)
	return AdapterSupplied, value, sourceErr
}

func (b *binder) adapterValue(name string) (Value, error) {
	var selected *AdapterValue
	for i := range b.request.Adapter.Values {
		value := &b.request.Adapter.Values[i]
		if value.Name != name {
			continue
		}
		if selected != nil {
			return Value{}, ErrInvalidSelection
		}
		selected = value
	}
	if selected == nil {
		return Value{}, ErrUnavailable
	}
	if selected.Alias == nil {
		return Fixture(selected.Literal.raw), nil
	}
	if selected.Literal.raw != "" || selected.Alias.Kind != config.SourceProjectEnvFile {
		return Value{}, ErrInvalidSelection
	}
	return b.sourceValue(*selected.Alias)
}

func selectGrant(grants []config.EnvironmentGrant, target Target, name string) (config.CredentialSource, bool, error) {
	if target.Pack == "" || target.ContentIdentity == "" {
		return config.CredentialSource{}, false, nil
	}
	var selected *config.EnvironmentGrant
	for i := range grants {
		grant := &grants[i]
		if grant.Pack != target.Pack || grant.Consumer != target.Consumer || grant.Variable != name {
			continue
		}
		if selected != nil {
			return config.CredentialSource{}, false, ErrInvalidSelection
		}
		selected = grant
	}
	if selected == nil {
		return config.CredentialSource{}, false, nil
	}
	return selected.Source, true, nil
}

func (b *binder) sourceValue(source config.CredentialSource) (Value, error) {
	if source.Variable == "" {
		return Value{}, ErrInvalidSelection
	}
	switch source.Kind {
	case config.SourceProcessEnvironment:
		raw, ok := b.resolver.lookup(source.Variable)
		if !ok {
			return Value{}, ErrUnavailable
		}
		return Literal(raw), nil
	case config.SourceProjectEnvFile:
		return b.projectValue(source.Variable)
	default:
		return Value{}, ErrInvalidSelection
	}
}

func (b *binder) projectValue(name string) (Value, error) {
	if b.project == nil {
		var inputs []config.CredentialSource
		for _, input := range b.request.Interpolation {
			if input.Target == b.request.Target {
				inputs = append(inputs, input.Source)
			}
		}
		values, err := b.resolver.Read(inputs)
		if err != nil {
			return Value{}, err
		}
		b.project = values
	}
	value, ok := b.project[name]
	if !ok {
		return Value{}, ErrUnavailable
	}
	return value, nil
}

func snapshotLookup(lookup Lookup) Lookup {
	type result struct {
		value   string
		present bool
	}
	seen := make(map[string]result)
	return func(name string) (string, bool) {
		cached, ok := seen[name]
		if !ok {
			cached.value, cached.present = lookup(name)
			seen[name] = cached
		}
		return cached.value, cached.present
	}
}
