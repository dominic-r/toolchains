package main

import (
	"bytes"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

var (
	safeNodeRelRe = regexp.MustCompile(`^[A-Za-z0-9/._-]+$`)
	hostLibDirs   = []string{"/lib/x86_64-linux-gnu", "/usr/lib/x86_64-linux-gnu", "/lib64", "/usr/lib64"}
)

func applyPostInstall(stage string, spec *nativeSpec) error {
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
	return nil
}

func bundleSharedLibs(stage string, libs []string) error {
	libDir := filepath.Join(stage, "lib")
	if err := os.MkdirAll(libDir, 0o755); err != nil {
		return err
	}
	for _, lib := range libs {
		if err := validateSingleName("bundle_shared_libs", lib); err != nil {
			return err
		}
		found := false
		for _, dir := range hostLibDirs {
			cand := filepath.Join(dir, lib)
			realPath, err := filepath.EvalSymlinks(cand)
			if err != nil {
				continue
			}
			if isForbiddenSymlinkTarget(realPath) {
				return fmt.Errorf("shared library %s resolves to forbidden path %s", cand, realPath)
			}
			if err := installFile(realPath, filepath.Join(libDir, lib), 0o755); err != nil {
				return err
			}
			found = true
			break
		}
		if !found {
			return fmt.Errorf("shared library %s not found on host", lib)
		}
	}
	return nil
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
