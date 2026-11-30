// Command regressioncheck runs the regression test check of ADR-065 on the
// change from a base revision to HEAD.
//
// Usage:
//
//	regressioncheck -base REV [-repo DIR] [-issue N] [-bug] [-platforms LIST]
//
// The working tree must hold the head revision. -issue is the issue number of
// the branch, or 0 when the branch names no issue. -bug states that the issue
// has the bug label. -platforms is a comma-separated list of the GOOS/GOARCH
// targets where the check runs, for example linux/amd64,windows/amd64. It
// must hold the host. Each run replays the tests whose file its host builds.
// The exit status is 0 when the check passes, 1 when it
// finds a violation, and 2 when it cannot run.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"slices"
	"strings"
	"syscall"

	"github.com/OpenRAE/lilrae/tools/internal/checkcmd"
	"github.com/OpenRAE/lilrae/tools/internal/regression"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := run(ctx, os.Args[1:], os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("regressioncheck", flag.ContinueOnError)
	flags.SetOutput(stderr)
	var cfg regression.Config
	flags.StringVar(&cfg.Repo, "repo", ".", "a directory in the working tree of the head revision")
	flags.StringVar(&cfg.Base, "base", "", "the base revision of the change (required)")
	flags.IntVar(&cfg.Issue, "issue", 0, "the issue number of the branch, or 0 for none")
	flags.BoolVar(&cfg.Bug, "bug", false, "the issue has the bug label")
	flags.Func("platforms", "a comma-separated list of the GOOS/GOARCH targets where the check runs", func(value string) error {
		cfg.Platforms = strings.Split(value, ",")
		if slices.Contains(cfg.Platforms, "") {
			return errors.New("a platform is empty")
		}
		return nil
	})
	if code, stop := checkcmd.Parse(flags, args); stop {
		return code
	}
	if cfg.Base == "" || cfg.Issue < 0 || flags.NArg() != 0 {
		return checkcmd.Write(stderr, "regressioncheck: -base is required, -issue is not negative, and no argument follows the flags\n", checkcmd.Error)
	}
	report, err := regression.Check(ctx, cfg)
	if err != nil {
		return checkcmd.Write(stderr, fmt.Sprintf("regressioncheck: %v\n", err), checkcmd.Error)
	}
	out := render(cfg, report)
	if len(report.Findings) == 0 {
		return checkcmd.Write(stdout, out, checkcmd.Pass)
	}
	return checkcmd.Write(stdout, out, checkcmd.Fail)
}

// render returns the text of report, which the check made with cfg.
func render(cfg regression.Config, report regression.Report) string {
	var out strings.Builder
	fmt.Fprintf(&out, "regressioncheck: base %s, head %s\n", report.Base, report.Head)
	if cfg.Issue == 0 {
		out.WriteString("regressioncheck: the branch names no issue, so no test is replayed\n")
	} else {
		fmt.Fprintf(&out, "regressioncheck: issue #%d, bug label %t, %d test(s) replayed\n", cfg.Issue, cfg.Bug, len(report.Selected))
		writeTests(&out, report.Selected)
		if len(report.Elsewhere) > 0 {
			fmt.Fprintf(&out, "regressioncheck: %d test(s) build only on another platform, whose run replays them\n", len(report.Elsewhere))
		}
		writeTests(&out, report.Elsewhere)
	}
	for _, f := range report.Findings {
		fmt.Fprintln(&out, f)
	}
	if len(report.Findings) > 0 {
		fmt.Fprintf(&out, "regressioncheck: %d finding(s)\n", len(report.Findings))
	}
	return out.String()
}

// writeTests writes one line for each test. The line puts the test name
// before the file name. The Go problem matcher of setup-go reads a line that
// starts with a Go file name and a colon as an error annotation, and a listed
// test is not an error.
func writeTests(out *strings.Builder, tests []regression.Test) {
	for _, t := range tests {
		fmt.Fprintf(out, "  %s in %s\n", t.Name, t.File)
	}
}
