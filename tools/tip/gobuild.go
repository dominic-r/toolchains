package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

func runGoBuild(args []string) int {
	fl := flag.NewFlagSet("go-build", flag.ExitOnError)
	goroot := fl.String("goroot", "", "the Go SDK to build with")
	src := fl.String("src", "", "the module's root directory")
	goos := fl.String("goos", "", "GOOS to build for")
	goarch := fl.String("goarch", "", "GOARCH to build for")
	ldflags := fl.String("ldflags", "", "go build -ldflags")
	cacheDir := fl.String("cache-dir", "", "optional persistent native cache root for GOCACHE and GOMODCACHE")
	out := fl.String("out", "", "the executable to write")
	_ = fl.Parse(args)
	if fl.NArg() != 1 || *goroot == "" || *src == "" || *goos == "" || *goarch == "" || *out == "" {
		usage()
	}
	if err := goBuild(*goroot, *src, *goos, *goarch, *ldflags, *cacheDir, *out, fl.Arg(0)); err != nil {
		fmt.Fprintln(os.Stderr, "tip go-build:", err)
		return 1
	}
	return 0
}

// goBuild runs `go build -trimpath` of pkg in a copy of the module at src, for goos/goarch with cgo off.
// When cacheDir is non-empty (on Spot NVMe Local SSD), GOCACHE and GOMODCACHE are reused across builds.
func goBuild(goroot, src, goos, goarch, ldflags, cacheDir, out, pkg string) error {
	goroot, err := filepath.Abs(goroot)
	if err != nil {
		return err
	}
	if out, err = filepath.Abs(out); err != nil {
		return err
	}
	work, err := os.MkdirTemp("", "tip-go-build-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(work)

	dir := filepath.Join(work, "src")
	if err := copyTree(src, dir); err != nil {
		return err
	}
	env, err := goEnv(work, goroot, cacheDir)
	if err != nil {
		return err
	}
	cmd := exec.Command(filepath.Join(goroot, "bin", "go"), "build", "-trimpath", "-ldflags="+ldflags, "-o", out, pkg)
	cmd.Dir = dir
	cmd.Env = append(env, "GOOS="+goos, "GOARCH="+goarch)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	return cmd.Run()
}

// goEnv returns the isolated Go environment with optional shared Local SSD GOCACHE and GOMODCACHE.
func goEnv(work, goroot, cacheDir string) ([]string, error) {
	env := []string{
		"GOROOT=" + goroot,
		"GOTOOLCHAIN=local",
		"GOENV=off",
		"GOFLAGS=-modcacherw",
		"CGO_ENABLED=0",
	}
	for _, d := range []string{"HOME", "GOPATH", "TMPDIR"} {
		p := filepath.Join(work, d)
		if err := os.MkdirAll(p, 0o755); err != nil {
			return nil, err
		}
		env = append(env, d+"="+p)
	}
	cacheBase := work
	if cacheDir != "" {
		abs, err := filepath.Abs(cacheDir)
		if err != nil {
			return nil, err
		}
		cacheBase = abs
	}
	for _, d := range []string{"GOCACHE", "GOMODCACHE"} {
		p := filepath.Join(cacheBase, strings.ToLower(d))
		if cacheDir == "" {
			p = filepath.Join(work, d)
		}
		if err := os.MkdirAll(p, 0o755); err != nil {
			return nil, err
		}
		env = append(env, d+"="+p)
	}
	return env, nil
}

const maxCopyTreeDepth = 64

var forbiddenSymlinkPrefixes = []string{
	"/etc", "/proc", "/sys", "/dev", "/root", "/run",
	"/var/run", "/private/etc", "/private/var/run",
}

func isForbiddenSymlinkTarget(realPath string) bool {
	clean := filepath.Clean(realPath)
	for _, prefix := range forbiddenSymlinkPrefixes {
		if clean == prefix || strings.HasPrefix(clean, prefix+string(filepath.Separator)) {
			return true
		}
	}
	return false
}

// copyTree copies files under src to dst, materializing Bazel's symlink forest while guarding
// against symlink directory cycles, non-regular special files, sensitive host paths, and
// escapes out of any dereferenced upstream directory tree.
func copyTree(src, dst string) error {
	resolved, err := filepath.EvalSymlinks(src)
	if err != nil {
		return err
	}
	return copyTreeBounded(resolved, dst, "", map[string]bool{resolved: true}, 0)
}

func copyTreeBounded(src, dst, confinedRoot string, visited map[string]bool, depth int) error {
	if depth > maxCopyTreeDepth {
		return fmt.Errorf("copyTree exceeded maximum directory depth at %s", src)
	}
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
			realPath, err := filepath.EvalSymlinks(path)
			if err != nil {
				if errors.Is(err, os.ErrNotExist) {
					return nil
				}
				return err
			}
			if isForbiddenSymlinkTarget(realPath) {
				return fmt.Errorf("symlink %s targets forbidden host path %s", path, realPath)
			}
			if confinedRoot != "" {
				relToRoot, err := filepath.Rel(confinedRoot, realPath)
				if err != nil || relToRoot == ".." || strings.HasPrefix(relToRoot, ".."+string(filepath.Separator)) {
					return fmt.Errorf("symlink %s escapes source root %s", path, confinedRoot)
				}
			}
			root, err := os.OpenRoot(filepath.Dir(realPath))
			if err != nil {
				return err
			}
			f, err := root.Open(filepath.Base(realPath))
			_ = root.Close()
			if err != nil {
				return err
			}
			fi, err := f.Stat()
			if err != nil {
				_ = f.Close()
				return err
			}
			if fi.IsDir() {
				_ = f.Close()
				if visited[realPath] {
					return fmt.Errorf("symlink cycle detected at %s", path)
				}
				if err := os.MkdirAll(target, 0o755); err != nil {
					return err
				}
				visited[realPath] = true
				defer delete(visited, realPath)
				nextRoot := confinedRoot
				if nextRoot == "" {
					if relToSrc, rerr := filepath.Rel(src, realPath); rerr == nil && relToSrc != ".." && !strings.HasPrefix(relToSrc, ".."+string(filepath.Separator)) {
						nextRoot = src
					} else {
						nextRoot = realPath
					}
				}
				return copyTreeBounded(realPath, target, nextRoot, visited, depth+1)
			}
			if !fi.Mode().IsRegular() {
				_ = f.Close()
				return fmt.Errorf("refusing to copy non-regular symlink target %s", path)
			}
			err = copyFileFrom(f, target, fi.Mode().Perm()|0o200)
			_ = f.Close()
			return err
		}
		fi, err := os.Lstat(path)
		if err != nil {
			return err
		}
		if fi.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		if !fi.Mode().IsRegular() {
			return fmt.Errorf("refusing to copy non-regular file %s", path)
		}
		return copyFile(path, target, fi.Mode().Perm()|0o200)
	})
}

func copyFile(src, dst string, perm fs.FileMode) error {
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
		return fmt.Errorf("refusing to copy non-regular file %s", src)
	}
	return copyFileFrom(in, dst, perm)
}

func copyFileFrom(in io.Reader, dst string, perm fs.FileMode) error {
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, perm)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}
