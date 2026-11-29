package projectenv

import (
	"errors"
	"strings"
	"testing"

	"github.com/OpenRAE/lilrae/internal/config"
)

func processSource(name string) config.CredentialSource {
	return config.CredentialSource{Kind: config.SourceProcessEnvironment, Variable: name}
}

func projectSource(name string) config.CredentialSource {
	return config.CredentialSource{Kind: config.SourceProjectEnvFile, Variable: name}
}

func grant(pack, consumer, variable string, source config.CredentialSource) config.EnvironmentGrant {
	return config.EnvironmentGrant{Pack: pack, Consumer: consumer, Variable: variable, Source: source}
}

func TestBindOriginsAndConsumerScope(t *testing.T) {
	t.Parallel()
	root, dir := project(t)
	const input = "REF=${INPUT:-absent}:${OTHER:-absent}\nOTHER\nORIGINAL=alias-value\n"
	writeInput(t, root, input)
	seen := map[string]int{}
	reader := newResolver(dir, func(name string) (string, bool) {
		seen[name]++
		return "process", true
	})
	target := Target{Pack: "pack", ContentIdentity: "content-v1", Consumer: "first"}
	other := Target{Pack: "pack", ContentIdentity: "content-v1", Consumer: "second"}
	ref := OutputRef{Producer: "artifact", Output: "output"}
	alias := projectSource("ORIGINAL")
	request := Request{
		Target: target,
		Variables: []Variable{
			{Name: "LITERAL", Authored: Literal("$OTHER")},
			{Name: "EMPTY"},
			{Name: "GENERATED", Generated: &ref},
			{Name: "GRANTED", External: true},
			{Name: "ALIAS", External: true},
			{Name: "FIXED", External: true},
			{Name: "PROCESS", External: true},
		},
		Grants: []config.EnvironmentGrant{
			grant("pack", "first", "GRANTED", projectSource("REF")),
			grant("pack", "first", "PROCESS", processSource("INPUT")),
			grant("pack", "second", "GRANTED", processSource("OTHER")),
			grant("wrong-pack", "first", "GRANTED", processSource("WRONG")),
		},
		Interpolation: []ProcessInput{{Target: target, Source: processSource("INPUT")}, {Target: other, Source: processSource("OTHER")}},
		Adapter: Adapter{
			ContentIdentity: "content-v1",
			Values:          []AdapterValue{{Name: "FIXTURE", Literal: Literal("fixture")}, {Name: "RENAMED", Alias: &alias}},
			Grants: []config.EnvironmentGrant{
				grant("pack", "first", "ALIAS", projectSource("RENAMED")),
				grant("pack", "first", "FIXED", projectSource("FIXTURE")),
				grant("pack", "first", "GRANTED", projectSource("FIXTURE")),
			},
		},
		Outputs: []Output{{Ref: ref, Consumer: "first", Value: Fixture("output")}, {Ref: ref, Consumer: "second", Value: Literal("foreign")}},
	}
	got, err := reader.Bind(request)
	want := []Binding{
		{Name: "LITERAL", Origin: Authored, Value: Literal("$OTHER")},
		{Name: "EMPTY", Origin: Authored},
		{Name: "GENERATED", Origin: Generated, Value: Fixture("output")},
		{Name: "GRANTED", Origin: Granted, Value: Literal("process:absent")},
		{Name: "ALIAS", Origin: AdapterSupplied, Value: Literal("alias-value")},
		{Name: "FIXED", Origin: AdapterSupplied, Value: Fixture("fixture")},
		{Name: "PROCESS", Origin: Granted, Value: Literal("process")},
	}
	if err != nil || len(got) != len(want) {
		t.Fatal("expected all requested bindings")
	}
	for i, b := range got {
		if b != want[i] {
			t.Errorf("binding at index %d differs", i)
		}
	}
	if got[4].Value.IsFixture() || !got[5].Value.IsFixture() {
		t.Fatal("adapter alias and fixture lost their distinct classifications")
	}
	if len(seen) != 1 || seen["INPUT"] != 1 {
		t.Fatal("a process input was read more than once or without authority")
	}
	checkProject(t, root, input)
}

