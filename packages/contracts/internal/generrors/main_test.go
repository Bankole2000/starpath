package main

import (
	"strings"
	"testing"
)

const exits = `"exitCodes": [{"code": 0, "meaning": "ok"}, {"code": 1, "meaning": "failure"}]`

func TestParseRejectsBadRegistries(t *testing.T) {
	cases := map[string]struct{ json, want string }{
		"lower-case code": {`{` + exits + `, "errors": [{"code": "bad_code", "exitCode": 1, "message": "m", "hint": "h"}]}`, "UPPER_SNAKE_CASE"},
		"duplicate":       {`{` + exits + `, "errors": [{"code": "A", "exitCode": 1, "message": "m", "hint": "h"}, {"code": "A", "exitCode": 1, "message": "m", "hint": "h"}]}`, "listed twice"},
		"unknown exit":    {`{` + exits + `, "errors": [{"code": "A", "exitCode": 9, "message": "m", "hint": "h"}]}`, "exit code 9"},
		"success exit":    {`{` + exits + `, "errors": [{"code": "A", "exitCode": 0, "message": "m", "hint": "h"}]}`, "exit code 0"},
		"no hint":         {`{` + exits + `, "errors": [{"code": "A", "exitCode": 1, "message": "m", "hint": ""}]}`, "message and a hint"},
		"success status":  {`{` + exits + `, "errors": [{"code": "A", "httpStatus": 200, "exitCode": 1, "message": "m", "hint": "h"}]}`, "not an error status"},
		"unknown field":   {`{` + exits + `, "errors": [], "extra": 1}`, "unknown field"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := Parse([]byte(c.json))
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("want an error containing %q, got %v", c.want, err)
			}
		})
	}
}

func TestGoNameAndOutputs(t *testing.T) {
	if got := goName("DATASET_NOT_FOUND"); got != "ErrDatasetNotFound" {
		t.Fatalf("goName = %s", got)
	}
	reg, err := Parse([]byte(`{` + exits + `, "errors": [{"code": "A_B", "exitCode": 1, "message": "m | x", "hint": "h"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	src, err := GoSource(reg)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(src), `ErrAB ErrorCode = "A_B"`) {
		t.Errorf("Go source misses the constant:\n%s", src)
	}
	if md := Markdown(reg); !strings.Contains(md, "| `A_B` | — | 1 | m \\| x | h |") {
		t.Errorf("Markdown row not escaped as expected:\n%s", md)
	}
	reg, err = Parse([]byte(`{` + exits + `, "errors": [{"code": "NOT_FOUND", "httpStatus": 404, "exitCode": 1, "message": "m", "hint": "h"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if src, _ := GoSource(reg); !strings.Contains(string(src), "HTTPStatus: 404") {
		t.Errorf("Go source misses the HTTP status:\n%s", src)
	}
	if md := Markdown(reg); !strings.Contains(md, "| `NOT_FOUND` | 404 | 1 |") {
		t.Errorf("Markdown misses the HTTP status:\n%s", md)
	}
}
