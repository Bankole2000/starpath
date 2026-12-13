package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func writeSchema(t *testing.T, dir, name, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestArgsNameRootTypesFromTitles(t *testing.T) {
	dir := t.TempDir()
	writeSchema(t, dir, "b.v1.json", `{"$id": "`+baseURL+`b.v1.json", "title": "Bee"}`)
	writeSchema(t, dir, "a.v1.json", `{"$id": "`+baseURL+`a.v1.json", "title": "Ant"}`)
	args, err := Args(dir, "out.go")
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(args, " ")
	for _, want := range []string{baseURL + "a.v1.json=Ant", baseURL + "b.v1.json=Bee", "--output out.go"} {
		if !strings.Contains(joined, want) {
			t.Errorf("args miss %q: %s", want, joined)
		}
	}
	a := slices.IndexFunc(args, func(s string) bool { return strings.HasSuffix(s, "/a.v1.json") })
	b := slices.IndexFunc(args, func(s string) bool { return strings.HasSuffix(s, "/b.v1.json") })
	if a < 0 || b < a {
		t.Errorf("schema files missing or unsorted: %v", args)
	}
}

func TestArgsRejectBadSchemas(t *testing.T) {
	cases := map[string]struct{ body, want string }{
		"wrong id":  {`{"$id": "https://example.com/x.v1.json", "title": "X"}`, "$id must be"},
		"no title":  {`{"$id": "` + baseURL + `x.v1.json"}`, "title must be"},
		"bad title": {`{"$id": "` + baseURL + `x.v1.json", "title": "Two words"}`, "title must be"},
		"not json":  {`{`, "x.v1.json"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			writeSchema(t, dir, "x.v1.json", c.body)
			if _, err := Args(dir, "out.go"); err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("want an error containing %q, got %v", c.want, err)
			}
		})
	}
	if _, err := Args(t.TempDir(), "out.go"); err == nil {
		t.Fatal("want an error for an empty folder")
	}
}