func TestBindRefusesInvalidOrUnavailableSelections(t *testing.T) {
	t.Parallel()
	root, dir := project(t)
	const input = "FIXTURE=fixture\nEMPTY=\n"
	writeInput(t, root, input)
	target := Target{Pack: "pack", ContentIdentity: "content", Consumer: "consumer"}
	validAdapter := Adapter{ContentIdentity: "content", Values: []AdapterValue{{Name: "FIXTURE", Literal: Literal("fixture")}}, Grants: []config.EnvironmentGrant{grant("pack", "consumer", "NEED", projectSource("FIXTURE"))}}
	ref := OutputRef{Producer: "producer", Output: "output"}
	for _, tc := range []struct {
		name   string
		change func(*Request)
		want   error
	}{
		{"unavailable-grant-beats-adapter", func(r *Request) {
			r.Grants = []config.EnvironmentGrant{grant("pack", "consumer", "NEED", processSource("MISSING"))}
		}, ErrUnavailable},
		{"empty-grant-beats-adapter", func(r *Request) {
			r.Grants = []config.EnvironmentGrant{grant("pack", "consumer", "NEED", projectSource("EMPTY"))}
		}, ErrUnavailable},
		{"wrong-adapter-identity", func(r *Request) { r.Adapter.ContentIdentity = "different" }, ErrUnavailable},
		{"unlisted-adapter-key", func(r *Request) { r.Adapter.Values = nil }, ErrUnavailable},
		{"no-admitted-pack", func(r *Request) { r.Target.Pack = "" }, ErrUnavailable},
		{"wrong-producer", func(r *Request) {
			r.Variables[1] = Variable{Name: "NEED", Generated: &ref}
			r.Outputs = []Output{{Ref: OutputRef{Producer: "other", Output: "output"}, Consumer: "consumer"}}
		}, ErrUnavailable},
		{"wrong-consumer", func(r *Request) {
			r.Variables[1] = Variable{Name: "NEED", Generated: &ref}
			r.Outputs = []Output{{Ref: ref, Consumer: "other"}}
		}, ErrUnavailable},
		{"required-authored-value", func(r *Request) { r.Variables[1] = Variable{Name: "NEED", Policy: Policy{Required: true}} }, ErrUnavailable},
		{"missing-name", func(r *Request) { r.Variables[1].Name = "" }, ErrInvalidSelection},
		{"conflicting-origins", func(r *Request) { r.Variables[1].Generated = &ref }, ErrInvalidSelection},
		{"authored-external-value", func(r *Request) { r.Variables[1].Authored = Literal("unexpected") }, ErrInvalidSelection},
		{"authored-generated-value", func(r *Request) {
			r.Variables[1] = Variable{Name: "NEED", Generated: &ref, Authored: Literal("unexpected")}
		}, ErrInvalidSelection},
		{"placeholder-policy", func(r *Request) {
			r.Variables[1] = Variable{Name: "NEED", Authored: Literal("prefix-change_me"), Policy: Policy{RejectPlaceholder: true}}
		}, ErrInvalidValue},
		{"duplicate-grant", func(r *Request) {
			g := grant("pack", "consumer", "NEED", projectSource("FIXTURE"))
			r.Grants = []config.EnvironmentGrant{g, g}
		}, ErrInvalidSelection},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			r := Request{Target: target, Variables: []Variable{{Name: "PREVIOUS", Authored: Literal("previous")}, {Name: "NEED", External: true}}, Adapter: validAdapter}
			tc.change(&r)
			got, err := newResolver(dir, nil).Bind(r)
			if !errors.Is(err, tc.want) || got != nil {
				t.Fatalf("got bindings or error category different from %v", tc.want)
			}
			bindingErr, ok := errors.AsType[BindingError](err)
			if !ok || bindingErr.Index != 1 || err.Error() != "environment declaration index 1: "+tc.want.Error() {
				t.Fatal("failure did not identify the declaration with a safe diagnostic")
			}
			checkProject(t, root, input)
		})
	}
}

func TestResolveAppliesConsumerValuePolicy(t *testing.T) {
	t.Parallel()
	for _, marker := range []string{"change_me", "changeme", "pleasereplaceme", "replace_me", "replaceme"} {
		lookup := newResolver(nil, func(string) (string, bool) { return "prefix-" + marker, true })
		if _, err := lookup.Resolve(processSource("VALUE"), Policy{RejectPlaceholder: true}); !errors.Is(err, ErrInvalidValue) {
			t.Error("expected placeholder refusal")
		}
		if _, err := lookup.Resolve(processSource("VALUE"), Policy{}); err != nil {
			t.Error("unexpected placeholder refusal for a consumer without that policy")
		}
	}
	for _, value := range []string{"bad\x00", "bad\xff"} {
		lookup := newResolver(nil, func(string) (string, bool) { return value, true })
		if _, err := lookup.Resolve(processSource("VALUE"), Policy{}); !errors.Is(err, ErrInvalidValue) || strings.Contains(err.Error(), value) {
			t.Error("expected a safe invalid-value error")
		}
	}
}
