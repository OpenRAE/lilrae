package regression

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"go/build"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/OpenRAE/lilrae/tools/internal/golayout"
)

// hostPlatform returns the GOOS/GOARCH target of the go command of the check.
func hostPlatform() string {
	return build.Default.GOOS + "/" + build.Default.GOARCH
}

// checkPlatforms returns the GOOS/GOARCH targets of the check: platforms, or
// the host alone when platforms is empty. It returns an error for a malformed
// target, and when platforms does not hold the host, because then no run
// would replay the tests of the host.
func checkPlatforms(platforms []string) ([]string, error) {
	host := hostPlatform()
	if len(platforms) == 0 {
		return []string{host}, nil
	}
	for _, p := range platforms {
		goos, goarch, ok := strings.Cut(p, "/")
		if !ok || goos == "" || goarch == "" || strings.Contains(goarch, "/") {
			return nil, fmt.Errorf("the platform %q is not GOOS/GOARCH", p)
		}
	}
	if !slices.Contains(platforms, host) {
		return nil, fmt.Errorf("the platforms %s do not hold the host %s", strings.Join(platforms, ","), host)
	}
	return platforms, nil
}

// byPlatform splits tests into the tests whose file the host builds and the
// tests whose file only another target of platforms builds. It returns a
// finding for each test whose file no target builds, because no run of the
// check replays that test. root is the working tree of the head revision.
func byPlatform(ctx context.Context, root string, tests []Test, platforms []string) (here, elsewhere []Test, findings []Finding, err error) {
	built := map[string]map[string][]string{}
	for _, t := range tests {
		dir := path.Dir(t.File)
		files, ok := built[dir]
		if !ok {
			if files, err = testFilesByPlatform(ctx, root, dir, platforms); err != nil {
				return nil, nil, nil, err
			}
			built[dir] = files
		}
		var builders []string
		for _, p := range platforms {
			if slices.Contains(files[p], path.Base(t.File)) {
				builders = append(builders, p)
			}
		}
		// No switch: Gremlins reports a comparison in a case clause as not
		// covered (#1553).
		if slices.Contains(builders, hostPlatform()) {
			here = append(here, t)
			continue
		}
		if len(builders) > 0 {
			elsewhere = append(elsewhere, t)
			continue
		}
		findings = append(findings, Finding{Location: t.File, Message: fmt.Sprintf(
			"%s: no platform of the check (%s) builds the test file, so no run replays the test",
			t.Name, strings.Join(platforms, ","))})
	}
	return here, elsewhere, findings, nil
}

// testFilesByPlatform returns, for each target of platforms, the names of the
// test files of dir that the go command for that target builds. The go
// command decides it with the tool tags, the cgo setting, and the file name
// rules of the target, in the environment of the replay. A package without a
// module has no test file that builds.
func testFilesByPlatform(ctx context.Context, root, dir string, platforms []string) (map[string][]string, error) {
	module, ok, err := golayout.ModuleDir(os.DirFS(root), dir)
	if err != nil || !ok {
		return nil, err
	}
	files := map[string][]string{}
	for _, p := range platforms {
		goos, goarch, _ := strings.Cut(p, "/")
		// G204 is a false positive: the program is fixed, no shell runs, and
		// the package is a "./" path in the module.
		cmd := exec.CommandContext(ctx, "go", "list", "-find", "-e", "-json=TestGoFiles,XTestGoFiles", pattern(module, dir)) //nolint:gosec // G204: fixed program, argv without a shell.
		cmd.Dir = filepath.Join(root, filepath.FromSlash(module))
		cmd.Env = goEnv("GOOS="+goos, "GOARCH="+goarch)
		out, err := cmd.Output()
		if err != nil {
			if exitErr, ok := errors.AsType[*exec.ExitError](err); ok {
				err = fmt.Errorf("%w: %s", err, strings.TrimSpace(string(exitErr.Stderr)))
			}
			return nil, fmt.Errorf("list the test files of %s for %s: %w", dir, p, err)
		}
		var pkg struct {
			TestGoFiles, XTestGoFiles []string
		}
		if err := json.Unmarshal(out, &pkg); err != nil {
			return nil, fmt.Errorf("decode the test files of %s for %s: %w", dir, p, err)
		}
		files[p] = append(pkg.TestGoFiles, pkg.XTestGoFiles...)
	}
	return files, nil
}
