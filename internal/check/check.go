// Package check matches rule records against a described change.
package check

import (
	"context"
	"strings"

	"github.com/bwireman/archivist/internal/embed"
	"github.com/bwireman/archivist/internal/record"
	"github.com/bwireman/archivist/internal/retrieve"
	"github.com/bwireman/archivist/internal/store"
)

const (
	ReasonAppliesTo = "applies_to glob match"
	ReasonSemantic  = "semantic match"
	ReasonRelated   = "applies_to related record"
)

type Options struct {
	Description string
	Paths       []string
	Diff        string
	TopK        int
}

type Match struct {
	Record   *record.Record
	Reason   string
	Severity record.Severity
}

type Result struct {
	Matches      []Match
	Related      []Match
	HasViolation bool
}

func Run(ctx context.Context, engine *retrieve.Engine, embedder embed.Embedder, opts Options) (*Result, error) {
	paths := unique(append(pathsFromDiff(opts.Diff), opts.Paths...))

	stores := []*store.Store{engine.Repo}
	matches, err := matchByPaths(stores, engine.Checkout, []record.Type{record.TypeRule}, paths, ReasonAppliesTo)
	if err != nil {
		return nil, err
	}
	seen := map[string]struct{}{}
	for _, m := range matches {
		seen[m.Record.ID] = struct{}{}
	}

	if opts.Description != "" {
		results, err := engine.Search(ctx, embedder, retrieve.Options{
			Query: opts.Description,
			Type:  record.TypeRule,
			TopK:  opts.TopK,
		})
		if err != nil {
			return nil, err
		}
		for _, r := range results {
			if r.Record == nil || (engine.Checkout != "" && r.Record.Checkout != "" && r.Record.Checkout != engine.Checkout) {
				continue
			}
			addMatch(&matches, seen, r.Record, ReasonSemantic)
		}
	}

	related, err := matchByPaths(stores, engine.Checkout, []record.Type{record.TypeFeature, record.TypeDecision}, paths, ReasonRelated)
	if err != nil {
		return nil, err
	}

	res := &Result{Matches: matches, Related: related}
	for _, m := range matches {
		if m.Reason == ReasonAppliesTo && m.Record.IsEnforceable() {
			res.HasViolation = true
		}
	}
	return res, nil
}

func matchByPaths(stores []*store.Store, checkout string, types []record.Type, paths []string, reason string) ([]Match, error) {
	if len(paths) == 0 {
		return nil, nil
	}
	var matches []Match
	seen := map[string]struct{}{}
	for _, st := range stores {
		if st == nil {
			continue
		}
		for _, t := range types {
			recs, err := st.RecordsByType(t)
			if err != nil {
				return nil, err
			}
			for _, r := range recs {
				if r.Retired() {
					continue
				}
				if checkout != "" && r.Checkout != "" && r.Checkout != checkout {
					continue
				}
				if r.MatchesPaths(paths) {
					addMatch(&matches, seen, r, reason)
				}
			}
		}
	}
	return matches, nil
}

func addMatch(matches *[]Match, seen map[string]struct{}, r *record.Record, reason string) {
	if _, ok := seen[r.ID]; ok {
		return
	}
	seen[r.ID] = struct{}{}
	*matches = append(*matches, Match{
		Record:   r,
		Reason:   reason,
		Severity: r.Severity,
	})
}

// SplitPathList splits a comma- or newline-separated path list (MCP check.paths).
func SplitPathList(s string) []string {
	var out []string
	for _, part := range strings.FieldsFunc(s, func(r rune) bool {
		return r == ',' || r == '\n' || r == '\r'
	}) {
		part = strings.TrimSpace(part)
		if part != "" {
			out = append(out, part)
		}
	}
	return out
}

