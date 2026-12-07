package yconverge

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"cuelang.org/go/cue/ast"
	"cuelang.org/go/cue/parser"

	"github.com/Yolean/y-cluster/pkg/kustomize/traverse"
)

// ResolveDeps performs a topological sort of the dependency graph rooted
// at the given kustomize directory. It reads CUE imports from yconverge.cue
// files to discover dependencies. Returns the list of directories to
// converge, in dependency order (deps first, target last).
//
// cueRoot is the CUE module root (the directory containing cue.mod).
// CUE import paths are resolved relative to it. The module name is
// read from cue.mod/module.cue so the same machinery works for any
// CUE module, not just yolean.se/ystack.
// targetDir is the kustomize base to converge.
func ResolveDeps(cueRoot, targetDir string) ([]string, error) {
	abs, err := filepath.Abs(targetDir)
	if err != nil {
		return nil, fmt.Errorf("resolve target: %w", err)
	}
	rootAbs, err := filepath.Abs(cueRoot)
	if err != nil {
		return nil, fmt.Errorf("resolve cue root: %w", err)
	}

	modulePath, err := ParseCueModuleName(rootAbs)
	if err != nil {
		return nil, fmt.Errorf("read cue module name: %w", err)
	}

	visited := make(map[string]bool)
	var order []string
	if err := resolveDepsWalk(rootAbs, modulePath, abs, visited, &order); err != nil {
		return nil, err
	}
	return order, nil
}

func resolveDepsWalk(cueRoot, modulePath, dir string, visited map[string]bool, order *[]string) error {
	if visited[dir] {
		return nil
	}
	visited[dir] = true

	cueFile := filepath.Join(dir, "yconverge.cue")
	imports, err := ParseImports(cueFile, modulePath)
	if err != nil {
		return fmt.Errorf("parse imports %s: %w", cueFile, err)
	}

	for _, imp := range imports {
		depDir := filepath.Join(cueRoot, imp)
		depAbs, err := filepath.Abs(depDir)
		if err != nil {
			return fmt.Errorf("resolve dep %s: %w", imp, err)
		}
		if err := resolveDepsWalk(cueRoot, modulePath, depAbs, visited, order); err != nil {
			return err
		}
	}
	moduleDeps, err := ParseModuleImports(cueFile, cueRoot, modulePath)
	if err != nil {
		return fmt.Errorf("parse module imports %s: %w", cueFile, err)
	}
	for _, depAbs := range moduleDeps {
		depRoot := FindCueModuleRoot(depAbs)
		if depRoot == "" {
			return fmt.Errorf("%s: no cue.mod above it, so its own imports cannot be resolved", depAbs)
		}
		depModule, err := ParseCueModuleName(depRoot)
		if err != nil {
			return fmt.Errorf("read cue module name of %s: %w", depAbs, err)
		}
		if err := resolveDepsWalk(depRoot, depModule, depAbs, visited, order); err != nil {
			return err
		}
	}

	*order = append(*order, dir)
	return nil
}

