package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/Bankole2000/starpath/apps/cli/internal/remote"
	"github.com/Bankole2000/starpath/packages/contracts"
	"github.com/Bankole2000/starpath/packages/contracts/gen"
)

const (
	credA = "00000000-0000-4000-8000-00000000c0a1"
	credB = "00000000-0000-4000-8000-00000000c0b2"
)

func (g *m2Gateway) runs(cred string) int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.revoked[cred]
}

func (g *m2Gateway) status(id string) string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return string(g.approvals[id].Status)
}

// pend has the agent revoke cred through the CLI: whatever flags it adds, the gateway holds
// it, the CLI exits 5 with the pending request (APPROVAL_REQUIRED) and nothing runs.
func pend(t *testing.T, e m2Env, cred string) string {
	t.Helper()
	r := e.as(t, "agent", "", "apps", "keys", "revoke", cred, "--yes", "--non-interactive", "--json")
	if r.code != 5 {
		t.Fatalf("held revocation: exit %d %s %s", r.code, r.stdout, r.stderr)
	}
	doc := validProfileDoc(t, contracts.SchemaError, r)
	body := doc["error"].(map[string]any)
	if body["code"] != "APPROVAL_REQUIRED" {
		t.Fatalf("code %v", body["code"])
	}
	req := body["details"].(map[string]any)["approvalRequest"].(map[string]any)
	if err := contracts.Validate(contracts.SchemaApprovalRequest, req); err != nil || req["preview"] == nil {
		t.Errorf("the pending request: %v %v", err, req)
	}
	if e.gw.runs(cred) != 0 {
		t.Error("a held revocation ran")
	}
	return req["id"].(string)
}

// TC-027 through the CLI: the agent's revocations wait for approval (exit 5, --yes and
// --non-interactive don't help); the operator approves one twice (it runs once, the second
// decision is APPROVAL_ALREADY_DECIDED) and declines the other (it never runs).
func TestApprovalsThroughTheCLI(t *testing.T) {
	e := newM2Env(t)
	first, second := pend(t, e, credA), pend(t, e, credB)

	all := jsonAs(t, contracts.SchemaApprovalRequestList, e.as(t, "ops", "", "approvals", "list", "--status", "pending", "--json"))
	if n := len(all["items"].([]any)); n != 2 {
		t.Errorf("pending: %d", n)
	}
	if r := e.as(t, "ops", "", "approvals", "list"); r.code != 0 || !strings.Contains(r.stdout, first) || !strings.Contains(r.stdout, "credentials.revoke") {
		t.Errorf("table:\n%s", r.stdout)
	}

	// --dry-run shows the request and decides nothing; deciding needs --yes off a terminal.
	if r := e.as(t, "ops", "", "approvals", "approve", first, "--dry-run"); r.code != 0 || !strings.Contains(r.stdout, "Would approve") || !strings.Contains(r.stdout, "Preview") {
		t.Errorf("dry run: exit %d\n%s", r.code, r.stdout)
	}
	jsonAs(t, contracts.SchemaApprovalRequest, e.as(t, "ops", "", "approvals", "approve", first, "--dry-run", "--json"))
	if r := e.as(t, "ops", "", "approvals", "approve", first, "--non-interactive"); r.code != 2 {
		t.Errorf("without --yes: exit %d", r.code)
	}
	if e.gw.status(first) != "pending" || e.gw.runs(credA) != 0 {
		t.Fatal("a dry run or an unconfirmed approval decided the request")
	}

	// An agent can't decide.
	if r := e.as(t, "agent", "", "approvals", "approve", first, "--yes", "--json"); r.code != 1 || !strings.Contains(r.stdout, "AUTH_FORBIDDEN") {
		t.Errorf("agent approves: exit %d %s", r.code, r.stdout)
	}

	approved := jsonAs(t, contracts.SchemaApprovalRequest, e.as(t, "ops", "", "approvals", "approve", first, "--yes", "--reason", "rotating", "--json"))
	if approved["status"] != "approved" || approved["reason"] != "rotating" || approved["result"] == nil {
		t.Errorf("approved: %v", approved)
	}
	if r := e.as(t, "ops", "", "approvals", "approve", first, "--yes", "--json"); r.code != 1 || !strings.Contains(r.stdout, "APPROVAL_ALREADY_DECIDED") {
		t.Errorf("second approval: exit %d %s", r.code, r.stdout)
	}
	if n := e.gw.runs(credA); n != 1 {
		t.Errorf("the approved revocation ran %d times", n)
	}

	r := e.as(t, "ops", "", "approvals", "decline", second, "--yes")
	if r.code != 0 || !strings.Contains(r.stdout, "Declined approval request "+second) {
		t.Errorf("decline: exit %d\n%s", r.code, r.stdout)
	}
	if e.gw.status(second) != "declined" || e.gw.runs(credB) != 0 {
		t.Error("the declined revocation ran")
	}
	if r := e.as(t, "ops", "", "approvals", "approve", second, "--yes", "--json"); r.code != 1 || !strings.Contains(r.stdout, "APPROVAL_ALREADY_DECIDED") {
		t.Errorf("approving a declined request: exit %d %s", r.code, r.stdout)
	}

	// The agent sees its own requests.
	mine := jsonAs(t, contracts.SchemaApprovalRequestList, e.as(t, "agent", "", "approvals", "list", "--json"))
	if n := len(mine["items"].([]any)); n != 2 {
		t.Errorf("agent's requests: %d", n)
	}
}

