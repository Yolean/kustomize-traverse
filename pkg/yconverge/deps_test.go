package yconverge

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// writeYstackModule declares a cue.mod/module.cue with the ystack
// module path so deps_test fixtures can use the historical
// "yolean.se/ystack/..." import strings.
func writeYstackModule(t *testing.T, root string) {
	t.Helper()
	writeFile(t, filepath.Join(root, "cue.mod/module.cue"), `module: "yolean.se/ystack"`)
}

func TestResolveDeps_NoDeps(t *testing.T) {
	root := t.TempDir()
	writeYstackModule(t, root)
	writeFile(t, filepath.Join(root, "base/yconverge.cue"), `
package base
step: checks: []
`)
	writeFile(t, filepath.Join(root, "base/kustomization.yaml"), "")

	order, err := ResolveDeps(root, filepath.Join(root, "base"))
	if err != nil {
		t.Fatal(err)
	}
	if len(order) != 1 {
		t.Fatalf("expected 1 entry, got %v", order)
	}
}

func TestResolveDeps_LinearChain(t *testing.T) {
	root := t.TempDir()
	writeYstackModule(t, root)

	// a depends on b, b depends on c
	writeFile(t, filepath.Join(root, "c/yconverge.cue"), `
package c
step: checks: []
`)
	writeFile(t, filepath.Join(root, "b/yconverge.cue"), `
package b
import "yolean.se/ystack/c:c"
_dep: c.step
step: checks: []
`)
	writeFile(t, filepath.Join(root, "a/yconverge.cue"), `
package a
import "yolean.se/ystack/b:b"
_dep: b.step
step: checks: []
`)

	order, err := ResolveDeps(root, filepath.Join(root, "a"))
	if err != nil {
		t.Fatal(err)
	}
	if len(order) != 3 {
		t.Fatalf("expected 3 entries, got %d: %v", len(order), order)
	}
	// c first, then b, then a
	if filepath.Base(order[0]) != "c" {
		t.Fatalf("expected c first, got %s", order[0])
	}
	if filepath.Base(order[1]) != "b" {
		t.Fatalf("expected b second, got %s", order[1])
	}
	if filepath.Base(order[2]) != "a" {
		t.Fatalf("expected a last, got %s", order[2])
	}
}

func TestResolveDeps_DiamondDependency(t *testing.T) {
	root := t.TempDir()
	writeYstackModule(t, root)

	// top depends on left and right, both depend on shared
	writeFile(t, filepath.Join(root, "shared/yconverge.cue"), `
package shared
step: checks: []
`)
	writeFile(t, filepath.Join(root, "left/yconverge.cue"), `
package left
import "yolean.se/ystack/shared:shared"
_dep: shared.step
step: checks: []
`)
	writeFile(t, filepath.Join(root, "right/yconverge.cue"), `
package right
import "yolean.se/ystack/shared:shared"
_dep: shared.step
step: checks: []
`)
	writeFile(t, filepath.Join(root, "top/yconverge.cue"), `
package top
import (
	"yolean.se/ystack/left:left"
	"yolean.se/ystack/right:right"
)
_dep_l: left.step
_dep_r: right.step
step: checks: []
`)

	order, err := ResolveDeps(root, filepath.Join(root, "top"))
	if err != nil {
		t.Fatal(err)
	}
	if len(order) != 4 {
		t.Fatalf("expected 4 entries, got %d: %v", len(order), order)
	}
	// shared must come before both left and right
	sharedIdx := indexOf(order, "shared")
	leftIdx := indexOf(order, "left")
	rightIdx := indexOf(order, "right")
	topIdx := indexOf(order, "top")

	if sharedIdx < 0 || leftIdx < 0 || rightIdx < 0 || topIdx < 0 {
		t.Fatalf("missing entries: %v", order)
	}
	if sharedIdx >= leftIdx || sharedIdx >= rightIdx {
		t.Fatalf("shared must come before left and right: %v", basenames(order))
	}
	if topIdx != len(order)-1 {
		t.Fatalf("top must be last: %v", basenames(order))
	}
}