// ParseModuleImports returns the converge units that a yconverge.cue
// imports from other CUE modules. Such an import is found where CUE
// itself finds it, under the importing module's
// cue.mod/pkg/<import path>, which is usually a symlink to a checkout
// of the other module. It is a unit when that directory has a
// kustomization; a package without one, such as the vendored verify
// schema, is a library and not converged. The returned paths have
// their symlinks resolved, so each unit is converged in, and resolves
// its own imports against, the module it belongs to.
//
// The imports are those of the file's import declarations, so a
// commented-out import or a string that looks like one is not a
// dependency. An import whose path does not start with a domain (a
// CUE standard library package) is never one.
func ParseModuleImports(cueFile, cueRoot, modulePath string) ([]string, error) {
	data, err := os.ReadFile(cueFile)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	file, err := parser.ParseFile(cueFile, data, parser.ImportsOnly)
	if err != nil {
		return nil, fmt.Errorf("parse %s: %w", cueFile, err)
	}

	// Absolute from here on: the comparison below with the resolved
	// (absolute) unit paths must not depend on the working directory.
	rootAbs, err := filepath.Abs(cueRoot)
	if err != nil {
		return nil, err
	}
	pkgRoot := filepath.Join(rootAbs, "cue.mod", "pkg")
	pkgReal, err := filepath.EvalSymlinks(pkgRoot)
	if err != nil {
		if !os.IsNotExist(err) {
			return nil, err
		}
		// No unit can be found below it, so only the path is compared.
		pkgReal = pkgRoot
	}

	var deps []string
	seen := map[string]bool{}
	for spec := range file.ImportSpecs() {
		quoted, err := strconv.Unquote(spec.Path.Value)
		if err != nil {
			return nil, fmt.Errorf("%s: import %s: %w", cueFile, spec.Path.Value, err)
		}
		imp := ast.ParseImportPath(quoted).Path
		if !hasDomain(imp) {
			continue
		}
		if imp == verifySchemaImport || imp == modulePath || strings.HasPrefix(imp, modulePath+"/") {
			continue
		}
		dir := filepath.Join(pkgRoot, filepath.FromSlash(imp))
		if _, err := os.Stat(dir); err != nil {
			// Not there: fine for a module CUE gets elsewhere (a registry), but under a
			// module that is linked here it is a typo or a missing checkout, and skipping
			// it would apply the units after it without it.
			if linked := linkedAncestor(pkgRoot, imp); linked != "" {
				return nil, fmt.Errorf("%s imports %s, which is not in %s: %v", cueFile, imp, linked, err)
			}
			continue
		}
		if !traverse.HasKustomization(dir) {
			continue
		}
		real, err := filepath.EvalSymlinks(dir)
		if err != nil {
			return nil, fmt.Errorf("resolve %s: %w", dir, err)
		}
		if strings.HasPrefix(real, pkgReal+string(filepath.Separator)) {
			// A copy, not a link to a checkout: converged from here, its module's other
			// files (kustomize ../ references, its own cue.mod) would be missing.
			return nil, fmt.Errorf("%s imports the unit %s from a copy in %s; link a checkout of its module there instead", cueFile, imp, pkgRoot)
		}
		if !seen[real] {
			seen[real] = true
			deps = append(deps, real)
		}
	}
	return deps, nil
}

// hasDomain reports whether the first element of an import path
// contains a dot, which tells a module path from a standard library
// package such as "strings" or "encoding/json". A relative path such
// as "../units/ns" is no module path, so it never joins outside
// cue.mod/pkg.
func hasDomain(imp string) bool {
	first, _, _ := strings.Cut(imp, "/")
	return strings.Contains(first, ".") && !strings.HasPrefix(first, ".")
}

// linkedAncestor returns the nearest path, from the import path itself
// up to the first element under cue.mod/pkg, that is a symlink, or ""
// when there is none. A symlink there is how a module of another
// checkout is linked, whatever the depth of its module path. A plain
// directory is not a linked module: the elements of a module path such
// as github.com/org/platform are plain directories above the link.
// The symlink is found by Lstat so that a dangling one counts.
func linkedAncestor(pkgRoot, imp string) string {
	parts := strings.Split(imp, "/")
	for i := len(parts); i >= 1; i-- {
		p := filepath.Join(pkgRoot, filepath.FromSlash(strings.Join(parts[:i], "/")))
		if fi, err := os.Lstat(p); err == nil && fi.Mode()&os.ModeSymlink != 0 {
			return p
		}
	}
	return ""
}

// FindCueModuleRoot walks up from dir looking for cue.mod/module.cue.
// Returns the directory containing cue.mod, or empty string if not found.
func FindCueModuleRoot(dir string) string {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return ""
	}
	for {
		if fileExists(filepath.Join(abs, "cue.mod", "module.cue")) {
			return abs
		}
		parent := filepath.Dir(abs)
		if parent == abs {
			return ""
		}
		abs = parent
	}
}

// moduleNamePattern matches the `module: "..."` declaration at the
// top of cue.mod/module.cue. CUE allows extra fields (language,
// deps, etc.) so we match the line, not the whole file.
var moduleNamePattern = regexp.MustCompile(`(?m)^\s*module:\s*"([^"]+)"`)

// ParseCueModuleName reads cue.mod/module.cue under cueRoot and
// returns the declared module path (e.g. "yolean.se/ystack").
func ParseCueModuleName(cueRoot string) (string, error) {
	path := filepath.Join(cueRoot, "cue.mod", "module.cue")
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	m := moduleNamePattern.FindStringSubmatch(string(data))
	if len(m) < 2 {
		return "", fmt.Errorf(`module declaration not found in %s`, path)
	}
	return m[1], nil
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// RelPath returns path relative to base, or the original path if
// the relative path would require going above base.
func RelPath(base, path string) string {
	rel, err := filepath.Rel(base, path)
	if err != nil || strings.HasPrefix(rel, "..") {
		return path
	}
	return rel
}
