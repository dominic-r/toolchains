package main

import (
	"debug/elf"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// rules holds what tip check enforces. An empty field skips its rule.
type rules struct {
	comment string // the compiler line every ELF file and archive must carry in .comment
	glibc   string // the newest GLIBC_ version an ELF executable or shared library may need
	minos   string // the minos every Mach-O file and archive member must have
}

// Shared libraries a Linux file may need without shipping them: glibc and standard Debian/Ubuntu runtime libs.
var glibcLibs = map[string]struct{}{
	"libc.so.6": {}, "libm.so.6": {}, "libpthread.so.0": {}, "libdl.so.2": {}, "librt.so.1": {}, "libresolv.so.2": {},
	"libgcc_s.so.1": {}, "libstdc++.so.6": {}, "libz.so.1": {}, "libssl.so.3": {}, "libcrypto.so.3": {},
	"libcurl.so.4": {}, "libexpat.so.1": {}, "libevent-2.1.so.7": {},
	"ld-linux-x86-64.so.2": {}, "ld-linux-aarch64.so.1": {},
}

var glibcVersion = regexp.MustCompile(`^GLIBC_([0-9]+(\.[0-9]+)+)$`)

func runCheck(args []string) int {
	var r rules
	fl := flag.NewFlagSet("check", flag.ExitOnError)
	fl.StringVar(&r.comment, "comment", "", "the only compiler line allowed in ELF .comment sections (empty: skip)")
	fl.StringVar(&r.glibc, "glibc", "", "the newest glibc version ELF executables and shared libraries may need (empty: skip)")
	fl.StringVar(&r.minos, "minos", "", "the macOS minimum every Mach-O file must have (empty: skip)")
	stamp := fl.String("stamp", "", "a file to create when every check passes, for Bazel validation actions")
	shippedRoot := fl.String("shipped-root", "", "optional archive root directory scanned for shipped shared libraries")
	_ = fl.Parse(args)
	if fl.NArg() == 0 {
		usage()
	}
	var problems []string
	for _, dir := range fl.Args() {
		p, err := checkWithShipped(dir, *shippedRoot, r)
		if err != nil {
			fmt.Fprintln(os.Stderr, "tip check:", err)
			return 1
		}
		problems = append(problems, p...)
	}
	for _, p := range problems {
		fmt.Fprintln(os.Stderr, "tip check: "+p)
	}
	if len(problems) > 0 {
		return 1
	}
	if *stamp != "" {
		if err := os.WriteFile(*stamp, nil, 0o644); err != nil {
			fmt.Fprintln(os.Stderr, "tip check:", err)
			return 1
		}
	}
	return 0
}

type checker struct {
	rules
	shipped  map[string]bool
	problems []string
	magicBuf [8]byte
	roots    map[string]*os.Root
}

func (c *checker) fail(name, format string, args ...any) {
	c.problems = append(c.problems, name+": "+fmt.Sprintf(format, args...))
}

const maxCachedRoots = 64

func (c *checker) openRoot(dir string) (*os.Root, error) {
	if r, ok := c.roots[dir]; ok {
		return r, nil
	}
	if len(c.roots) >= maxCachedRoots {
		c.closeRoots()
	}
	r, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	c.roots[dir] = r
	return r, nil
}

func (c *checker) closeRoots() {
	for k, r := range c.roots {
		_ = r.Close()
		delete(c.roots, k)
	}
}

type checkedEntry struct {
	name     string
	realPath string
}

// check returns one line per rule that a file under dir breaks.
func check(dir string, r rules) ([]string, error) {
	return checkWithShipped(dir, "", r)
}

func checkWithShipped(dir, shippedRoot string, r rules) ([]string, error) {
	c := &checker{rules: r, shipped: map[string]bool{}, roots: map[string]*os.Root{}}
	defer c.closeRoots()
	if shippedRoot != "" {
		if err := walk(shippedRoot, func(_, _ string, d fs.DirEntry, _ bool) {
			c.shipped[d.Name()] = true
		}); err != nil {
			return nil, err
		}
	}
	var files []checkedEntry
	err := walk(dir, func(rel, realPath string, d fs.DirEntry, isRegular bool) {
		c.shipped[d.Name()] = true
		if isRegular {
			files = append(files, checkedEntry{name: rel, realPath: realPath})
		}
	})
	if err != nil {
		return nil, err
	}

	found := false
	for _, entry := range files {
		ok, err := c.checkFile(entry.realPath, entry.name)
		if err != nil {
			c.fail(entry.name, "%v", err)
		}
		found = found || ok
	}
	if !found {
		c.fail(dir, "no ELF, Mach-O, ar or WebAssembly file to check")
	}
	return c.problems, nil
}

const maxWalkDepth = 64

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

// walk descends into symlinked directories staged by Bazel actions while
// rejecting cycles, excessive depth, sensitive host paths, and escapes out of
// any dereferenced directory root.
func walk(dir string, fn func(rel, realPath string, d fs.DirEntry, isRegular bool)) error {
	resolved, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return err
	}
	if isForbiddenSymlinkTarget(resolved) {
		return fmt.Errorf("walk root %s targets forbidden host path %s", dir, resolved)
	}
	return walkBounded(resolved, "", "", map[string]bool{resolved: true}, 0, fn)
}