func TestResolveDeps_NoCueFile(t *testing.T) {
	root := t.TempDir()
	writeYstackModule(t, root)
	writeFile(t, filepath.Join(root, "base/kustomization.yaml"), "")
	// No yconverge.cue -- should return just the target
	order, err := ResolveDeps(root, filepath.Join(root, "base"))
	if err != nil {
		t.Fatal(err)
	}
	if len(order) != 1 {
		t.Fatalf("expected 1 entry (target only), got %v", order)
	}
}

func TestResolveDeps_VisitsEachOnce(t *testing.T) {
	root := t.TempDir()
	writeYstackModule(t, root)
	writeFile(t, filepath.Join(root, "shared/yconverge.cue"), `
package shared
step: checks: []
`)
	// Both a and b depend on shared
	writeFile(t, filepath.Join(root, "a/yconverge.cue"), `
package a
import "yolean.se/ystack/shared:shared"
_dep: shared.step
step: checks: []
`)
	writeFile(t, filepath.Join(root, "b/yconverge.cue"), `
package b
import "yolean.se/ystack/shared:shared"
_dep: shared.step
step: checks: []
`)
	// top depends on a and b
	writeFile(t, filepath.Join(root, "top/yconverge.cue"), `
package top
import (
	"yolean.se/ystack/a:a"
	"yolean.se/ystack/b:b"
)
_dep_a: a.step
_dep_b: b.step
step: checks: []
`)

	order, err := ResolveDeps(root, filepath.Join(root, "top"))
	if err != nil {
		t.Fatal(err)
	}
	// shared should appear exactly once
	count := 0
	for _, d := range order {
		if filepath.Base(d) == "shared" {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("shared should appear once, got %d in %v", count, basenames(order))
	}
}

func TestFindCueModuleRoot(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "cue.mod/module.cue"), `module: "test"`)
	writeFile(t, filepath.Join(root, "deep/nested/dir/file.txt"), "")

	got := FindCueModuleRoot(filepath.Join(root, "deep/nested/dir"))
	abs, _ := filepath.Abs(root)
	if got != abs {
		t.Fatalf("expected %s, got %s", abs, got)
	}
}

func TestFindCueModuleRoot_NotFound(t *testing.T) {
	root := t.TempDir()
	got := FindCueModuleRoot(root)
	if got != "" {
		t.Fatalf("expected empty, got %s", got)
	}
}

func TestParseCueModuleName(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "cue.mod/module.cue"), `module: "example.com/myorg/mymodule"
language: version: "v0.16.0"
`)
	got, err := ParseCueModuleName(root)
	if err != nil {
		t.Fatal(err)
	}
	if got != "example.com/myorg/mymodule" {
		t.Fatalf("got %q", got)
	}
}

func TestParseCueModuleName_Missing(t *testing.T) {
	root := t.TempDir()
	if _, err := ParseCueModuleName(root); err == nil {
		t.Fatal("expected error when cue.mod/module.cue is missing")
	}
}

func TestParseCueModuleName_Malformed(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "cue.mod/module.cue"), `language: version: "v0.16.0"`)
	if _, err := ParseCueModuleName(root); err == nil {
		t.Fatal("expected error when module declaration is missing")
	}
}

// TestResolveDeps_NonYstackModule covers Q9: dropping the
// yolean.se/ystack hardcode. Imports in a different module must
// resolve correctly when cue.mod declares the module name.
func TestResolveDeps_NonYstackModule(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "cue.mod/module.cue"), `module: "example.com/foo"`)
	writeFile(t, filepath.Join(root, "lib/yconverge.cue"), `
package lib
step: checks: []
`)
	writeFile(t, filepath.Join(root, "app/yconverge.cue"), `
package app
import "example.com/foo/lib:lib"
_dep: lib.step
step: checks: []
`)
	order, err := ResolveDeps(root, filepath.Join(root, "app"))
	if err != nil {
		t.Fatal(err)
	}
	if len(order) != 2 {
		t.Fatalf("expected 2 entries, got %d: %v", len(order), order)
	}
	if filepath.Base(order[0]) != "lib" || filepath.Base(order[1]) != "app" {
		t.Fatalf("expected [lib, app], got %v", basenames(order))
	}
}

