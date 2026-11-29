package projectenv

import (
	"errors"
	"fmt"
	"io"
	"strings"
	"unicode/utf8"
)

// ErrInvalidValue reports an unrepresentable or forbidden placeholder value.
var ErrInvalidValue = errors.New("invalid project environment value")

const redacted = "[redacted]"

// Value is a literal environment value. Default formatting and JSON encoding
// redact its contents. Only its authorized consumer calls Reveal.
type Value struct {
	raw     string
	fixture bool
}

// Literal holds a value without interpreting it as dotenv syntax.
func Literal(raw string) Value { return Value{raw: raw} }

// Fixture holds a value that the admitted plan classifies as designed target data.
func Fixture(raw string) Value { return Value{raw: raw, fixture: true} }

// IsFixture reports whether the value came from designed target data.
func (v Value) IsFixture() bool { return v.fixture }

// Reveal returns the value for delivery to an authorized consumer.
func (v Value) Reveal() string { return v.raw }

// Format redacts the value for all fmt verbs.
func (Value) Format(state fmt.State, _ rune) {
	io.WriteString(state, redacted) //nolint:errcheck,gosec // G104: fmt's State writes to an internal buffer and cannot fail.
}

// MarshalJSON returns only the redaction marker.
func (Value) MarshalJSON() ([]byte, error) {
	return []byte(`"` + redacted + `"`), nil
}

// Policy holds the value rules declared by a consumer.
type Policy struct {
	Required          bool
	RejectPlaceholder bool
}

func (p Policy) check(value Value) error {
	if value.raw == "" && p.Required {
		return ErrUnavailable
	}
	if !utf8.ValidString(value.raw) || strings.ContainsRune(value.raw, 0) {
		return ErrInvalidValue
	}
	if p.RejectPlaceholder && isPlaceholder(value.raw) {
		return ErrInvalidValue
	}
	return nil
}

func checkValue(value Value, policy Policy) (Value, error) {
	if err := policy.check(value); err != nil {
		return Value{}, err
	}
	return value, nil
}

func isPlaceholder(value string) bool {
	upper := strings.ToUpper(value)
	for _, marker := range [...]string{"CHANGE_ME", "CHANGEME", "PLEASEREPLACEME", "REPLACE_ME", "REPLACEME"} {
		if strings.Contains(upper, marker) {
			return true
		}
	}
	return false
}