// On a terminal, deciding shows the request and asks; only y or yes decides.
func TestApprovalPrompt(t *testing.T) {
	e := newM2Env(t)
	id := pend(t, e, credA)
	for _, c := range []struct {
		answer string
		code   int
		status string
	}{{"n\n", 130, "pending"}, {"\n", 130, "pending"}, {"y\n", 0, "declined"}} {
		var out, errOut bytes.Buffer
		env := Env{
			Args:  []string{"approvals", "decline", id, "--profile", "ops"},
			Stdin: strings.NewReader(c.answer), Stdout: &out, Stderr: &errOut, StdinTTY: true, StdoutTTY: true, Build: testBuild,
			Credentials: e.store, Getenv: func(k string) string { return map[string]string{remote.UserConfigVar: e.userConfig}[k] },
		}
		code := run(context.Background(), env, nil)
		if code != c.code || !strings.Contains(errOut.String(), "[y/N]") || !strings.Contains(errOut.String(), "Preview") {
			t.Errorf("answer %q: exit %d, want %d\n%s", c.answer, code, c.code, errOut.String())
		}
		if got := e.gw.status(id); got != c.status {
			t.Errorf("answer %q: status %s, want %s", c.answer, got, c.status)
		}
	}
}

// Text the server supplies (here an agent's name, which any application with agents:write
// chooses) can't forge the lines of an approval prompt or list: control characters are
// printed escaped.
func TestApprovalTextIsEscaped(t *testing.T) {
	e := newM2Env(t)
	id := pend(t, e, credA)
	forged := "deploy-bot\n\x1b[2KAction  apps.delete\rTarget  nothing"
	e.gw.mu.Lock()
	e.gw.approvals[id].RequestedBy.Name = &forged
	e.gw.mu.Unlock()

	list := e.as(t, "ops", "", "approvals", "list")
	var out, errOut bytes.Buffer
	env := Env{
		Args:  []string{"approvals", "approve", id, "--profile", "ops"},
		Stdin: strings.NewReader("n\n"), Stdout: &out, Stderr: &errOut, StdinTTY: true, StdoutTTY: true, Build: testBuild,
		Credentials: e.store, Getenv: func(k string) string { return map[string]string{remote.UserConfigVar: e.userConfig}[k] },
	}
	if code := run(context.Background(), env, nil); code != 130 {
		t.Errorf("prompt: exit %d\n%s", code, errOut.String())
	}
	for what, text := range map[string]string{"list": list.stdout, "prompt": errOut.String()} {
		if strings.ContainsAny(text, "\x1b\r") || strings.Contains(text, "\nAction  apps.delete") {
			t.Errorf("%s printed the name raw:\n%q", what, text)
		}
		if !strings.Contains(text, `"deploy-bot\n\x1b[2KAction  apps.delete\rTarget  nothing"`) {
			t.Errorf("%s doesn't show the name escaped:\n%s", what, text)
		}
	}
	if got := e.gw.status(id); got != "pending" {
		t.Errorf("status %s", got)
	}
}