// writeModule declares a cue.mod/module.cue with the given module path.
func writeModule(t *testing.T, root, module string) {
	t.Helper()
	writeFile(t, filepath.Join(root, "cue.mod/module.cue"), `module: "`+module+`"`)
}

// linkModule makes the checkout at target available to the module at
// root under cue.mod/pkg/<modulePath>, the way CUE finds it.
func linkModule(t *testing.T, root, modulePath, target string) {
	t.Helper()
	link := filepath.Join(root, "cue.mod/pkg", filepath.FromSlash(modulePath))
	if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
}

// writePlatformModule writes a module "example.org/platform" with the
// units ns and db, where db depends on ns, and returns its root.
func writePlatformModule(t *testing.T) string {
	t.Helper()
	other := t.TempDir()
	writeModule(t, other, "example.org/platform")
	writeFile(t, filepath.Join(other, "units/ns/yconverge.cue"), `
package ns
step: checks: []
`)
	writeFile(t, filepath.Join(other, "units/ns/kustomization.yaml"), "")
	writeFile(t, filepath.Join(other, "units/db/yconverge.cue"), `
package db
import "example.org/platform/units/ns:ns"
_dep: ns.step
step: checks: []
`)
	writeFile(t, filepath.Join(other, "units/db/kustomization.yaml"), "")
	return other
}

// TestResolveDeps_OtherModule: a unit imports a unit of another CUE
// module, found under cue.mod/pkg as a symlink to that module's
// checkout. The other module's unit and its own dependency come
// first, resolved in that module, at their real paths.
func TestResolveDeps_OtherModule(t *testing.T) {
	other := writePlatformModule(t)
	root := t.TempDir()
	writeModule(t, root, "example.com/site")
	linkModule(t, root, "example.org/platform", other)
	writeFile(t, filepath.Join(root, "local/yconverge.cue"), `
package local
step: checks: []
`)
	writeFile(t, filepath.Join(root, "app/yconverge.cue"), `
package app
import (
	"example.org/platform/units/db:db"
	"example.com/site/local:local"
)
_dep_db: db.step
_dep_local: local.step
step: checks: []
`)

	order, err := ResolveDeps(root, filepath.Join(root, "app"))
	if err != nil {
		t.Fatal(err)
	}
	got := basenames(order)
	want := []string{"local", "ns", "db", "app"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("expected %v, got %v", want, got)
	}
	otherReal, err := filepath.EvalSymlinks(other)
	if err != nil {
		t.Fatal(err)
	}
	if order[2] != filepath.Join(otherReal, "units/db") {
		t.Fatalf("expected the other module's real path, got %s", order[2])
	}
}

// TestResolveDeps_OtherModuleLibrary: an import of another module
// without a kustomization (a vendored schema) is not a unit.
func TestResolveDeps_OtherModuleLibrary(t *testing.T) {
	root := t.TempDir()
	writeModule(t, root, "example.com/site")
	writeFile(t, filepath.Join(root, "cue.mod/pkg/example.org/lib/defs/defs.cue"), `package defs`)
	writeFile(t, filepath.Join(root, "app/yconverge.cue"), `
package app
import "example.org/lib/defs"
step: checks: []
`)
	order, err := ResolveDeps(root, filepath.Join(root, "app"))
	if err != nil {
		t.Fatal(err)
	}
	if len(order) != 1 {
		t.Fatalf("expected only app, got %v", basenames(order))
	}
}

