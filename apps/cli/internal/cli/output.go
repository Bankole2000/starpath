package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/Bankole2000/starpath/packages/core/errs"
)

// Output writes a command's result and diagnostics by the rules in docs/DESIGN.md, Output
// conventions: results on stdout (exactly one JSON document with --json), diagnostics on
// stderr, colour only on a terminal and never with NO_COLOR.
type Output struct {
	stdout, stderr io.Writer
	json           bool
	quiet          bool
	verbose        bool
	color          bool
	wrote          bool // a result went to stdout
}

// JSON reports whether the command was asked for JSON output.
func (o *Output) JSON() bool { return o.json }

// Result prints a command's result: v as one JSON document with --json, otherwise what human
// writes. A command prints one result, as its last step.
func (o *Output) Result(v any, human func(w io.Writer) error) error {
	o.wrote = true
	if o.json {
		return writeJSON(o.stdout, v)
	}
	if human == nil {
		return nil
	}
	return human(o.stdout)
}

// Error prints err and returns the process exit code. With --json the error body is the
// command's one JSON document on stdout (on stderr if a result was already printed);
// otherwise "Error: <message> (<CODE>)" and the hint go to stderr.
func (o *Output) Error(err error) int {
	e := errs.From(err)
	body := errs.Body(e)
	if o.json && !o.wrote {
		_ = writeJSON(o.stdout, body)
		o.wrote = true
	} else {
		line := fmt.Sprintf("Error: %s (%s)", strings.TrimSuffix(body.Error.Message, "."), body.Error.Code)
		_, _ = fmt.Fprintln(o.stderr, o.Paint(StateFailed, line))
		if body.Error.Hint != nil && *body.Error.Hint != "" {
			_, _ = fmt.Fprintln(o.stderr, *body.Error.Hint)
		}
	}
	return errs.ExitCode(e)
}

// Infof prints progress to stderr unless --quiet.
func (o *Output) Infof(format string, args ...any) {
	if !o.quiet {
		_, _ = fmt.Fprintf(o.stderr, format+"\n", args...)
	}
}

// Warnf prints a warning to stderr, even with --quiet.
func (o *Output) Warnf(format string, args ...any) {
	_, _ = fmt.Fprintln(o.stderr, o.Paint(StateWarning, "Warning: "+fmt.Sprintf(format, args...)))
}

// Debugf prints detail to stderr only with --verbose.
func (o *Output) Debugf(format string, args ...any) {
	if o.verbose {
		_, _ = fmt.Fprintf(o.stderr, format+"\n", args...)
	}
}

// State is what a colour emphasizes. The text always says the state too, so it reads
// without colour (docs/DESIGN.md, Accessibility).
type State int

const (
	StateOK State = iota
	StateWarning
	StateFailed
)

// Paint colours text for its state when colour is on.
func (o *Output) Paint(s State, text string) string {
	if !o.color {
		return text
	}
	code := map[State]string{StateOK: "32", StateWarning: "33", StateFailed: "31"}[s]
	return "\x1b[" + code + "m" + text + "\x1b[0m"
}

func writeJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

// colorEnabled: colour only when the stream is a terminal, NO_COLOR is unset or empty
// (no-color.org) and TERM isn't "dumb".
func colorEnabled(tty bool, getenv func(string) string) bool {
	return tty && getenv("NO_COLOR") == "" && getenv("TERM") != "dumb"
}
