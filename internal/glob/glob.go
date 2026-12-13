// Package glob matches path patterns, including **.
package glob

import (
	"path/filepath"
	"strings"
)

// MatchAnyPattern reports whether path matches any glob. * does not cross
// slashes; ** matches across directories. Patterns like *.pb.go also match
// against the base name so they apply in subdirectories.
func MatchAnyPattern(path string, patterns []string) bool {
	path = filepath.ToSlash(path)
	for _, p := range patterns {
		p = filepath.ToSlash(strings.TrimSpace(p))
		if p == "" {
			continue
		}
		if matched, _ := filepath.Match(p, path); matched {
			return true
		}
		if matched, _ := filepath.Match(p, filepath.Base(path)); matched {
			return true
		}
		if strings.Contains(p, "**") && matchDoubleStar(path, p) {
			return true
		}
	}
	return false
}

// matchDoubleStar matches ** across directories. Each ** is a whole path
// segment and may match zero or more segments, including another ** later
// in the same pattern. * inside a segment still does not cross slashes.
func matchDoubleStar(path, pattern string) bool {
	return matchParts(splitPath(path), splitPath(pattern))
}

func splitPath(s string) []string {
	s = strings.Trim(s, "/")
	if s == "" {
		return nil
	}
	return strings.Split(s, "/")
}

func matchParts(path, pat []string) bool {
	for len(pat) > 0 {
		if pat[0] != "**" {
			if len(path) == 0 {
				return false
			}
			ok, err := filepath.Match(pat[0], path[0])
			if err != nil || !ok {
				return false
			}
			path = path[1:]
			pat = pat[1:]
			continue
		}
		pat = pat[1:]
		for len(pat) > 0 && pat[0] == "**" {
			pat = pat[1:]
		}
		if len(pat) == 0 {
			return true
		}
		for i := 0; i <= len(path); i++ {
			if matchParts(path[i:], pat) {
				return true
			}
		}
		return false
	}
	return len(path) == 0
}
