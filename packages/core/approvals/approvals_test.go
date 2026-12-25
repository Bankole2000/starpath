package approvals_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Bankole2000/starpath/packages/contracts/gen"
	"github.com/Bankole2000/starpath/packages/core/approvals"
	"github.com/Bankole2000/starpath/packages/core/authz"
	"github.com/Bankole2000/starpath/packages/core/errs"
)

func env(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

func TestLoadSettingsDefaultsAndOverrides(t *testing.T) {
	s, err := approvals.LoadSettings(env(nil))
	if err != nil {
		t.Fatal(err)
	}
	if s.TTL != 24*time.Hour || len(s.RequiredActions) != 1 || s.RequiredActions[0] != "credentials.revoke" {
		t.Errorf("defaults: %+v", s)
	}
	s, err = approvals.LoadSettings(env(map[string]string{
		"APPROVAL_TTL_HOURS": "2", "APPROVAL_REQUIRED_ACTIONS": " credentials.revoke, agents.update ",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if s.TTL != 2*time.Hour || len(s.RequiredActions) != 2 || s.RequiredActions[1] != "agents.update" {
		t.Errorf("overrides: %+v", s)
	}
}

func TestLoadSettingsListsEveryProblem(t *testing.T) {
	_, err := approvals.LoadSettings(env(map[string]string{"APPROVAL_TTL_HOURS": "0", "APPROVAL_REQUIRED_ACTIONS": "revoke everything"}))
	if !errs.Is(err, gen.ErrConfigInvalid) {
		t.Fatalf("got %v, want CONFIG_INVALID", err)
	}
	var e *errs.Error
	if !errors.As(err, &e) {
		t.Fatal(err)
	}
	if problems, _ := e.Details["problems"].([]map[string]string); len(problems) != 2 {
		t.Errorf("problems: %v", e.Details["problems"])
	}
}

func TestRegisterRefusesIncompleteAndDuplicateHandlers(t *testing.T) {
	svc := approvals.New(nil, approvals.DefaultSettings, 50)
	ok := approvals.Handler{
		Preview: func(context.Context, pgx.Tx, authz.Principal, json.RawMessage) (map[string]any, error) {
			return nil, nil
		},
		Run: func(context.Context, pgx.Tx, authz.Principal, json.RawMessage) (map[string]any, error) {
			return nil, nil
		},
	}
	svc.Register("credentials.revoke", ok)
	for name, fn := range map[string]func(){
		"duplicate":  func() { svc.Register("credentials.revoke", ok) },
		"no preview": func() { svc.Register("agents.update", approvals.Handler{Run: ok.Run}) },
		"no run":     func() { svc.Register("agents.create", approvals.Handler{Preview: ok.Preview}) },
	} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("%s: Register didn't panic", name)
				}
			}()
			fn()
		}()
	}
}

func TestIsSensitiveWithoutAnAgentPolicy(t *testing.T) {
	svc := approvals.New(nil, approvals.DefaultSettings, 50)
	app := authz.Principal{Type: authz.Application, ID: "a", ApplicationID: "a"}
	op := authz.Principal{Type: authz.Operator, ID: authz.OperatorID}
	for _, tc := range []struct {
		name        string
		p           authz.Principal
		action      string
		targetOwner string
		want        bool
	}{
		{"an operator's action runs directly", op, "credentials.revoke", "someone", false},
		{"revoking another principal's credential", app, "credentials.revoke", "someone", true},
		{"revoking a credential of no principal", app, "credentials.revoke", "", true},
		{"revoking its own credential", app, "credentials.revoke", "a", false},
		{"an action that isn't required", app, "agents.update", "someone", false},
	} {
		// No transaction: none of these cases reads an agent's policy.
		got, err := svc.IsSensitive(context.Background(), nil, tc.p, tc.action, tc.targetOwner)
		if err != nil || got != tc.want {
			t.Errorf("%s: got %v, %v; want %v", tc.name, got, err, tc.want)
		}
	}
}
