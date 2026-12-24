package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestPrune(t *testing.T) {
	goroot := t.TempDir()
	writeFiles(t, goroot, map[string]string{
		"bin/go":                        "",
		"bin/gofmt":                     "",
		"bin/linux_amd64/go":            "",
		"pkg/include/textflag.h":        "",
		"pkg/tool/darwin_arm64/compile": "",
		"pkg/tool/linux_amd64/compile":  "",
		"src/cmd/go/main.go":            "",
	})
	if err := prune(goroot, "darwin_arm64"); err != nil {
		t.Fatal(err)
	}
	var got []string
	_ = filepath.WalkDir(goroot, func(path string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			rel, _ := filepath.Rel(goroot, path)
			got = append(got, rel)
		}
		return nil
	})
	slices.Sort(got)
	want := "bin/go bin/gofmt pkg/include/textflag.h pkg/tool/darwin_arm64/compile src/cmd/go/main.go"
	if strings.Join(got, " ") != want {
		t.Errorf("left %v, want %s", got, want)
	}
}

func TestDevVersionAndStampFiles(t *testing.T) {
	goroot := t.TempDir()
	writeFiles(t, goroot, map[string]string{
		"src/internal/goversion/goversion.go": "package goversion\n\nconst Version = 28\n",
	})
	got, err := devVersion(goroot)
	if err != nil || got != "go1.28.99-d5.dev" {
		t.Fatalf("devVersion = %q, %v; want go1.28.99-d5.dev", got, err)
	}
	if err := writeGoVersionFiles(goroot, "go1.28.99-d5.20261219.1", "cl/169420", "a7fa3bf79"); err != nil {
		t.Fatal(err)
	}
	ver, _ := os.ReadFile(filepath.Join(goroot, "VERSION"))
	if string(ver) != "go1.28.99-d5.20261219.1\n" {
		t.Errorf("VERSION = %q", ver)
	}
	stamp, _ := os.ReadFile(filepath.Join(goroot, "D5_BUILD_STAMP"))
	if !strings.Contains(string(stamp), "cl=cl/169420") || !strings.Contains(string(stamp), "rev=a7fa3bf79") {
		t.Errorf("D5_BUILD_STAMP = %q", stamp)
	}
}
