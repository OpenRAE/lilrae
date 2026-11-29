package projectenv

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/sirupsen/logrus"

	"github.com/OpenRAE/lilrae/internal/config"
	"github.com/OpenRAE/lilrae/internal/securefile"
)

func project(t *testing.T) (string, *securefile.Dir) {
	t.Helper()
	root := t.TempDir()
	dir, err := securefile.OpenDir(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := dir.Close(); err != nil {
			t.Error(err)
		}
	})
	return root, dir
}

func newResolver(dir *securefile.Dir, lookup Lookup) Resolver {
	return ConfigureParser(nil).Resolver(dir, lookup)
}

func writeInput(t *testing.T, root, input string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(root, ".env"), []byte(input), 0o600); err != nil {
		t.Fatal(err)
	}
}

type dotenvCase struct {
	ID     string `json:"id"`
	Input  string `json:"input"`
	Expect struct {
		Value map[string]string `json:"value"`
	} `json:"expect"`
}

func readCorpus(t *testing.T) []dotenvCase {
	t.Helper()
	var corpus struct {
		Cases []dotenvCase `json:"cases"`
	}
	data, err := os.ReadFile("../../conformance/testdata/vectors/project-dotenv.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &corpus); err != nil {
		t.Fatal(err)
	}
	if len(corpus.Cases) == 0 {
		t.Fatal("missing conformance cases")
	}
	return corpus.Cases
}

func TestComposeCompatibility(t *testing.T) {
	t.Parallel()
	differences := map[string]map[string]string{
		"comments":                  {"UNQUOTED": "value", "HASH": "value#suffix", "QUOTED": "value # suffix"},
		"escapes-and-multiline":     {"DOUBLE": "one\ntwo", "SINGLE": `one\ntwo`, "MULTI": "line one\nline two"},
		"export-and-duplicates":     {"EXPORTED": "present", "TABBED": "present", "DUP": "last"},
		"empty-and-unset":           {"EMPTY": "", "INHERIT": "selected"},
		"interpolation":             {"BASE": "local", "UNQUOTED": "local", "DOUBLE": "selected", "SINGLE": "$BASE", "LITERAL": "$BASE", "DEFAULT": "default"},
		"bom-and-colon":             {"FIRST": "one", "NEXT": "two"},
		"unterminated-quote":        nil,
		"unset-required-expression": nil,
	}
	for _, tc := range readCorpus(t) {
		t.Run(tc.ID, func(t *testing.T) {
			t.Parallel()
			root, dir := project(t)
			writeInput(t, root, tc.Input)
			lookup := newResolver(dir, func(name string) (string, bool) {
				return "selected", name == "SELECTED" || name == "INHERIT"
			})
			values, err := lookup.Read([]config.CredentialSource{processSource("SELECTED"), processSource("INHERIT")})
			want, changed := differences[tc.ID]
			if !changed {
				want = tc.Expect.Value
			}
			if want == nil {
				if !errors.Is(err, ErrInvalidDotenv) || values != nil {
					t.Fatal("malformed input did not fail with an empty result")
				}
				return
			}
			checkValues(t, values, want, err)
		})
	}
}

func checkValues(t *testing.T, got map[string]Value, want map[string]string, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
	if !maps.EqualFunc(got, want, func(v Value, s string) bool { return v.Reveal() == s }) {
		t.Fatal("effective project values differ")
	}
}

func TestUnconfiguredParserRefusesProjectFile(t *testing.T) {
	t.Parallel()
	root, dir := project(t)
	const input = "VALUE=expected\n"
	writeInput(t, root, input)
	var parser Parser
	if values, err := parser.Resolver(dir, nil).Read(nil); values != nil || !errors.Is(err, ErrInvalidSelection) {
		t.Fatal("project input accepted without diagnostic configuration")
	}
	checkProject(t, root, input)
}

func TestReadUsesOnlyExplicitProcessInputs(t *testing.T) {
	const input = "LOCAL=local\nVISIBLE=${LOCAL}\nDENIED=${APTL_AMBIENT_CANARY:-absent}\nAPTL_AMBIENT_CANARY\nEMPTY=${EXPLICIT-default}\n"
	t.Setenv("APTL_AMBIENT_CANARY", "ambient-canary")
	t.Setenv("LOCAL", "explicit")
	t.Setenv("EXPLICIT", "")
	root, dir := project(t)
	writeInput(t, root, input)
	reader := newResolver(dir, os.LookupEnv)
	values, err := reader.Read([]config.CredentialSource{processSource("LOCAL"), processSource("EXPLICIT")})
	checkValues(t, values, map[string]string{"LOCAL": "local", "VISIBLE": "explicit", "DENIED": "absent", "EMPTY": ""}, err)
	value, err := reader.Resolve(projectSource("VISIBLE"), Policy{})
	if err != nil || value.Reveal() != "local" {
		t.Fatal("project locator used process authority")
	}
	value, err = newResolver(nil, os.LookupEnv).Resolve(processSource("LOCAL"), Policy{})
	if err != nil || value.Reveal() != "explicit" {
		t.Fatal("process locator depends on the project file")
	}
	checkProject(t, root, input)
}

