package main

import (
	"bytes"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
)

var safeNodeRelRe = regexp.MustCompile(`^[A-Za-z0-9/._-]+$`)

const opensslFIPSConfHeader = `openssl_conf = openssl_init

[openssl_init]
providers = provider_sect
alg_section = algorithm_sect

[provider_sect]
fips = fips_sect
base = base_sect

[base_sect]
activate = 1

[algorithm_sect]
default_properties = fips=yes

`

func applyPostInstall(stage string, depDirs []string, spec *nativeSpec) error {
	if len(spec.StageDepFiles) > 0 {
		if err := stageDepFiles(depDirs, stage, spec.StageDepFiles); err != nil {
			return err
		}
	}
	if spec.OpenSSLFIPSInstall {
		if err := runOpenSSLFIPSInstall(stage); err != nil {
			return err
		}
	}
	if len(spec.BinSymlinks) > 0 {
		if err := createBinSymlinks(stage, spec.BinSymlinks); err != nil {
			return err
		}
	}
	if spec.RewriteShebangPrefix != "" || spec.RewriteShebangTo != "" {
		if spec.RewriteShebangPrefix == "" || spec.RewriteShebangTo == "" {
			return fmt.Errorf("rewrite_shebang_prefix and rewrite_shebang_to must both be set")
		}
		if err := rewriteShebangs(stage, spec.RewriteShebangPrefix, spec.RewriteShebangTo); err != nil {
			return err
		}
	}
	if len(spec.StripDirs) > 0 {
		if err := stripStageDirs(stage, spec.StripDirs); err != nil {
			return err
		}
	}
	if len(spec.PruneDirNames) > 0 {
		if err := pruneDirNames(stage, spec.PruneDirNames); err != nil {
			return err
		}
	}
	if spec.NodeWrappers {
		if err := wrapNodeJSSymlinks(stage); err != nil {
			return err
		}
	}
	return relocatePkgConfigFiles(stage)
}

// relocatePkgConfigFiles rewrites hardcoded build-staging prefixes inside
// <stage>/lib{,64}/pkgconfig/*.pc to the relocatable pkg-config expression
// ${pcfiledir}/../.. so downstream Bazel sandboxes resolve headers and static
// archives inside the mounted dependency prefix rather than a deleted temp dir.
func relocatePkgConfigFiles(stage string) error {
	absStage, err := filepath.Abs(stage)
	if err != nil {
		return err
	}
	old := []byte(absStage)
	reloc := []byte("${pcfiledir}/../..")
	for _, sub := range []string{"lib/pkgconfig", "lib64/pkgconfig"} {
		pcDir := filepath.Join(absStage, sub)
		entries, err := os.ReadDir(pcDir)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return err
		}
		for _, e := range entries {
			if !e.Type().IsRegular() || !strings.HasSuffix(e.Name(), ".pc") {
				continue
			}
			p := filepath.Join(pcDir, e.Name())
			data, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			if !bytes.Contains(data, old) {
				continue
			}
			updated := bytes.ReplaceAll(data, old, reloc)
			if err := os.WriteFile(p, updated, 0o644); err != nil {
				return err
			}
		}
	}
	return nil
}

func runStageDeps(args []string) int {
	fl := flag.NewFlagSet("stage-deps", flag.ContinueOnError)
	var depDirs, mappings multiStringFlag
	fl.Var(&depDirs, "dep-dir", "dependency prefix directory (repeatable)")
	fl.Var(&mappings, "map", "file copy mapping '<dep>:<srcRel>=<dstPath>' (repeatable)")
	if err := fl.Parse(args); err != nil {
		return 2
	}
	if len(depDirs) == 0 || len(mappings) == 0 {
		usage()
	}
	if err := execStageDeps(depDirs, mappings); err != nil {
		fmt.Fprintln(os.Stderr, "tip stage-deps:", err)
		return 1
	}
	return 0
}

