package yconverge

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go.uber.org/zap"
)

// writeEvaluableModule declares a module that CUE can load: ParseChecks
// evaluates the units, which needs a language version.
func writeEvaluableModule(t *testing.T, root, module string) {
	t.Helper()
	writeFile(t, filepath.Join(root, "cue.mod/module.cue"), `module: "`+module+`"
language: version: "v0.16.0"
`)
}

// crossModuleFixture is a site module that links a platform module's
// checkout under cue.mod/pkg. Every unit has one exec check that
// appends its name to log, so the order the checks ran in is
// observable without a cluster.
type crossModuleFixture struct {
	site, platform, log string
}

func newCrossModuleFixture(t *testing.T) crossModuleFixture {
	t.Helper()
	f := crossModuleFixture{site: t.TempDir(), platform: t.TempDir()}
	f.log = filepath.Join(t.TempDir(), "log")
	check := func(name string) string {
		return fmt.Sprintf(`{kind: "exec", timeout: "5s", command: "echo %s >> %s"}`, name, f.log)
	}

	writeEvaluableModule(t, f.platform, "example.org/platform")
	writeFile(t, filepath.Join(f.platform, "units/ns/kustomization.yaml"), "")
	writeFile(t, filepath.Join(f.platform, "units/ns/yconverge.cue"), `
package ns
step: checks: [`+check("ns")+`]
`)
	writeFile(t, filepath.Join(f.platform, "units/db/kustomization.yaml"), "")
	writeFile(t, filepath.Join(f.platform, "units/db/yconverge.cue"), `
package db
import "example.org/platform/units/ns:ns"
_dep: ns.step
step: checks: [`+check("db")+`]
`)

	writeEvaluableModule(t, f.site, "example.com/site")
	linkModule(t, f.site, "example.org/platform", f.platform)
	writeFile(t, filepath.Join(f.site, "app/kustomization.yaml"), "")
	writeFile(t, filepath.Join(f.site, "app/yconverge.cue"), `
package app
import "example.org/platform/units/db:db"
_dep: db.step
step: checks: [`+check("app")+`]
`)
	return f
}

// TestRun_PrintDeps_OtherModule: the dependency order of a unit that
// imports a unit of a linked module is the linked module's units, at
// their real paths, then the unit.
func TestRun_PrintDeps_OtherModule(t *testing.T) {
	f := newCrossModuleFixture(t)
	result, err := Run(context.Background(), Options{
		Context:      "test",
		KustomizeDir: filepath.Join(f.site, "app"),
		PrintDeps:    true,
	}, zap.NewNop())
	if err != nil {
		t.Fatal(err)
	}
	platformReal, err := filepath.EvalSymlinks(f.platform)
	if err != nil {
		t.Fatal(err)
	}
	// The target is made absolute but not resolved, like the target of
	// any run; only a unit of another module is converged at its real path.
	want := []string{
		filepath.Join(platformReal, "units/ns"),
		filepath.Join(platformReal, "units/db"),
		filepath.Join(f.site, "app"),
	}
	if strings.Join(result.Steps, "\n") != strings.Join(want, "\n") {
		t.Fatalf("expected steps\n%s\ngot\n%s", strings.Join(want, "\n"), strings.Join(result.Steps, "\n"))
	}
}

// TestRun_ChecksOnly_OtherModule: checks-only over a unit that imports
// a unit of a linked module runs the dependencies' checks first, each
// evaluated in the module the unit belongs to, then the unit's own
// checks, whose CUE imports the other module through the link.
func TestRun_ChecksOnly_OtherModule(t *testing.T) {
	f := newCrossModuleFixture(t)
	var out bytes.Buffer
	result, err := Run(context.Background(), Options{
		Context:      "test",
		KustomizeDir: filepath.Join(f.site, "app"),
		ChecksOnly:   true,
		Stdout:       &out,
	}, zap.NewNop())
	if err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	if len(result.Steps) != 3 {
		t.Fatalf("expected 3 steps, got %v", result.Steps)
	}

	ran, err := os.ReadFile(f.log)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Fields(string(ran)); strings.Join(got, ",") != "ns,db,app" {
		t.Fatalf("expected checks to run as ns,db,app, got %v", got)
	}

	// The progress output names each step by the path it converges
	// in: the other module's units by their real paths, not by the link.
	platformReal, err := filepath.EvalSymlinks(f.platform)
	if err != nil {
		t.Fatal(err)
	}
	for _, step := range result.Steps[:2] {
		if !strings.HasPrefix(step, platformReal+string(filepath.Separator)) {
			t.Errorf("step %s is not under the real path of the linked module %s", step, platformReal)
		}
		if !strings.Contains(out.String(), "yconverge dependency "+userPath(step)+"\n") {
			t.Errorf("no dependency header for %s in:\n%s", step, out.String())
		}
	}
	if strings.Contains(out.String(), "cue.mod/pkg") {
		t.Errorf("a step was named through the link:\n%s", out.String())
	}
}

// TestRun_ChecksOnly_OtherModuleFailingCheck: a failing check of the
// linked module's unit stops the run before the importing unit's.
func TestRun_ChecksOnly_OtherModuleFailingCheck(t *testing.T) {
	f := newCrossModuleFixture(t)
	writeFile(t, filepath.Join(f.platform, "units/db/yconverge.cue"), `
package db
import "example.org/platform/units/ns:ns"
_dep: ns.step
step: checks: [{kind: "exec", timeout: "1s", command: "false"}]
`)
	_, err := Run(context.Background(), Options{
		Context:      "test",
		KustomizeDir: filepath.Join(f.site, "app"),
		ChecksOnly:   true,
		Stdout:       &bytes.Buffer{},
	}, zap.NewNop())
	if err == nil || !strings.Contains(err.Error(), "exec check timed out") {
		t.Fatalf("expected the failing check to fail the run, got %v", err)
	}
	ran, err := os.ReadFile(f.log)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Fields(string(ran)); strings.Join(got, ",") != "ns" {
		t.Fatalf("expected only the first dependency's check to have run, got %v", got)
	}
}