func walkBounded(realDir, logicalPrefix, confinedRoot string, visited map[string]bool, depth int, fn func(rel, realPath string, d fs.DirEntry, isRegular bool)) error {
	if depth > maxWalkDepth {
		return fmt.Errorf("walk exceeded maximum symlink depth at %s", realDir)
	}
	return filepath.WalkDir(realDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, rerr := filepath.Rel(realDir, path)
		if rerr != nil {
			return rerr
		}
		logical := rel
		if logicalPrefix != "" {
			logical = filepath.Join(logicalPrefix, rel)
		}
		if d.Type().IsRegular() {
			fn(logical, path, d, true)
			return nil
		}
		if d.Type()&fs.ModeSymlink != 0 {
			realPath, serr := filepath.EvalSymlinks(path)
			if serr != nil {
				return nil
			}
			if isForbiddenSymlinkTarget(realPath) {
				return fmt.Errorf("symlink %s targets forbidden host path %s", path, realPath)
			}
			if confinedRoot != "" {
				cRel, relErr := filepath.Rel(confinedRoot, realPath)
				if relErr != nil || cRel == ".." || strings.HasPrefix(cRel, ".."+string(filepath.Separator)) {
					return fmt.Errorf("symlink %s escapes root %s", path, confinedRoot)
				}
			}
			fi, statErr := os.Stat(realPath)
			if statErr != nil {
				return nil
			}
			if fi.IsDir() {
				if visited[realPath] {
					return fmt.Errorf("symlink cycle detected at %s", path)
				}
				visited[realPath] = true
				defer delete(visited, realPath)
				nextRoot := confinedRoot
				if nextRoot == "" {
					nextRoot = realPath
				}
				return walkBounded(realPath, logical, nextRoot, visited, depth+1, fn)
			}
			fn(logical, realPath, d, fi.Mode().IsRegular())
			return nil
		}
		fn(logical, path, d, false)
		return nil
	})
}

func (c *checker) checkFile(realPath, name string) (bool, error) {
	if isForbiddenSymlinkTarget(realPath) {
		return false, fmt.Errorf("refusing to read forbidden host path %s", realPath)
	}
	root, err := c.openRoot(filepath.Dir(realPath))
	if err != nil {
		return false, err
	}
	f, err := root.Open(filepath.Base(realPath))
	if err != nil {
		return false, err
	}
	defer f.Close()

	switch magic(f, &c.magicBuf) {
	case "elf":
		ef, err := elf.NewFile(f)
		if err != nil {
			return true, err
		}
		comments, err := elfComments(ef)
		if err != nil {
			return true, err
		}
		c.checkComments(name, comments)
		return true, c.checkLinking(name, ef)
	case "macho":
		if parts, ok := fatArchives(f, &c.magicBuf); ok {
			var members []*io.SectionReader
			for _, s := range parts {
				m, err := arMembers(s, s.Size())
				if err != nil {
					return true, err
				}
				members = append(members, m...)
			}
			return true, c.checkMembers(name, members)
		}
		minos, err := machoMinos(f)
		if err != nil {
			return true, err
		}
		c.checkMinos(name, minos)
		return true, nil
	case "ar":
		fi, err := f.Stat()
		if err != nil {
			return false, err
		}
		return true, c.checkArchive(name, f, fi.Size())
	case "wasm":
		return true, nil
	}
	return false, nil
}

const maxCommentBytes = 1 << 20

func elfComments(f *elf.File) ([]string, error) {
	s := f.Section(".comment")
	if s == nil {
		return nil, nil
	}
	if s.Size > maxCommentBytes {
		return nil, fmt.Errorf(".comment section size %d exceeds %d byte limit", s.Size, maxCommentBytes)
	}
	data, err := io.ReadAll(io.LimitReader(s.Open(), maxCommentBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxCommentBytes {
		return nil, fmt.Errorf(".comment section exceeds %d byte limit", maxCommentBytes)
	}
	var out []string
	for _, line := range strings.Split(string(data), "\x00") {
		if line = strings.TrimRight(line, " "); line != "" {
			out = append(out, line)
		}
	}
	return out, nil
}

func (c *checker) checkComments(name string, comments []string) {
	if c.comment == "" {
		return
	}
	slices.Sort(comments)
	seen := false
	for _, line := range slices.Compact(comments) {
		switch {
		case line == c.comment:
			seen = true
		case strings.HasPrefix(line, "Linker: LLD "):
		default:
			c.fail(name, "built by '%s', not '%s'", line, c.comment)
		}
	}
	if !seen {
		c.fail(name, "no object carries '%s'", c.comment)
	}
}

func (c *checker) checkLinking(name string, f *elf.File) error {
	if f.Type != elf.ET_EXEC && f.Type != elf.ET_DYN {
		return nil
	}
	if c.glibc != "" && f.SectionByType(elf.SHT_GNU_VERNEED) != nil {
		needs, err := f.DynamicVersionNeeds()
		if err != nil {
			return err
		}
		var versions []string
		for _, n := range needs {
			for _, d := range n.Needs {
				if m := glibcVersion.FindStringSubmatch(d.Dep); m != nil {
					versions = append(versions, m[1])
				}
			}
		}
		slices.SortFunc(versions, compareVersions)
		for _, v := range slices.Compact(versions) {
			if compareVersions(v, c.glibc) > 0 {
				c.fail(name, "needs GLIBC_%s, newer than %s", v, c.glibc)
			}
		}
	}
	libs, err := f.ImportedLibraries()
	if err != nil {
		return err
	}
	for _, lib := range libs {
		if _, ok := glibcLibs[lib]; !ok && !c.shipped[lib] {
			c.fail(name, "needs %s, which is neither glibc's nor shipped", lib)
		}
	}
	return nil
}