func execStageDeps(depDirs, mappings []string) error {
	byName := make(map[string]string, len(depDirs))
	for _, d := range depDirs {
		abs, err := filepath.Abs(d)
		if err != nil {
			return err
		}
		name := filepath.Base(abs)
		if prev, dup := byName[name]; dup {
			return fmt.Errorf("duplicate dep-dir basename %q (%s and %s)", name, prev, abs)
		}
		byName[name] = abs
	}
	for _, m := range mappings {
		specSrc, dstPath, ok := strings.Cut(m, "=")
		if !ok || specSrc == "" || dstPath == "" {
			return fmt.Errorf("stage-deps: mapping %q must have format '<dep>:<srcRel>=<dst>'", m)
		}
		depName, srcRel, ok := strings.Cut(specSrc, ":")
		if !ok || depName == "" {
			return fmt.Errorf("stage-deps: source %q must have format '<dep>:<srcRel>'", specSrc)
		}
		depRoot, exists := byName[depName]
		if !exists {
			return fmt.Errorf("stage-deps: unknown dep %q in %q", depName, m)
		}
		if err := validateRelPath("stage-deps source", srcRel); err != nil {
			return err
		}
		fullSrc := filepath.Join(depRoot, srcRel)
		realSrc, err := filepath.EvalSymlinks(fullSrc)
		if err != nil {
			return err
		}
		if isForbiddenSymlinkTarget(realSrc) {
			return fmt.Errorf("stage-deps: %s resolves to forbidden host path %s", fullSrc, realSrc)
		}
		fi, err := os.Stat(realSrc)
		if err != nil {
			return err
		}
		mode := fs.FileMode(0o644)
		if fi.Mode().Perm()&0o111 != 0 {
			mode = 0o755
		}
		absDst, err := filepath.Abs(dstPath)
		if err != nil {
			return err
		}
		if err := installFile(realSrc, absDst, mode); err != nil {
			return err
		}
	}
	return nil
}

func stageDepFiles(depDirs []string, stage string, files map[string]string) error {
	byName := make(map[string]string, len(depDirs))
	for _, d := range depDirs {
		byName[filepath.Base(d)] = d
	}
	for _, specSrc := range sortedKeys(files) {
		dstRel := files[specSrc]
		depName, srcRel, ok := strings.Cut(specSrc, ":")
		if !ok || depName == "" {
			return fmt.Errorf("stage_dep_files: key %q must have format '<dep>:<relpath>'", specSrc)
		}
		depRoot, exists := byName[depName]
		if !exists {
			return fmt.Errorf("stage_dep_files: unknown dep %q in %q", depName, specSrc)
		}
		if err := validateRelPath("stage_dep_files source", srcRel); err != nil {
			return err
		}
		if err := validateRelPath("stage_dep_files dest", dstRel); err != nil {
			return err
		}
		fullSrc := filepath.Join(depRoot, srcRel)
		realSrc, err := filepath.EvalSymlinks(fullSrc)
		if err != nil {
			return err
		}
		if isForbiddenSymlinkTarget(realSrc) {
			return fmt.Errorf("stage_dep_files: %s resolves to forbidden host path %s", fullSrc, realSrc)
		}
		fi, err := os.Stat(realSrc)
		if err != nil {
			return err
		}
		mode := fs.FileMode(0o644)
		if fi.Mode().Perm()&0o111 != 0 {
			mode = 0o755
		}
		if err := installFile(realSrc, filepath.Join(stage, dstRel), mode); err != nil {
			return err
		}
	}
	return nil
}

func runOpenSSLFIPSInstall(stage string) error {
	opensslBin := filepath.Join(stage, "bin", "openssl")
	fipsModule := filepath.Join(stage, "lib", "ossl-modules", "fips.so")
	if _, err := os.Stat(opensslBin); err != nil {
		return fmt.Errorf("openssl_fips_install: missing %s: %w", opensslBin, err)
	}
	if _, err := os.Stat(fipsModule); err != nil {
		return fmt.Errorf("openssl_fips_install: missing %s: %w", fipsModule, err)
	}
	sslDir := filepath.Join(stage, "ssl")
	if err := os.MkdirAll(sslDir, 0o755); err != nil {
		return err
	}
	fipsModCnf := filepath.Join(sslDir, "fipsmodule.cnf")
	cmd := exec.Command(opensslBin, "fipsinstall", "-module", fipsModule, "-out", fipsModCnf)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("openssl fipsinstall: %w", err)
	}
	data, err := os.ReadFile(fipsModCnf)
	if err != nil {
		return fmt.Errorf("read %s: %w", fipsModCnf, err)
	}
	if !bytes.Contains(data, []byte("module-mac =")) {
		return fmt.Errorf("openssl fipsinstall output %s missing module-mac", fipsModCnf)
	}
	conf := append([]byte(opensslFIPSConfHeader), data...)
	return os.WriteFile(filepath.Join(sslDir, "openssl-fips.cnf"), conf, 0o644)
}

func createBinSymlinks(stage string, links map[string]string) error {
	binDir := filepath.Join(stage, "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		return err
	}
	for _, linkName := range sortedKeys(links) {
		target := links[linkName]
		if err := validateSingleName("bin_symlinks key", linkName); err != nil {
			return err
		}
		if err := validateSingleName("bin_symlinks target", target); err != nil {
			return err
		}
		dst := filepath.Join(binDir, linkName)
		if _, err := os.Lstat(dst); err == nil {
			continue
		}
		if err := os.Symlink(target, dst); err != nil {
			return err
		}
	}
	return nil
}