func TestReadFailureDoesNotModifyProjectOrExposeInput(t *testing.T) {
	t.Parallel()
	root, dir := project(t)
	reader := newResolver(dir, nil)
	if _, err := reader.Read(nil); !errors.Is(err, ErrUnavailable) {
		t.Fatal("missing project environment did not fail closed")
	}
	entries, err := os.ReadDir(root)
	if err != nil || len(entries) != 0 {
		t.Fatal("reading a missing .env changed the project")
	}
	for _, tc := range []struct {
		input string
		want  error
	}{
		{"GOOD=value\nBROKEN='synthetic-canary", ErrInvalidDotenv},
		{"BROKEN=${UNSET:?synthetic-canary}\n", ErrInvalidDotenv},
		{"BROKEN=\xff\n", ErrInvalidDotenv},
		{strings.Repeat("x", (1<<20)+1), ErrInvalidDotenv},
	} {
		writeInput(t, root, tc.input)
		values, err := reader.Read(nil)
		if !errors.Is(err, tc.want) || values != nil || strings.Contains(err.Error(), "synthetic-canary") {
			t.Fatal("bad input produced partial values or an unsafe error")
		}
		checkProject(t, root, tc.input)
	}
}

func TestResolveProtectsDependencyDiagnostics(t *testing.T) {
	var emitted bytes.Buffer
	logger := logrus.StandardLogger()
	previous := logger.Out
	logger.SetOutput(&emitted)
	t.Cleanup(func() { logger.SetOutput(previous) })
	const canary = "APTL_SYNTHETIC_DIAGNOSTIC_CANARY"
	t.Setenv(canary, "")
	root, dir := project(t)
	writeInput(t, root, "CREDENTIAL=prefixed$"+canary+"\nSELECTED=expected\n")
	value, err := newResolver(dir, os.LookupEnv).Resolve(projectSource("SELECTED"), Policy{})
	if err != nil || value.Reveal() != "expected" {
		t.Fatal("could not resolve the selected value")
	}
	if strings.Contains(emitted.String(), canary) {
		t.Fatal("dependency diagnostic exposed credential material")
	}
}

func TestReadAcceptsFileAtSizeLimit(t *testing.T) {
	t.Parallel()
	root, dir := project(t)
	const prefix = "VALUE=expected\n#"
	input := prefix + strings.Repeat("x", (1<<20)-len(prefix))
	writeInput(t, root, input)
	values, err := newResolver(dir, nil).Read(nil)
	checkValues(t, values, map[string]string{"VALUE": "expected"}, err)
}

func TestReadRejectsLinkedFile(t *testing.T) {
	t.Parallel()
	root, dir := project(t)
	outside := t.TempDir()
	writeInput(t, outside, "TOKEN=outside\n")
	if err := os.Symlink(filepath.Join(outside, ".env"), filepath.Join(root, ".env")); err != nil {
		if runtime.GOOS == "windows" {
			t.Skip("creating symlinks requires Windows development privileges")
		}
		t.Fatal(err)
	}
	if _, err := newResolver(dir, nil).Read(nil); !errors.Is(err, ErrUnavailable) {
		t.Fatal("expected linked file refusal")
	}
	checkProject(t, outside, "TOKEN=outside\n")
}

func checkProject(t *testing.T, root, input string) {
	t.Helper()
	entries, err := os.ReadDir(root)
	if err != nil || len(entries) != 1 || entries[0].Name() != ".env" {
		t.Fatal("project directory entries changed")
	}
	dir, err := securefile.OpenDir(root)
	if err != nil {
		t.Fatal(err)
	}
	data, readErr := dir.ReadFile(".env")
	err = errors.Join(readErr, dir.Close())
	if err != nil || string(data) != input {
		t.Fatal("project input was changed")
	}
}

func TestValueFormattingAndSerialization(t *testing.T) {
	t.Parallel()
	const canary = "format-canary"
	value := Literal(canary)
	binding := Binding{Name: "TOKEN", Origin: Authored, Value: value}
	formatted := fmt.Sprintf("%v %+v %#v %q %x %d", value, binding, binding, value, value, value)
	data, err := json.Marshal(binding)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(formatted, canary) || strings.Contains(string(data), canary) || value.Reveal() != canary {
		t.Fatal("credential value crossed a generic output boundary")
	}
}