// TestResolveDeps_OtherModuleMissing: an import under a module that
// is linked, but that is not in it (a typo, a dangling link, a
// checkout without it), is an error, not a skipped dependency.
func TestResolveDeps_OtherModuleMissing(t *testing.T) {
	other := writePlatformModule(t)
	root := t.TempDir()
	writeModule(t, root, "example.com/site")
	linkModule(t, root, "example.org/platform", other)
	writeFile(t, filepath.Join(root, "app/yconverge.cue"), `
package app
import "example.org/platform/units/dbb:db"
step: checks: []
`)
	if _, err := ResolveDeps(root, filepath.Join(root, "app")); err == nil {
		t.Fatal("expected an error for an import that is not in the linked module")
	}
	if err := os.RemoveAll(other); err != nil {
		t.Fatal(err)
	}
	if _, err := ResolveDeps(root, filepath.Join(root, "app")); err == nil {
		t.Fatal("expected an error for a dangling link")
	}
}

// TestResolveDeps_OtherModuleCopy: a unit copied into cue.mod/pkg,
// rather than linked, is refused.
func TestResolveDeps_OtherModuleCopy(t *testing.T) {
	root := t.TempDir()
	writeModule(t, root, "example.com/site")
	writeFile(t, filepath.Join(root, "cue.mod/pkg/example.org/platform/units/store/yconverge.cue"), `
package store
step: checks: []
`)
	writeFile(t, filepath.Join(root, "cue.mod/pkg/example.org/platform/units/store/kustomization.yaml"), "")
	writeFile(t, filepath.Join(root, "app/yconverge.cue"), `
package app
import "example.org/platform/units/store:store"
step: checks: []
`)
	if _, err := ResolveDeps(root, filepath.Join(root, "app")); err == nil {
		t.Fatal("expected an error for a unit copied into cue.mod/pkg")
	}
}

// TestParseModuleImports_CopyWithRelativeRoot: the refusal of a copy
// does not depend on the cue root being absolute, which the exported
// function accepts.
func TestParseModuleImports_CopyWithRelativeRoot(t *testing.T) {
	root := t.TempDir()
	writeModule(t, root, "example.com/site")
	writeFile(t, filepath.Join(root, "cue.mod/pkg/example.org/platform/units/store/yconverge.cue"), `
package store
step: checks: []
`)
	writeFile(t, filepath.Join(root, "cue.mod/pkg/example.org/platform/units/store/kustomization.yaml"), "")
	writeFile(t, filepath.Join(root, "app/yconverge.cue"), `
package app
import "example.org/platform/units/store:store"
step: checks: []
`)
	t.Chdir(root)
	if _, err := ParseModuleImports("app/yconverge.cue", ".", "example.com/site"); err == nil {
		t.Fatal("expected an error for a unit copied into cue.mod/pkg, with a relative root")
	}
}

// TestParseModuleImports_RelativeRootLink: a linked unit is found, at
// its real absolute path, with a relative cue root.
func TestParseModuleImports_RelativeRootLink(t *testing.T) {
	other := writePlatformModule(t)
	root := t.TempDir()
	writeModule(t, root, "example.com/site")
	linkModule(t, root, "example.org/platform", other)
	writeFile(t, filepath.Join(root, "app/yconverge.cue"), `
package app
import "example.org/platform/units/ns:ns"
_dep: ns.step
step: checks: []
`)
	t.Chdir(root)
	deps, err := ParseModuleImports("app/yconverge.cue", ".", "example.com/site")
	if err != nil {
		t.Fatal(err)
	}
	otherReal, err := filepath.EvalSymlinks(other)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{filepath.Join(otherReal, "units/ns")}
	if !equalStrings(deps, want) {
		t.Fatalf("got %v want %v", deps, want)
	}
}