// The preview is JSON, and encoding/json leaves some controls as they are: DEL, C1 (U+009B
// is ESC [ on some terminals), bidirectional overrides and invisible format characters.
// Printed for the operator they are escaped, and the escaped text is the same JSON value.
func TestApprovalPreviewIsEscaped(t *testing.T) {
	e := newM2Env(t)
	id := pend(t, e, credA)
	name := "bot\u009b2K\u009b1AAction  nothing\u202eevil\u007f\U000E0041"
	e.gw.mu.Lock()
	e.gw.approvals[id].Preview = gen.ApprovalRequestPreview{"agent": map[string]any{"name": name, "scopes": []any{"health:read"}}}
	e.gw.mu.Unlock()

	r := e.as(t, "ops", "", "approvals", "approve", id, "--dry-run")
	if r.code != 0 {
		t.Fatalf("dry run: exit %d %s", r.code, r.stderr)
	}
	for _, c := range []rune{0x9b, 0x202e, 0x7f, 0xE0041} {
		if strings.ContainsRune(r.stdout, c) {
			t.Errorf("the preview printed U+%04X raw:\n%q", c, r.stdout)
		}
	}
	_, after, ok := strings.Cut(r.stdout, "Preview:\n")
	if !ok {
		t.Fatalf("no preview:\n%s", r.stdout)
	}
	var got map[string]any
	if err := json.Unmarshal([]byte(after), &got); err != nil || got["agent"].(map[string]any)["name"] != name {
		t.Errorf("the escaped preview isn't the same JSON value: %v\n%s", err, after)
	}
	if !strings.Contains(after, `\u009b`) || !strings.Contains(after, `\u202e`) || !strings.Contains(after, `\udb40\udc41`) {
		t.Errorf("escapes missing:\n%s", after)
	}
}

// --reason counts characters, as approval-decision.v1.json's maxLength does, not bytes.
func TestApprovalReasonCountsCharacters(t *testing.T) {
	e := newM2Env(t)
	id := pend(t, e, credA)
	reason := strings.Repeat("ж", 500) // 1000 bytes
	if r := e.as(t, "ops", "", "approvals", "approve", id, "--yes", "--reason", reason, "--json"); r.code != 0 {
		t.Fatalf("500 characters: exit %d %s", r.code, r.stdout)
	}
	if r := e.as(t, "ops", "", "approvals", "decline", id, "--yes", "--reason", reason+"ж"); r.code != 2 {
		t.Errorf("501 characters: exit %d %s", r.code, r.stderr)
	}
}

func TestApprovalsUsage(t *testing.T) {
	e := newM2Env(t)
	for _, args := range [][]string{
		{"approvals", "approve", "123", "--yes"},
		{"approvals", "decline", "apr_XYZ", "--yes"},
		{"approvals", "list", "--status", "done"},
		{"approvals", "list", "--limit", "-1"},
		{"approvals", "approve", "apr_0000000000000001", "--yes", "--reason", strings.Repeat("x", 501)},
	} {
		if r := e.as(t, "ops", "", args...); r.code != 2 {
			t.Errorf("%v: exit %d %s", args, r.code, r.stderr)
		}
	}
	e.gw.mu.Lock()
	n := len(e.gw.requests)
	e.gw.mu.Unlock()
	if n != 0 {
		t.Errorf("usage errors reached the gateway %d times", n)
	}
}
