package main

import (
	"bytes"
	"runtime"
	"strings"
	"testing"

	"github.com/OpenRAE/lilrae/tools/internal/gittest"
)

func TestRunRejectsInvalidArguments(t *testing.T) {
	t.Parallel()
	tests := []struct {
		args []string
		want int
	}{
		{args: []string{"-h"}, want: 0},
		{args: nil, want: 2},
		{args: []string{"-unknown"}, want: 2},
		{args: []string{"-base", "HEAD", "-issue", "-1"}, want: 2},
		{args: []string{"-base", "HEAD", "extra"}, want: 2},
		{args: []string{"-base", "HEAD", "-platforms", "linux/amd64,"}, want: 2},
	}
	for _, tc := range tests {
		var stdout, stderr bytes.Buffer
		if got := run(t.Context(), tc.args, &stdout, &stderr); got != tc.want {
			t.Errorf("run(%q) = %d, want %d; stderr:\n%s", tc.args, got, tc.want, stderr.String())
		}
	}
}

func TestRunPrintsTheReport(t *testing.T) {
	t.Parallel()
	r := gittest.New(t)
	base := r.Commit(map[string]string{
		"go.mod":       "module example.com/fixture\n\ngo 1.27.0\n",
		"calc/calc.go": "// Package calc is a fixture.\npackage calc\n\n// Value returns a number.\nfunc Value() int { return 1 }\n",
	})
	r.Commit(map[string]string{
		"calc/calc.go": "// Package calc is a fixture.\npackage calc\n\n// Value returns a number.\nfunc Value() int { return 2 }\n",
		"calc/calc_test.go": "package calc\n\nimport \"testing\"\n\n// regression: #7\nfunc TestValue(t *testing.T) {\n" +
			"\tif Value() != 2 {\n\t\tt.Fatal(\"Value() != 2\")\n\t}\n}\n\n// regression: 7\nfunc TestMalformed(t *testing.T) {}\n",
	})
	tests := []struct {
		name string
		args []string
		code int
		want []string
	}{
		{
			name: "issue",
			args: []string{"-repo", r.Dir, "-base", base, "-issue", "7", "-bug"},
			code: 1,
			want: []string{
				"regressioncheck: base " + base + ", head ",
				"regressioncheck: issue #7, bug label true, 1 test(s) replayed\n  TestValue in calc/calc_test.go\n",
				"calc/calc_test.go:12: malformed regression comment",
				"regressioncheck: 1 finding(s)\n",
			},
		},
		{
			name: "no issue",
			args: []string{"-repo", r.Dir, "-base", base},
			code: 1,
			want: []string{"regressioncheck: the branch names no issue, so no test is replayed\n"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var stdout, stderr bytes.Buffer
			code := run(t.Context(), tc.args, &stdout, &stderr)
			if code != tc.code {
				t.Errorf("run(%q) = %d, want %d; stderr:\n%s", tc.args, code, tc.code, stderr.String())
			}
			for _, want := range tc.want {
				if !strings.Contains(stdout.String(), want) {
					t.Errorf("run(%q) output:\n%s\nwant it to contain %q", tc.args, stdout.String(), want)
				}
			}
		})
	}
}

func TestRunListsATestThatAnotherPlatformReplays(t *testing.T) {
	t.Parallel()
	r := gittest.New(t)
	base := r.Commit(map[string]string{"go.mod": "module example.com/fixture\n\ngo 1.27.0\n"})
	r.Commit(map[string]string{
		"calc/calc_test.go": "//go:build plan9 && amd64\n\npackage calc\n\nimport \"testing\"\n\n// regression: #7\nfunc TestValue(t *testing.T) {}\n",
	})
	var stdout, stderr bytes.Buffer
	args := []string{"-repo", r.Dir, "-base", base, "-issue", "7", "-platforms", runtime.GOOS + "/" + runtime.GOARCH + ",plan9/amd64"}

	code := run(t.Context(), args, &stdout, &stderr)

	want := "regressioncheck: issue #7, bug label false, 0 test(s) replayed\n" +
		"regressioncheck: 1 test(s) build only on another platform, whose run replays them\n  TestValue in calc/calc_test.go\n"
	if code != 0 || !strings.Contains(stdout.String(), want) {
		t.Errorf("run(%q) = %d with output:\n%s%s\nwant 0 and %q", args, code, stdout.String(), stderr.String(), want)
	}
}

func TestRunPassesACleanChange(t *testing.T) {
	t.Parallel()
	r := gittest.New(t)
	base := r.Commit(map[string]string{"go.mod": "module example.com/fixture\n\ngo 1.27.0\n"})
	head := r.Commit(map[string]string{"README": "docs\n"})
	var stdout, stderr bytes.Buffer

	code := run(t.Context(), []string{"-repo", r.Dir, "-base", base, "-issue", "7"}, &stdout, &stderr)

	// The report has no line for tests of another platform and no finding
	// count when it has none.
	want := "regressioncheck: base " + base + ", head " + head + "\nregressioncheck: issue #7, bug label false, 0 test(s) replayed\n"
	if code != 0 || stdout.String() != want {
		t.Errorf("run() = %d with output:\n%s%s\nwant 0 and:\n%s", code, stdout.String(), stderr.String(), want)
	}
}

func TestRunReportsAnError(t *testing.T) {
	t.Parallel()
	r := gittest.New(t)
	r.Commit(map[string]string{"go.mod": "module example.com/fixture\n\ngo 1.27.0\n"})
	var stdout, stderr bytes.Buffer

	code := run(t.Context(), []string{"-repo", r.Dir, "-base", "missing"}, &stdout, &stderr)

	if code != 2 || !strings.HasPrefix(stderr.String(), "regressioncheck: resolve \"missing\"") {
		t.Errorf("run(-base missing) = %d with stderr %q, want 2 and the resolve error", code, stderr.String())
	}
}
