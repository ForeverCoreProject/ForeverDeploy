// Package repo finds this checkout and reads what the tools read from it: env files and the realm list.
package repo

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"
)

// Module is this repository's Go module, which marks its root.
const Module = "github.com/ForeverCoreProject/ForeverDeploy"

// Root is the checkout the current directory is in: the nearest directory up from it whose go.mod is this module's.
func Root() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	if resolved, err := filepath.EvalSymlinks(dir); err == nil {
		dir = resolved
	}
	for {
		if text, err := os.ReadFile(filepath.Clean(filepath.Join(dir, "go.mod"))); err == nil {
			first, _, _ := strings.Cut(string(text), "\n")
			if strings.TrimSpace(first) == "module "+Module {
				return dir, nil
			}
		}
		up := filepath.Dir(dir)
		if up == dir {
			return "", errors.New("not in a ForeverDeploy checkout: run this from inside one")
		}
		dir = up
	}
}

// Resolve is pathlib's resolve(): the absolute path with every symbolic link in the part of it that exists followed.
func Resolve(path string) string {
	abs, err := filepath.Abs(path)
	if err != nil {
		return path
	}
	rest := ""
	for p := abs; ; p = filepath.Dir(p) {
		if resolved, err := filepath.EvalSymlinks(p); err == nil {
			return filepath.Join(resolved, rest)
		}
		if filepath.Dir(p) == p {
			return abs
		}
		rest = filepath.Join(filepath.Base(p), rest)
	}
}

// ReadEnv reads KEY=value lines as the gitops and realms commands read them: each line stripped first, comments,
// blank lines and lines without "=" left out. A later key wins.
func ReadEnv(path string) (map[string]string, error) {
	text, err := os.ReadFile(filepath.Clean(path))
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	for _, line := range splitLines(string(text)) {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if k, v, ok := strings.Cut(line, "="); ok {
			out[k] = v
		}
	}
	return out, nil
}

// Env reads KEY=value lines as the realm command reads them: nothing stripped, a line commented out when it starts
// with "#" after any leading space. A missing file is empty.
func Env(path string) map[string]string {
	out := map[string]string{}
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return out
	}
	text, err := os.ReadFile(filepath.Clean(path))
	if err != nil {
		return out
	}
	for _, line := range splitLines(string(text)) {
		if strings.HasPrefix(strings.TrimLeft(line, " \t\n\r\v\f"), "#") {
			continue
		}
		if k, v, ok := strings.Cut(line, "="); ok {
			out[k] = v
		}
	}
	return out
}

// splitLines is how the Python tools read a text file's lines: read_text() turns "\r\n" and "\r" into "\n", then
// str.splitlines() ends a line at any of "\n\v\f\x1c\x1d\x1e", "\x85", U+2028 or U+2029.
func splitLines(text string) []string {
	text = strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")
	var out []string
	start := 0
	for i, r := range text {
		if strings.ContainsRune("\n\v\f\x1c\x1d\x1e\u0085\u2028\u2029", r) {
			out = append(out, text[start:i])
			start = i + utf8.RuneLen(r)
		}
	}
	if start < len(text) {
		out = append(out, text[start:])
	}
	return out
}

// Glob is filepath.Glob sorted as Python sorts paths: by their parts, one after another.
func Glob(pattern string) []string {
	found, err := filepath.Glob(pattern)
	if err != nil {
		return nil // the patterns here are all well formed
	}
	SortPaths(found)
	return found
}

// SortPaths sorts paths by their parts, as sorted() sorts pathlib paths.
func SortPaths(paths []string) {
	slices.SortFunc(paths, func(a, b string) int {
		return slices.Compare(strings.Split(a, string(filepath.Separator)), strings.Split(b, string(filepath.Separator)))
	})
}

// Parts are the last n parts of path.
func Parts(path string, n int) []string {
	parts := strings.Split(filepath.ToSlash(path), "/")
	if len(parts) < n {
		return parts
	}
	return parts[len(parts)-n:]
}

// RealmList is the realm list a site deploys: its own realms/ when it has one, else this checkout's (root's) example.
// fromSite says which.
func RealmList(siteDir, root string) (dir string, fromSite bool) {
	if siteDir != "" {
		mine := filepath.Join(siteDir, "realms")
		if info, err := os.Stat(mine); err == nil && info.IsDir() {
			return mine, true
		}
	}
	return filepath.Join(root, "realms"), false
}

// SiteValues are a site's site.env, when it has one, over root's site.defaults.env (the names a site may choose).
func SiteValues(root, siteDir string) (map[string]string, error) {
	out, err := ReadEnv(filepath.Join(root, "site.defaults.env"))
	if err != nil {
		return nil, err
	}
	if siteDir == "" {
		return out, FillDerived(root, out)
	}
	mine := filepath.Join(siteDir, "site.env")
	if _, statErr := os.Stat(mine); statErr != nil {
		return out, FillDerived(root, out) // a site folder without its site.env yet: the defaults
	}
	site, err := ReadEnv(mine)
	if err != nil {
		return nil, err
	}
	for k, v := range site {
		out[k] = v
	}
	return out, FillDerived(root, out)
}

// FillDerived fills in the site values that default to something other than a fixed name: SITE_LAUNCHER_TAG, the
// launcher release the website offers, is versions.env's LAUNCHER_TAG unless the site names one. A site whose
// SITE_LAUNCHER_REPO is not the default's must name its own: LAUNCHER_TAG is ForeverCoreProject's release.
func FillDerived(root string, site map[string]string) error {
	if site["SITE_LAUNCHER_TAG"] != "" {
		return nil
	}
	defaults, err := ReadEnv(filepath.Join(root, "site.defaults.env"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if mine := site["SITE_LAUNCHER_REPO"]; mine != "" && mine != defaults["SITE_LAUNCHER_REPO"] {
		return fmt.Errorf("site.env sets SITE_LAUNCHER_REPO=%s but no SITE_LAUNCHER_TAG: name its release", mine)
	}
	// a missing file is no default, not an error: a checkout with no versions.env leaves the token, which a render refuses
	versions, err := ReadEnv(filepath.Join(root, "versions.env"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if versions["LAUNCHER_TAG"] != "" {
		site["SITE_LAUNCHER_TAG"] = versions["LAUNCHER_TAG"]
	}
	return nil
}

// SiteDir is the site a command works for: the one it was given, else SITE_DIR from the environment (the Makefile's),
// else none. A leading "~/" is the home directory.
func SiteDir(given string) string {
	if given == "" {
		given = os.Getenv("SITE_DIR")
	}
	if given == "~" || strings.HasPrefix(given, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			given = home + given[1:]
		}
	}
	return given
}
