package errs_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/Bankole2000/starpath/packages/contracts"
	"github.com/Bankole2000/starpath/packages/contracts/gen"
	"github.com/Bankole2000/starpath/packages/core/errs"
)

func TestEveryCodeMapsToItsExitCode(t *testing.T) {
	for code, info := range gen.Errors {
		err := fmt.Errorf("wrapped: %w", errs.New(code))
		if got := errs.ExitCode(err); got != info.ExitCode {
			t.Errorf("%s: exit %d, want %d", code, got, info.ExitCode)
		}
	}
	if errs.ExitCode(nil) != 0 {
		t.Error("nil should exit 0")
	}
}

func TestFromMapsPlainErrors(t *testing.T) {
	cases := map[string]struct {
		err  error
		code gen.ErrorCode
		exit int
	}{
		"deadline": {fmt.Errorf("query: %w", context.DeadlineExceeded), gen.ErrTimeout, 6},
		"cancel":   {context.Canceled, gen.ErrInterrupted, 130},
		"other":    {errors.New("boom"), gen.ErrInternal, 1},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			e := errs.From(c.err)
			if e.Code != c.code || errs.ExitCode(c.err) != c.exit || !errors.Is(e, c.err) {
				t.Fatalf("got %s exit %d", e.Code, errs.ExitCode(c.err))
			}
		})
	}
}

func TestBodyIsValidAndNeverHoldsTheCause(t *testing.T) {
	cause := errors.New("pq: password authentication failed for user starpath with password hunter2")
	err := errs.Wrap(gen.ErrDatabaseUnavailable, cause, errs.WithDetail("service", "postgres"))
	data, jerr := json.Marshal(errs.Body(err))
	if jerr != nil {
		t.Fatal(jerr)
	}
	if verr := contracts.ValidateJSON(contracts.SchemaError, data); verr != nil {
		t.Fatalf("body not valid: %v", verr)
	}
	if strings.Contains(string(data), "hunter2") || strings.Contains(string(data), "pq:") {
		t.Fatalf("body leaks the cause: %s", data)
	}
	var body gen.ErrorBody
	_ = json.Unmarshal(data, &body)
	if body.Error.Code != "DATABASE_UNAVAILABLE" || body.Error.Hint == nil || body.Error.Details["service"] != "postgres" {
		t.Fatalf("unexpected body: %s", data)
	}
}

func TestOptionsAndIs(t *testing.T) {
	err := errs.New(gen.ErrDatasetNotFound, errs.WithMessage("No dataset version %s.", "ds_000000000000"), errs.WithHint("List them."))
	if err.Message != "No dataset version ds_000000000000." || err.Hint != "List them." {
		t.Fatalf("options not applied: %+v", err)
	}
	if !errs.Is(fmt.Errorf("x: %w", err), gen.ErrDatasetNotFound) || errs.Is(err, gen.ErrInternal) {
		t.Error("Is")
	}
}

func TestUnknownCodePanics(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("want a panic for an unknown code")
		}
	}()
	_ = errs.New("NOT_A_CODE")
}