// TestParseModuleImports_OnlyImportDeclarations: a commented-out
// import and a string that looks like an import path, under a linked
// module's prefix, are not dependencies; the real import is.
func TestParseModuleImports_OnlyImportDeclarations(t *testing.T) {
	other := writePlatformModule(t)
	root := t.TempDir()
	writeModule(t, root, "example.com/site")
	linkModule(t, root, "example.org/platform", other)
	writeFile(t, filepath.Join(root, "app/yconverge.cue"), `
package app

import (
	// "example.org/platform/units/db:db"
	"example.org/platform/units/ns:ns"
)

/* import "example.org/platform/units/db:db" */

_dep: ns.step
_note: "example.org/platform/units/db"
step: checks: [{kind: "exec", command: "echo example.org/platform/units/db"}]
`)
	deps, err := ParseModuleImports(filepath.Join(root, "app/yconverge.cue"), root, "example.com/site")
	if err != nil {
		t.Fatal(err)
	}
	otherReal, err := filepath.EvalSymlinks(other)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{filepath.Join(otherReal, "units/ns")}
	if !equalStrings(deps, want) {
		t.Fatalf("got %v want %v", deps, want)
	}
}

// TestParseModuleImports_NoImportDeclaration: a file with strings but
// no import declaration has no dependencies, even where a string names
// a missing unit of a linked module.
func TestParseModuleImports_NoImportDeclaration(t *testing.T) {
	other := writePlatformModule(t)
	root := t.TempDir()
	writeModule(t, root, "example.com/site")
	linkModule(t, root, "example.org/platform", other)
	writeFile(t, filepath.Join(root, "app/yconverge.cue"), `
package app
// import "example.org/platform/units/missing:missing"
_note: "example.org/platform/units/missing"
step: checks: []
`)
	deps, err := ParseModuleImports(filepath.Join(root, "app/yconverge.cue"), root, "example.com/site")
	if err != nil {
		t.Fatal(err)
	}
	if len(deps) != 0 {
		t.Fatalf("expected no dependencies, got %v", deps)
	}
}

// TestParseModuleImports_SyntaxError: a file that does not parse is
// an error, not a file without imports.
func TestParseModuleImports_SyntaxError(t *testing.T) {
	root := t.TempDir()
	writeModule(t, root, "example.com/site")
	writeFile(t, filepath.Join(root, "app/yconverge.cue"), `
package app
import (
	"example.org/platform/units/ns:ns"
`)
	if _, err := ParseModuleImports(filepath.Join(root, "app/yconverge.cue"), root, "example.com/site"); err == nil {
		t.Fatal("expected a parse error")
	}
}

// TestParseModuleImports_StandardLibrary: imports without a domain
// are CUE's own packages, never units.
func TestParseModuleImports_StandardLibrary(t *testing.T) {
	root := t.TempDir()
	writeModule(t, root, "example.com/site")
	writeFile(t, filepath.Join(root, "app/yconverge.cue"), `
package app
import (
	"strings"
	"encoding/json"
)
_x: strings.ToUpper("a")
_y: json.Marshal({})
step: checks: []
`)
	deps, err := ParseModuleImports(filepath.Join(root, "app/yconverge.cue"), root, "example.com/site")
	if err != nil {
		t.Fatal(err)
	}
	if len(deps) != 0 {
		t.Fatalf("expected no dependencies, got %v", deps)
	}
}

// TestParseModuleImports_ThreeSegmentModule: for a module path of three
// elements, only the link is a linked module. The plain directory
// above it holds other modules, so an import under one of those that
// is not in cue.mod/pkg is a module CUE gets elsewhere, not an error,
// while a missing unit in the linked module still is.
func TestParseModuleImports_ThreeSegmentModule(t *testing.T) {
	other := t.TempDir()
	writeModule(t, other, "github.com/example/platform")
	writeFile(t, filepath.Join(other, "units/ns/kustomization.yaml"), "")
	root := t.TempDir()
	writeModule(t, root, "example.com/site")
	linkModule(t, root, "github.com/example/platform", other)

	writeFile(t, filepath.Join(root, "unrelated/yconverge.cue"), `
package unrelated
import "github.com/example/registry/units/ns:ns"
_dep: ns.step
step: checks: []
`)
	deps, err := ParseModuleImports(filepath.Join(root, "unrelated/yconverge.cue"), root, "example.com/site")
	if err != nil {
		t.Fatalf("an import under an unlinked sibling of the link is not an error: %v", err)
	}
	if len(deps) != 0 {
		t.Fatalf("expected no dependencies, got %v", deps)
	}

	writeFile(t, filepath.Join(root, "typo/yconverge.cue"), `
package typo
import "github.com/example/platform/units/nss:ns"
_dep: ns.step
step: checks: []
`)
	if _, err := ParseModuleImports(filepath.Join(root, "typo/yconverge.cue"), root, "example.com/site"); err == nil {
		t.Fatal("expected an error for a missing unit in the linked module")
	}
}

