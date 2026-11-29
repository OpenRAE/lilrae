// Package projectenv reads the selected project's environment and resolves
// explicitly authorized values in memory.
package projectenv

import (
	"bytes"
	"errors"
	"io"
	"unicode/utf8"

	"github.com/compose-spec/compose-go/v2/dotenv"

	"github.com/OpenRAE/lilrae/internal/config"
	"github.com/OpenRAE/lilrae/internal/securefile"
)

const (
	fileName    = ".env"
	maxFileSize = 1 << 20
)

var (
	// ErrUnavailable reports an absent or unreadable source or a required value that is empty.
	ErrUnavailable = errors.New("project environment source unavailable")
	// ErrInvalidDotenv reports invalid dotenv input without containing any input text.
	ErrInvalidDotenv = errors.New("invalid project environment file")
	// ErrInvalidSelection reports an invalid or ambiguous binding request.
	ErrInvalidSelection = errors.New("invalid environment source selection")
)

// Lookup reads one named process variable and reports whether it is present.
type Lookup func(name string) (value string, present bool)

// Resolver reads values for one caller-selected project.
type Resolver struct {
	root    *securefile.Dir
	process Lookup
	parser  Parser
}

// Resolver uses the caller's retained project handle and explicit lookup.
// A nil handle permits only process sources. A nil lookup has no process values.
func (p Parser) Resolver(root *securefile.Dir, process Lookup) Resolver {
	return Resolver{root: root, process: process, parser: p}
}

// Read parses the selected .env. The trusted caller supplies the validated
// process locators authorized for interpolation in this read.
func (r Resolver) Read(interpolation []config.CredentialSource) (map[string]Value, error) {
	if r.root == nil {
		return nil, ErrUnavailable
	}
	if !r.parser.ready {
		return nil, ErrInvalidSelection
	}
	file, err := r.root.Open(fileName)
	if err != nil {
		return nil, ErrUnavailable
	}
	data, readErr := io.ReadAll(io.LimitReader(file, maxFileSize+1))
	if errors.Join(readErr, file.Close()) != nil {
		return nil, ErrUnavailable
	}
	if len(data) > maxFileSize || !utf8.Valid(data) {
		return nil, ErrInvalidDotenv
	}
	return r.parse(data, interpolation)
}

func (r Resolver) parse(data []byte, interpolation []config.CredentialSource) (map[string]Value, error) {
	explicit := make(map[string]string, len(interpolation))
	for _, input := range interpolation {
		if input.Kind != config.SourceProcessEnvironment || input.Variable == "" {
			return nil, ErrInvalidSelection
		}
		if raw, ok := r.lookup(input.Variable); ok {
			if err := (Policy{}).check(Literal(raw)); err != nil {
				return nil, err
			}
			explicit[input.Variable] = raw
		}
	}
	parsed, err := dotenv.ParseWithLookup(bytes.NewReader(data), func(name string) (string, bool) {
		value, ok := explicit[name]
		return value, ok
	})
	if err != nil {
		// The parser can include input bytes in errors and return partial values.
		return nil, ErrInvalidDotenv
	}
	values := make(map[string]Value, len(parsed))
	for name, raw := range parsed {
		values[name] = Literal(raw)
	}
	return values, nil
}

func (r Resolver) lookup(name string) (string, bool) {
	if r.process == nil {
		return "", false
	}
	return r.process(name)
}

// Resolve reads one validated descriptor. A project descriptor does not grant
// process lookup, and an external credential must be nonempty.
func (r Resolver) Resolve(source config.CredentialSource, policy Policy) (Value, error) {
	b := binder{resolver: r}
	value, err := b.sourceValue(source)
	if err != nil {
		return Value{}, err
	}
	policy.Required = true
	return checkValue(value, policy)
}
