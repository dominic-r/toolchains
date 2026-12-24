package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
)

func runGoMake(args []string) int {
	fl := flag.NewFlagSet("go-make", flag.ExitOnError)
	bootstrap := fl.String("bootstrap", "", "the Go to build Go with (GOROOT_BOOTSTRAP)")
	src := fl.String("src", "", "the Go source tree")
	version := fl.String("version", "", "VERSION file first line; go-dev stands for go1.<N>.99-d5.dev")
	goexperiment := fl.String("goexperiment", "", "GOEXPERIMENT enabled by default")
	cl := fl.String("cl", "local", "Gerrit CL stamp (e.g. cl/169123)")
	rev := fl.String("rev", "dirty", "monorepo git commit SHA")
	cacheDir := fl.String("cache-dir", "", "optional persistent Local SSD native cache root")
	goos := fl.String("goos", "", "GOOS the toolchain runs on")
	goarch := fl.String("goarch", "", "GOARCH the toolchain runs on")
	out := fl.String("out", "", "the directory to write the toolchain (GOROOT) to")
	_ = fl.Parse(args)
	if fl.NArg() != 0 || *bootstrap == "" || *src == "" || *version == "" || *goos == "" || *goarch == "" || *out == "" {
		usage()
	}
	if err := goMake(*bootstrap, *src, *version, *goexperiment, *cl, *rev, *cacheDir, *goos, *goarch, *out); err != nil {
		fmt.Fprintln(os.Stderr, "tip go-make:", err)
		return 1
	}
	return 0
}

// goMake builds Go from source into out with cgo off by default, Google-style CL stamp metadata,
// and optional persistent Local SSD GOCACHE reuse.
func goMake(bootstrap, src, version, goexperiment, cl, rev, cacheDir, goos, goarch, out string) error {
	bootstrap, err := filepath.Abs(bootstrap)
	if err != nil {
		return err
	}
	if out, err = filepath.Abs(out); err != nil {
		return err
	}
	if err := copyTree(src, out); err != nil {
		return err
	}
	if version == "go-dev" {
		if version, err = devVersion(out); err != nil {
			return err
		}
	}
	if err := writeGoVersionFiles(out, version, cl, rev); err != nil {
		return err
	}

	work, err := os.MkdirTemp("", "tip-go-make-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(work)
	env, err := goEnv(work, out, cacheDir)
	if err != nil {
		return err
	}
	env = append(env, "GOFLAGS=")
	srcDir := filepath.Join(out, "src")
	run := func(set []string, name string, args ...string) error {
		cmd := exec.Command(name, args...)
		cmd.Dir = srcDir
		cmd.Env = slices.Concat(env, set)
		cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("%s %s: %w", name, strings.Join(args, " "), err)
		}
		return nil
	}

	dist := filepath.Join(srcDir, "cmd", "dist", "dist")
	bootstrapEnv := []string{"GOROOT=" + bootstrap, "GO111MODULE=off", "GOOS=", "GOARCH=", "GOEXPERIMENT=", "GOWASM="}
	if err := run(bootstrapEnv, filepath.Join(bootstrap, "bin", "go"), "build", "-o", dist, "./cmd/dist"); err != nil {
		return err
	}
	shims := filepath.Join(work, "shims")
	self, err := os.Executable()
	if err != nil {
		return err
	}
	if err := os.Mkdir(shims, 0o755); err != nil {
		return err
	}
	if err := os.Symlink(self, filepath.Join(shims, "uname")); err != nil {
		return err
	}
	env = append(env, "GOROOT_BOOTSTRAP="+bootstrap, "GOEXPERIMENT="+goexperiment,
		"PATH="+filepath.Join(out, "bin")+string(os.PathListSeparator)+shims)
	if err := run(nil, dist, "bootstrap", "-a"); err != nil {
		return err
	}
	if err := os.Remove(dist); err != nil {
		return err
	}
	goBin := filepath.Join(out, "bin", "go")
	if err := run(nil, goBin, "version"); err != nil {
		return err
	}

	platform := goos + "_" + goarch
	if goos != runtime.GOOS || goarch != runtime.GOARCH {
		if err := run([]string{"GOOS=" + goos, "GOARCH=" + goarch}, goBin, "install", "cmd"); err != nil {
			return err
		}
		cross := filepath.Join(out, "bin", platform)
		entries, err := os.ReadDir(cross)
		if err != nil {
			return err
		}
		for _, e := range entries {
			if err := os.Rename(filepath.Join(cross, e.Name()), filepath.Join(out, "bin", e.Name())); err != nil {
				return err
			}
		}
	}
	return prune(out, platform)
}

// writeGoVersionFiles writes Go's VERSION file (line 1 strictly Go-compatible) and a companion
// D5_BUILD_STAMP recording the Google-style Gerrit CL and monorepo revision.
func writeGoVersionFiles(goroot, version, cl, rev string) error {
	if err := os.WriteFile(filepath.Join(goroot, "VERSION"), []byte(version+"\n"), 0o644); err != nil {
		return err
	}
	stamp := fmt.Sprintf("version=%s\ncl=%s\nrev=%s\n", version, cl, rev)
	return os.WriteFile(filepath.Join(goroot, "D5_BUILD_STAMP"), []byte(stamp), 0o644)
}

func prune(goroot, platform string) error {
	var remove []string
	for _, dir := range []string{"bin", filepath.Join("pkg", "tool")} {
		entries, err := os.ReadDir(filepath.Join(goroot, dir))
		if err != nil {
			return err
		}
		for _, e := range entries {
			if strings.Contains(e.Name(), "_") && (dir == "bin" || e.Name() != platform) {
				remove = append(remove, filepath.Join(goroot, dir, e.Name()))
			}
		}
	}
	for _, p := range remove {
		if err := os.RemoveAll(p); err != nil {
			return err
		}
	}
	return nil
}

var goVersionConst = regexp.MustCompile(`(?m)^const Version = ([0-9]+)$`)

func devVersion(goroot string) (string, error) {
	data, err := os.ReadFile(filepath.Join(goroot, "src", "internal", "goversion", "goversion.go"))
	if err != nil {
		return "", err
	}
	m := goVersionConst.FindSubmatch(data)
	if m == nil {
		return "", errors.New("src/internal/goversion/goversion.go has no `const Version = N`")
	}
	return fmt.Sprintf("go1.%s.99-d5.dev", m[1]), nil
}

func unameShim() {
	fmt.Println(runtime.GOARCH)
}