func rewriteShebangs(stage, relPrefix, replacement string) error {
	if err := validateRelPath("rewrite_shebang_prefix", relPrefix); err != nil {
		return err
	}
	binDir := filepath.Join(stage, "bin")
	entries, err := os.ReadDir(binDir)
	if err != nil {
		return err
	}
	prefix := []byte("#!" + filepath.Join(stage, relPrefix))
	newLine := []byte(replacement + "\n")
	for _, e := range entries {
		if !e.Type().IsRegular() {
			continue
		}
		p := filepath.Join(binDir, e.Name())
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		if !bytes.HasPrefix(data, prefix) {
			continue
		}
		fi, err := e.Info()
		if err != nil {
			return err
		}
		idx := bytes.IndexByte(data, '\n')
		var rest []byte
		if idx >= 0 {
			rest = data[idx+1:]
		}
		updated := append(append([]byte(nil), newLine...), rest...)
		if err := os.WriteFile(p, updated, fi.Mode().Perm()); err != nil {
			return err
		}
	}
	return nil
}

func stripStageDirs(stage string, patterns []string) error {
	for _, pattern := range patterns {
		if err := validateRelPath("strip_dirs", pattern); err != nil {
			return err
		}
		matches, err := filepath.Glob(filepath.Join(stage, pattern))
		if err != nil {
			return fmt.Errorf("strip_dirs %q: %w", pattern, err)
		}
		for _, m := range matches {
			rel, rerr := filepath.Rel(stage, m)
			if rerr != nil || !filepath.IsLocal(rel) || rel == "." {
				return fmt.Errorf("strip_dirs match %q escapes stage", m)
			}
			if err := os.RemoveAll(m); err != nil {
				return err
			}
		}
	}
	return nil
}

func pruneDirNames(stage string, names []string) error {
	pruneSet := make(map[string]struct{}, len(names))
	for _, n := range names {
		if err := validateSingleName("prune_dir_names", n); err != nil {
			return err
		}
		pruneSet[n] = struct{}{}
	}
	var toRemove []string
	err := filepath.WalkDir(stage, func(path string, d fs.DirEntry, err error) error {
		if err != nil || !d.IsDir() || path == stage {
			return err
		}
		if _, ok := pruneSet[d.Name()]; ok {
			toRemove = append(toRemove, path)
			return filepath.SkipDir
		}
		return nil
	})
	if err != nil {
		return err
	}
	for _, p := range toRemove {
		if err := os.RemoveAll(p); err != nil {
			return err
		}
	}
	return nil
}

// wrapNodeJSSymlinks replaces JS CLI symlinks (npm, npx, corepack) in <stage>/bin
// with self-locating POSIX wrappers because rules_pkg pkg_tar dereferences symlinks
// inside TreeArtifacts.
func wrapNodeJSSymlinks(stage string) error {
	absStage, err := filepath.Abs(stage)
	if err != nil {
		return err
	}
	binDir := filepath.Join(absStage, "bin")
	entries, err := os.ReadDir(binDir)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if e.Type()&fs.ModeSymlink == 0 {
			continue
		}
		p := filepath.Join(binDir, e.Name())
		link, err := os.Readlink(p)
		if err != nil {
			return err
		}
		if filepath.IsAbs(link) {
			return fmt.Errorf("refusing absolute node bin symlink %s -> %s", p, link)
		}
		resolved := filepath.Clean(filepath.Join(binDir, link))
		rel, err := filepath.Rel(absStage, resolved)
		if err != nil || !filepath.IsLocal(rel) {
			return fmt.Errorf("refusing escaping node bin symlink %s -> %s", p, link)
		}
		relSlash := filepath.ToSlash(rel)
		if !safeNodeRelRe.MatchString(relSlash) {
			return fmt.Errorf("refusing unsafe node bin symlink %s -> %s", p, link)
		}
		fi, err := os.Stat(resolved)
		if err != nil || !fi.Mode().IsRegular() {
			continue
		}
		ext := strings.ToLower(filepath.Ext(resolved))
		if ext != ".js" && ext != ".mjs" && ext != ".cjs" {
			continue
		}
		wrapper := "#!/bin/sh\nset -eu\nSCRIPT=\"$0\"\n" +
			"while [ -L \"$SCRIPT\" ]; do\n" +
			"  LINK=$(readlink \"$SCRIPT\")\n" +
			"  case \"$LINK\" in /*) SCRIPT=\"$LINK\" ;; *) SCRIPT=\"$(dirname \"$SCRIPT\")/$LINK\" ;; esac\n" +
			"done\n" +
			"BIN_DIR=$(CDPATH= cd -- \"$(dirname -- \"$SCRIPT\")\" && pwd)\n" +
			"exec \"$BIN_DIR/node\" \"$BIN_DIR/../" + relSlash + "\" \"$@\"\n"
		if err := os.Remove(p); err != nil {
			return err
		}
		if err := os.WriteFile(p, []byte(wrapper), 0o755); err != nil {
			return err
		}
	}
	return nil
}