// TestParseModuleImports_DanglingLinkIsTheImport: a dangling link at
// the import path itself, which for a two-element module path is the
// module root, is an error and not a skipped import.
func TestParseModuleImports_DanglingLinkIsTheImport(t *testing.T) {
	root := t.TempDir()
	writeModule(t, root, "example.com/site")
	linkModule(t, root, "example.org/lib", filepath.Join(t.TempDir(), "gone"))
	writeFile(t, filepath.Join(root, "app/yconverge.cue"), `
package app
import "example.org/lib"
step: checks: []
`)
	if _, err := ParseModuleImports(filepath.Join(root, "app/yconverge.cue"), root, "example.com/site"); err == nil {
		t.Fatal("expected an error for a dangling link at the import path")
	}
}

// TestResolveDeps_OtherModuleWithoutCueMod: a linked unit whose
// checkout has no cue.mod above it cannot have its own imports
// resolved, which is an error and not a unit converged blind.
func TestResolveDeps_OtherModuleWithoutCueMod(t *testing.T) {
	other := t.TempDir()
	writeFile(t, filepath.Join(other, "units/ns/kustomization.yaml"), "")
	root := t.TempDir()
	writeModule(t, root, "example.com/site")
	linkModule(t, root, "example.org/platform", other)
	writeFile(t, filepath.Join(root, "app/yconverge.cue"), `
package app
import "example.org/platform/units/ns:ns"
_dep: ns.step
step: checks: []
`)
	_, err := ResolveDeps(root, filepath.Join(root, "app"))
	if err == nil || !strings.Contains(err.Error(), "no cue.mod above it") {
		t.Fatalf("expected an error for a linked unit without a cue.mod above it, got %v", err)
	}
}

func TestLinkedAncestor(t *testing.T) {
	pkgRoot := t.TempDir()
	if err := os.MkdirAll(filepath.Join(pkgRoot, "github.com/org/plain/sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	target := t.TempDir()
	link := filepath.Join(pkgRoot, "github.com/org/platform")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ imp, want string }{
		{"github.com/org/platform/units/ns", link},
		{"github.com/org/platform", link},
		{"github.com/org/plain/sub/x", ""},
		{"github.com/org/other/units/ns", ""},
		{"github.com/org/other", ""},
	} {
		if got := linkedAncestor(pkgRoot, tc.imp); got != tc.want {
			t.Errorf("%s: got %q want %q", tc.imp, got, tc.want)
		}
	}
}

func indexOf(order []string, name string) int {
	for i, d := range order {
		if filepath.Base(d) == name {
			return i
		}
	}
	return -1
}

func basenames(paths []string) []string {
	var names []string
	for _, p := range paths {
		names = append(names, filepath.Base(p))
	}
	return names
}

func TestHasDomain(t *testing.T) {
	for imp, want := range map[string]bool{
		"example.org/platform/units/ns": true,
		"strings":                       false,
		"encoding/json":                 false,
		"../units/ns":                   false,
		"./units/ns":                    false,
		".hidden.example/x":             false,
	} {
		if got := hasDomain(imp); got != want {
			t.Errorf("hasDomain(%q) = %v, want %v", imp, got, want)
		}
	}
}
