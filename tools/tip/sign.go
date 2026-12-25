package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

const (
	signManifestPath = "/v1internal/d5.signing.v1internal.SigningService/SignManifest"
	xssiPrefix       = ")]}'\n"
)

var (
	stampPattern    = regexp.MustCompile(`-d5\.([0-9]{8})\.([1-9][0-9]*)(?:-|$)`)
	platformPattern = regexp.MustCompile(`^[a-z0-9]+-[a-z0-9_]+$`)
)

type signArtifact struct {
	Product  string `json:"product"`
	File     string `json:"file"`
	Platform string `json:"platform"`
	SHA256   string `json:"sha256"`
}

type signManifestRequest struct {
	Release   string         `json:"release"`
	Commit    string         `json:"commit"`
	RunID     string         `json:"runId"`
	Artifacts []signArtifact `json:"artifacts"`
	Key       string         `json:"key,omitempty"`
}

type signManifestResponse struct {
	ManifestEnvelope []byte `json:"manifestEnvelope"`
}

type signedManifest struct {
	Release   string `json:"release"`
	Commit    string `json:"commit"`
	RunID     string `json:"run_id"`
	Artifacts []struct {
		Product  string `json:"product"`
		File     string `json:"file"`
		Platform string `json:"platform"`
		SHA256   string `json:"sha256"`
	} `json:"artifacts"`
}

type signOptions struct {
	Server    string
	Tag       string
	Out       string
	Product   string
	Commit    string
	RunID     string
	TokenFile string
	Platforms platformFlag
}

type platformFlag []struct{ glob, platform string }

func (p *platformFlag) String() string { return "" }

func (p *platformFlag) Set(v string) error {
	glob, platform, ok := strings.Cut(v, "=")
	if !ok || glob == "" || !platformPattern.MatchString(platform) {
		return fmt.Errorf("--platform %q: give GLOB=OS-ARCH", v)
	}
	if _, err := filepath.Match(glob, ""); err != nil {
		return fmt.Errorf("--platform %q: %w", v, err)
	}
	*p = append(*p, struct{ glob, platform string }{glob, platform})
	return nil
}

func runSign(args []string) int {
	var o signOptions
	fl := flag.NewFlagSet("sign", flag.ExitOnError)
	fl.StringVar(&o.Server, "server", "https://signing.d5apis.ca", "signing service base URL")
	fl.StringVar(&o.Tag, "tag", "", "the release's tag, holding its d5.YYYYMMDD.N stamp")
	fl.StringVar(&o.Out, "out", "", "where to write the signed manifest")
	fl.StringVar(&o.Product, "product", "", "product name (e.g. tip-go)")
	fl.StringVar(&o.Commit, "commit", "", "monorepo commit SHA")
	fl.StringVar(&o.RunID, "run-id", "", "Spot build run ID (<id>/<attempt>)")
	fl.StringVar(&o.TokenFile, "token-file", "", "owner-only file holding the Spot signing bearer key")
	fl.Var(&o.Platforms, "platform", "GLOB=OS-ARCH for files without .<os>-<arch>.tar.gz; repeatable")
	_ = fl.Parse(args)
	if fl.NArg() == 0 || o.Tag == "" || o.Out == "" {
		usage()
	}
	if err := sign(o, fl.Args()); err != nil {
		fmt.Fprintln(os.Stderr, "tip sign:", err)
		return 1
	}
	return 0
}

func sign(o signOptions, files []string) error {
	req, err := manifestRequest(o, files)
	if err != nil {
		return err
	}
	token, err := signingToken(o.TokenFile)
	if err != nil {
		return err
	}
	resp, err := signManifest(o.Server, token, req)
	if err != nil {
		return err
	}
	if err := checkManifest(req, resp.ManifestEnvelope); err != nil {
		return err
	}
	return os.WriteFile(o.Out, resp.ManifestEnvelope, 0o644)
}