func pathsFromDiff(diff string) []string {
	if diff == "" {
		return nil
	}
	var paths []string
	for line := range strings.SplitSeq(diff, "\n") {
		line = strings.TrimRight(line, "\r")
		switch {
		case strings.HasPrefix(line, "diff --git "):
			paths = append(paths, pathsFromGitDiffHeader(line)...)
		case strings.HasPrefix(line, "+++ "), strings.HasPrefix(line, "--- "):
			if p := pathFromDiffFileLine(line[4:]); p != "" {
				paths = append(paths, p)
			}
		}
	}
	return unique(paths)
}

func pathFromDiffFileLine(rest string) string {
	rest = strings.TrimSpace(rest)
	if i := strings.IndexByte(rest, '\t'); i >= 0 {
		rest = rest[:i]
	}
	if strings.HasPrefix(rest, "\"") {
		unquoted, _, ok := splitQuoted(rest)
		if !ok {
			return ""
		}
		rest = unquoted
	}
	if rest == "/dev/null" || rest == "dev/null" {
		return ""
	}
	if strings.HasPrefix(rest, "a/") || strings.HasPrefix(rest, "b/") {
		return rest[2:]
	}
	return rest
}

func pathsFromGitDiffHeader(line string) []string {
	rest := strings.TrimPrefix(line, "diff --git ")
	a, b, ok := splitGitDiffPaths(rest)
	if !ok {
		return nil
	}
	var out []string
	if a != "" {
		out = append(out, a)
	}
	if b != "" && b != a {
		out = append(out, b)
	}
	return out
}

func splitGitDiffPaths(rest string) (string, string, bool) {
	rest = strings.TrimSpace(rest)
	if strings.HasPrefix(rest, "\"") {
		return splitQuotedGitDiffPaths(rest)
	}
	idx := strings.Index(rest, " b/")
	if idx < 0 {
		return "", "", false
	}
	a := strings.TrimPrefix(rest[:idx], "a/")
	b := strings.TrimPrefix(rest[idx+1:], "b/")
	return a, b, true
}

func splitQuotedGitDiffPaths(rest string) (string, string, bool) {
	first, rest, ok := splitQuoted(rest)
	if !ok {
		return "", "", false
	}
	rest = strings.TrimSpace(rest)
	second, _, ok := splitQuoted(rest)
	if !ok {
		return "", "", false
	}
	return strings.TrimPrefix(first, "a/"), strings.TrimPrefix(second, "b/"), true
}

func splitQuoted(s string) (string, string, bool) {
	if !strings.HasPrefix(s, "\"") {
		return "", s, false
	}
	var b strings.Builder
	for i := 1; i < len(s); i++ {
		c := s[i]
		if c == '"' {
			return b.String(), s[i+1:], true
		}
		if c != '\\' {
			b.WriteByte(c)
			continue
		}
		if i+1 >= len(s) {
			return "", s, false
		}
		i++
		switch s[i] {
		case '\\', '"':
			b.WriteByte(s[i])
		case 'n':
			b.WriteByte('\n')
		case 't':
			b.WriteByte('\t')
		case 'a':
			b.WriteByte('\a')
		case 'b':
			b.WriteByte('\b')
		case 'f':
			b.WriteByte('\f')
		case 'r':
			b.WriteByte('\r')
		case 'v':
			b.WriteByte('\v')
		default:
			if s[i] < '0' || s[i] > '7' {
				b.WriteByte(s[i])
				continue
			}
			val := int(s[i] - '0')
			for n := 0; n < 2 && i+1 < len(s) && s[i+1] >= '0' && s[i+1] <= '7'; n++ {
				i++
				val = val*8 + int(s[i]-'0')
			}
			b.WriteByte(byte(val))
		}
	}
	return "", s, false
}

func unique(items []string) []string {
	seen := map[string]struct{}{}
	var out []string
	for _, item := range items {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		if _, ok := seen[item]; ok {
			continue
		}
		seen[item] = struct{}{}
		out = append(out, item)
	}
	return out
}
