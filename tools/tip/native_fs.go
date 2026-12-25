package main

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

func (nc *nativeEnv) stageSrc() (string, error) {
	dst := filepath.Join(nc.work, "src")
	if err := copyTree(nc.src, dst); err != nil {
		return "", err
	}
	for _, f := range []string{"BUILD.bazel", "BUILD", "WORKSPACE", "commit.bzl"} {
		_ = os.Remove(filepath.Join(dst, f))
	}
	return dst, nil
}

func finishOut(srcDir, dstDir string) error {
	if err := os.RemoveAll(dstDir); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(dstDir), 0o755); err != nil {
		return err
	}
	if err := os.Rename(srcDir, dstDir); err == nil {
		return nil
	}
	return copyTreePreserveLinks(srcDir, dstDir)
}

func copyTreePreserveLinks(src, dst string) error {
	return filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if d.Type()&fs.ModeSymlink != 0 {
			link, err := os.Readlink(path)
			if err != nil {
				return err
			}
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return err
			}
			return os.Symlink(link, target)
		}
		fi, err := d.Info()
		if err != nil {
			return err
		}
		if fi.IsDir() {
			return os.MkdirAll(target, fi.Mode().Perm()|0o700)
		}
		if !fi.Mode().IsRegular() {
			return fmt.Errorf("refusing to copy non-regular file %s", path)
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		return copyFile(path, target, fi.Mode().Perm())
	})
}

func validateRelPath(field, rel string) error {
	if rel == "" || !filepath.IsLocal(rel) || rel == "." || strings.Contains(rel, `\`) {
		return fmt.Errorf("%s: unsafe relative path %q", field, rel)
	}
	for _, seg := range strings.Split(rel, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return fmt.Errorf("%s: unsafe relative path %q", field, rel)
		}
	}
	return nil
}

func validateSingleName(field, name string) error {
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, `/\`) {
		return fmt.Errorf("%s: invalid single filename %q", field, name)
	}
	return nil
}

func installFile(src, dst string, mode fs.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	root, err := os.OpenRoot(filepath.Dir(src))
	if err != nil {
		return err
	}
	defer root.Close()
	in, err := root.Open(filepath.Base(src))
	if err != nil {
		return err
	}
	defer in.Close()
	fi, err := in.Stat()
	if err != nil {
		return err
	}
	if !fi.Mode().IsRegular() {
		return fmt.Errorf("installFile: %s is not a regular file", src)
	}
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, mode)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	if err := out.Chmod(mode); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}

func stageFileMap(srcRoot, dstRoot string, files map[string]string, mode os.FileMode, optional bool) error {
	for _, srcRel := range sortedKeys(files) {
		dstRel := files[srcRel]
		if err := validateRelPath("stage source", srcRel); err != nil {
			return err
		}
		if err := validateRelPath("stage dest", dstRel); err != nil {
			return err
		}
		fullSrc := filepath.Join(srcRoot, srcRel)
		if optional {
			if fi, err := os.Stat(fullSrc); err != nil || fi.IsDir() {
				continue
			}
		}
		if err := installFile(fullSrc, filepath.Join(dstRoot, dstRel), mode); err != nil {
			return err
		}
	}
	return nil
}

func expandTokens(s string, tokens map[string]string) (string, error) {
	out := s
	for k, v := range tokens {
		if strings.Contains(out, k) {
			if v == "" {
				return "", fmt.Errorf("token %s expanded to empty value in %q", k, s)
			}
			out = strings.ReplaceAll(out, k, v)
		}
	}
	if strings.Contains(out, "{") && strings.Contains(out, "}") {
		for _, bad := range []string{"{TIP_RELEASE}", "{PRECOMPILE_OBJ}", "{JOBS}"} {
			if strings.Contains(out, bad) {
				return "", errors.New("unresolved token " + bad)
			}
		}
		if idx := strings.Index(out, "{DEP:"); idx >= 0 {
			return "", fmt.Errorf("unresolved dependency token in %q", out[idx:])
		}
	}
	return out, nil
}

func envLookup(env []string, key string) string {
	prefix := key + "="
	for i := len(env) - 1; i >= 0; i-- {
		if strings.HasPrefix(env[i], prefix) {
			return env[i][len(prefix):]
		}
	}
	return ""
}

func prependEnvSpace(env []string, key, prefix string) []string {
	if cur := strings.TrimSpace(envLookup(env, key)); cur != "" {
		return withEnvOverride(env, key, prefix+" "+cur)
	}
	return withEnvOverride(env, key, prefix)
}

func prependEnvList(env []string, key string, items []string) []string {
	val := strings.Join(items, string(os.PathListSeparator))
	if cur := envLookup(env, key); cur != "" {
		val += string(os.PathListSeparator) + cur
	}
	return withEnvOverride(env, key, val)
}