func manifestRequest(o signOptions, files []string) (signManifestRequest, error) {
	product := strings.TrimSpace(o.Product)
	if product == "" {
		return signManifestRequest{}, errors.New("--product is required")
	}
	m := stampPattern.FindStringSubmatch(o.Tag)
	if m == nil {
		return signManifestRequest{}, fmt.Errorf("tag %q has no -d5.YYYYMMDD.N stamp", o.Tag)
	}
	commit := strings.TrimSpace(o.Commit)
	runID := strings.TrimSpace(o.RunID)
	if commit == "" || runID == "" {
		return signManifestRequest{}, errors.New("--commit and --run-id are required")
	}
	req := signManifestRequest{
		Release: "r" + m[1] + "." + m[2],
		Commit:  commit,
		RunID:   runID,
	}
	seen := map[string]bool{}
	for _, path := range files {
		name := filepath.Base(path)
		if seen[name] {
			return signManifestRequest{}, fmt.Errorf("two files are named %s", name)
		}
		seen[name] = true
		platform, err := platformOf(name, o.Platforms)
		if err != nil {
			return signManifestRequest{}, err
		}
		sum, err := fileSHA256(path)
		if err != nil {
			return signManifestRequest{}, err
		}
		req.Artifacts = append(req.Artifacts, signArtifact{
			Product:  product,
			File:     name,
			Platform: platform,
			SHA256:   sum,
		})
	}
	return req, nil
}

func platformOf(name string, platforms platformFlag) (string, error) {
	for _, p := range platforms {
		if ok, _ := filepath.Match(p.glob, name); ok {
			return p.platform, nil
		}
	}
	words := strings.FieldsFunc(name, func(r rune) bool { return r == '.' || r == '-' })
	found := ""
	for i := 0; i+1 < len(words); i++ {
		goos, arch := words[i], words[i+1]
		if arch == "x64" {
			arch = "amd64"
		}
		if !slices.Contains([]string{"linux", "darwin", "wasi"}, goos) || !slices.Contains([]string{"amd64", "arm64", "wasm32"}, arch) {
			continue
		}
		if found != "" && found != goos+"-"+arch {
			return "", fmt.Errorf("%s names both %s and %s-%s; pass --platform for it", name, found, goos, arch)
		}
		found = goos + "-" + arch
	}
	if found == "" {
		return "", fmt.Errorf("%s names no .<os>-<arch>.; pass --platform for it", name)
	}
	return found, nil
}

func fileSHA256(path string) (string, error) {
	root, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return "", err
	}
	defer root.Close()
	f, err := root.Open(filepath.Base(path))
	if err != nil {
		return "", err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return "", err
	}
	if !fi.Mode().IsRegular() {
		return "", fmt.Errorf("%s is not a regular file", path)
	}
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func checkManifest(req signManifestRequest, envelope []byte) error {
	var m signedManifest
	if err := json.Unmarshal(envelope, &m); err != nil {
		return fmt.Errorf("SignManifest: the manifest envelope is not a manifest: %w", err)
	}
	if m.Release != req.Release || m.Commit != req.Commit || m.RunID != req.RunID {
		return fmt.Errorf("SignManifest's manifest metadata (%s, %s, %s) does not match request (%s, %s, %s)",
			m.Release, m.Commit, m.RunID, req.Release, req.Commit, req.RunID)
	}
	want := make(map[string]signArtifact, len(req.Artifacts))
	for _, a := range req.Artifacts {
		want[a.File] = a
	}
	seen := make(map[string]bool, len(req.Artifacts))
	for _, a := range m.Artifacts {
		exp, ok := want[a.File]
		if !ok || a.SHA256 != exp.SHA256 || a.Product != exp.Product || a.Platform != exp.Platform || seen[a.File] {
			return fmt.Errorf("SignManifest's manifest names %s (%s/%s, %s), which this release does not hold once",
				a.File, a.Product, a.Platform, a.SHA256)
		}
		seen[a.File] = true
	}
	if len(seen) != len(want) {
		var missing []string
		for f := range want {
			if !seen[f] {
				missing = append(missing, f)
			}
		}
		slices.Sort(missing)
		return fmt.Errorf("SignManifest's manifest leaves out %s", strings.Join(missing, ", "))
	}
	return nil
}
