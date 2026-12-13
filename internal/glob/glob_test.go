package glob

import "testing"

func TestMatchAnyPattern(t *testing.T) {
	cases := []struct {
		path    string
		pattern string
		want    bool
	}{
		{"pkg/api.pb.go", "*.pb.go", true},
		{"pkg/api.go", "*.pb.go", false},
		{"pkg/api.pb.go", "  *.pb.go  ", true},
		{"pkg/api.go", "", false},
		{"pkg/api.go", " ", false},
		{"internal/http/server.go", "internal/http/**", true},
		{"internal/http/v1/server.go", "internal/http/**", true},
		{"internal/http", "internal/http/**", true},
		{"internal/other/server.go", "internal/http/**", false},
		{"internal/a.go", "internal/**/*.go", true},
		{"internal/b/c.go", "internal/**/*.go", true},
		{"internal/a.txt", "internal/**/*.go", false},
		{"other/a.go", "internal/**/*.go", false},
		{"store.go", "**/store.go", true},
		{"a/b/store.go", "**/store.go", true},
		{"a/b/store.go.bak", "**/store.go", false},
		{"docs/archive/records/repo/x.md", "docs/**/records/**/*.md", true},
		{"docs/archive/other/x.md", "docs/**/records/**/*.md", false},
		// A pattern with no slash also matches the base name, so * matches every file.
		{"a/b", "*", true},
		{"a/b/c", "a/*/c", true},
		{"a/b/d/c", "a/*/c", false},
		{"a/b", "a/**/b", true},
		{"a/x/y/b", "a/**/b", true},
		{"a/x/b/c", "a/**/b", false},
		{"internal/other/store.go", "internal/**/foo/store.go", false},
		{"internal/foo/store.go", "internal/**/foo/store.go", true},
		{"anything/here", "**", true},
	}
	for _, tc := range cases {
		got := MatchAnyPattern(tc.path, []string{tc.pattern})
		if got != tc.want {
			t.Errorf("MatchAnyPattern(%q, %q) = %v, want %v", tc.path, tc.pattern, got, tc.want)
		}
	}
	if !MatchAnyPattern("pkg/api.pb.go", []string{"", "*.pb.go"}) {
		t.Fatal("empty pattern should be skipped")
	}
}
