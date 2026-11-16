package store

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestBranchEncoding(t *testing.T) {
	cases := map[string]string{
		"main":                  "main",
		"feature/redis":         "feature/redis",
		"fix/a<b>c":             "fix/a%3Cb%3Ec",
		"weird|name\"q":         "weird%7Cname%22q",
		"100%":                  "100%25",
		"con":                   "%63on",
		"feature/NUL.txt":       "feature/%4EUL.txt",
		"dots./x":               "dots%2E/x",
		"x.assets/y":            "x.asset%73/y",
		"unicode/café-☕":        "unicode/café-☕",
		"colon:in":              "colon%3Ain",
		"back\\slash":           "back%5Cslash",
		"star*question?":        "star%2Aquestion%3F",
		"deep/nested/branch/ok": "deep/nested/branch/ok",
	}
	for branch, want := range cases {
		got := filepath.ToSlash(EncodeBranch(branch))
		if got != want {
			t.Errorf("EncodeBranch(%q) = %q, want %q", branch, got, want)
		}
		if back := DecodeBranch(got); back != branch {
			t.Errorf("DecodeBranch(%q) = %q, want %q", got, back, branch)
		}
		for _, part := range strings.Split(got, "/") {
			if strings.ContainsAny(part, `<>:"|?*\`) {
				t.Errorf("%q has a character Windows rejects", got)
			}
		}
	}
}

func TestAssetLink(t *testing.T) {
	r := &Repo{NotesDir: "/n"}
	if got := r.AssetLink("feature/redis", "2026-07-04-0955-shot.png"); got != "redis.assets/2026-07-04-0955-shot.png" {
		t.Errorf("got %q", got)
	}
	if got := r.AssetLink("a b", "x (1).png"); got != "a%20b.assets/x%20%281%29.png" {
		t.Errorf("got %q", got)
	}
}

func TestNotesBranchIndex(t *testing.T) {
	cases := map[string]string{
		"main":         "notes/main.md",
		"feature/x":    "notes/feature/x.md",
		"100%":         "notes/100%2525.md",
		"a b|c":        "notes/a%20b%257Cc.md",
		"fix/con":      "notes/fix/%2563on.md",
		"under_score!": "notes/under_score%21.md",
	}
	for branch, want := range cases {
		if got := NotesBranchPath(branch); got != want {
			t.Errorf("NotesBranchPath(%q) = %q, want %q", branch, got, want)
		}
	}
	if got := markdownText("fix/a|b_c*[d]"); got != `fix/a\|b\_c\*\[d\]` {
		t.Errorf("markdownText = %q", got)
	}
}
