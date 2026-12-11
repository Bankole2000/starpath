package compose

import (
	"bytes"
	"errors"
	"os/exec"
	"strings"
	"testing"

	"github.com/Bankole2000/starpath/packages/contracts/gen"
	"github.com/Bankole2000/starpath/packages/core/errs"
)

func TestParsePSReadsLinesAndArrays(t *testing.T) {
	lines := `{"Service":"postgres","State":"running","Health":"healthy","Image":"a:1"}
{"Service":"redis","State":"exited","Health":"","Image":"b:2"}
`
	array := `[{"Service":"postgres","State":"running","Health":"healthy","Image":"a:1"},{"Service":"redis","State":"exited","Health":"","Image":"b:2"}]`
	for name, in := range map[string]string{"lines": lines, "array": array} {
		got, err := parsePS([]byte(in))
		if err != nil || len(got) != 2 || got[1].Service != "redis" || got[1].State != "exited" {
			t.Errorf("%s: %+v %v", name, got, err)
		}
	}
	if got, err := parsePS([]byte("  \n")); err != nil || len(got) != 0 {
		t.Errorf("empty: %+v %v", got, err)
	}
}

func TestJSONLinesOnlySplitsLogLinesFromTheRest(t *testing.T) {
	var log, rest bytes.Buffer
	w := &jsonLinesOnly{log: &log, rest: &rest}
	// Written in pieces, as a pipe delivers them.
	for _, part := range []string{" Container x Running\n{\"msg\":", "\"a\"}\n", "panic: boom\n"} {
		_, _ = w.Write([]byte(part))
	}
	if log.String() != "{\"msg\":\"a\"}\n" {
		t.Errorf("log %q", log.String())
	}
	if !strings.Contains(rest.String(), "panic: boom") {
		t.Errorf("rest %q", rest.String())
	}
}

func TestDockerErrors(t *testing.T) {
	cases := []struct {
		err    error
		stderr string
		code   gen.ErrorCode
	}{
		{exec.ErrNotFound, "", gen.ErrDockerUnavailable},
		{&ExitError{Code: 1}, "Cannot connect to the Docker daemon at unix:///var/run/docker.sock.", gen.ErrDockerUnavailable},
		{&ExitError{Code: 1}, "docker: 'compose' is not a docker command.", gen.ErrComposeUnavailable},
	}
	for _, c := range cases {
		if got := dockerError(c.err, c.stderr); !errs.Is(got, c.code) {
			t.Errorf("%v %q: %v, want %s", c.err, c.stderr, got, c.code)
		}
	}
	var ce *commandError
	if got := dockerError(&ExitError{Code: 1}, "service postgres is unhealthy"); !errors.As(got, &ce) || ce.Error() != "service postgres is unhealthy" {
		t.Errorf("other failures keep Compose's message: %v", got)
	}
}

func TestTailBufferKeepsTheEnd(t *testing.T) {
	b := &tailBuffer{max: 5}
	_, _ = b.Write([]byte("abc"))
	_, _ = b.Write([]byte("defg"))
	if b.String() != "cdefg" {
		t.Fatalf("%q", b.String())
	}
}
