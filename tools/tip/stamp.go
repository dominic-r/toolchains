package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"regexp"
	"strings"
	"time"
)

var (
	stampTargetPattern = regexp.MustCompile(`^[a-z][a-z0-9._-]{0,63}$`)
	stampDatePattern   = regexp.MustCompile(`^[0-9]{8}$`)
	stampCLPattern     = regexp.MustCompile(`^(?:cl/)?([1-9][0-9]*)$`)
	stampHexPattern    = regexp.MustCompile(`^[0-9a-f]{7,64}$`)
)

// BuildStamp holds Google-style CL and release metadata stamped into every d5toolchains archive.
type BuildStamp struct {
	Target   string `json:"target"`
	Upstream string `json:"upstream"`
	Release  string `json:"release"`
	Version  string `json:"version"`
	Tag      string `json:"tag"`
	CL       string `json:"cl"`
	Rev      string `json:"rev"`
}

func runStamp(args []string) int {
	fl := flag.NewFlagSet("stamp", flag.ContinueOnError)
	target := fl.String("target", "", "active target name (buf, go, lean, mpfr, protoc, quickjs, restic, tesseract)")
	upstream := fl.String("upstream", "", "upstream version or release tag (e.g. v1.76.0, go1.28.99)")
	upstreamSHA := fl.String("upstream-sha", "", "optional upstream commit SHA for -g<short> suffix")
	cl := fl.String("cl", "", "Gerrit CL number (e.g. 169123 or cl/169123)")
	rev := fl.String("rev", "", "monorepo git commit SHA")
	date := fl.String("date", time.Now().UTC().Format("20060102"), "UTC date YYYYMMDD")
	seq := fl.Int("seq", 1, "daily release sequence number (>= 1)")
	asJSON := fl.Bool("json", false, "emit JSON instead of key=value lines")
	if err := fl.Parse(args); err != nil {
		return 2
	}
	st, err := buildStamp(*target, *upstream, *upstreamSHA, *cl, *rev, *date, *seq)
	if err != nil {
		fmt.Fprintln(os.Stderr, "tip stamp:", err)
		return 1
	}
	if *asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(st)
		return 0
	}
	fmt.Printf("release=%s\nversion=%s\ntag=%s\ncl=%s\nrev=%s\n", st.Release, st.Version, st.Tag, st.CL, st.Rev)
	return 0
}

// buildStamp produces a deterministic d5 release/version/tag stamp with Google-style CL metadata.
func buildStamp(target, upstream, upstreamSHA, cl, rev, date string, seq int) (BuildStamp, error) {
	if target == "" || upstream == "" {
		return BuildStamp{}, errors.New("--target and --upstream are required")
	}
	if !stampTargetPattern.MatchString(target) {
		return BuildStamp{}, fmt.Errorf("invalid --target %q: want lowercase identifier", target)
	}
	if !stampDatePattern.MatchString(date) {
		return BuildStamp{}, fmt.Errorf("invalid --date %q: want YYYYMMDD", date)
	}
	if seq < 1 {
		return BuildStamp{}, fmt.Errorf("invalid --seq %d: must be >= 1", seq)
	}
	clNorm, err := normalizeCL(cl)
	if err != nil {
		return BuildStamp{}, err
	}
	revNorm, err := normalizeRev(rev)
	if err != nil {
		return BuildStamp{}, err
	}
	release := fmt.Sprintf("r%s.%d", date, seq)
	d5Stamp := fmt.Sprintf("d5.%s.%d", date, seq)

	var version string
	if target == "go" {
		version = fmt.Sprintf("%s-%s", upstream, d5Stamp)
	} else {
		version = fmt.Sprintf("%s-%s-%s", target, upstream, d5Stamp)
	}
	tag := version
	if upstreamSHA != "" {
		sha := strings.ToLower(strings.TrimSpace(upstreamSHA))
		if !stampHexPattern.MatchString(sha) {
			return BuildStamp{}, fmt.Errorf("invalid --upstream-sha %q", upstreamSHA)
		}
		if len(sha) > 9 {
			sha = sha[:9]
		}
		tag = version + "-g" + sha
	}
	return BuildStamp{
		Target:   target,
		Upstream: upstream,
		Release:  release,
		Version:  version,
		Tag:      tag,
		CL:       clNorm,
		Rev:      revNorm,
	}, nil
}

func normalizeCL(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" || s == "local" {
		return "local", nil
	}
	m := stampCLPattern.FindStringSubmatch(s)
	if m == nil {
		return "", fmt.Errorf("invalid --cl %q: want numeric CL or cl/<N>", raw)
	}
	return "cl/" + m[1], nil
}

func normalizeRev(raw string) (string, error) {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" || s == "dirty" {
		return "dirty", nil
	}
	if !stampHexPattern.MatchString(s) {
		return "", fmt.Errorf("invalid --rev %q: want 7-64 lowercase hex chars", raw)
	}
	return s, nil
}
