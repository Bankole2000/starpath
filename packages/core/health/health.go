// Package health runs dependency checks and reports them as the service entry of
// packages/contracts status.v1.json (docs/ROADMAP.md, M1 wave contract).
package health

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/Bankole2000/starpath/packages/contracts/gen"
)

// DefaultTimeout bounds each check (HEALTH_CHECK_TIMEOUT).
const DefaultTimeout = 2 * time.Second

// Check is one dependency check. Run returns nil when the dependency is usable, or an
// error that says why not; its text becomes the check's detail, so it must not contain
// secrets. Detail, if set, describes a passing check (e.g. a version).
type Check struct {
	Name   string
	Run    func(ctx context.Context) (detail string, err error)
	Detail string
}

// Scrubber removes secrets from failure details; log.Redactor satisfies it.
type Scrubber interface{ Scrub(string) string }

// Options configures Report.
type Options struct {
	Timeout  time.Duration // per check; 0 means DefaultTimeout
	Scrubber Scrubber      // optional
}

// Report runs every check in parallel, each bounded by the timeout, and returns the
// service's status: state running, health healthy when every check passes, otherwise
// unhealthy. Checks appear in the order given.
func Report(ctx context.Context, service, version string, opts Options, checks ...Check) gen.ServiceStatus {
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	results := make([]gen.HealthCheck, len(checks))
	var wg sync.WaitGroup
	for i, c := range checks {
		wg.Add(1)
		go func() {
			defer wg.Done()
			results[i] = run(ctx, c, timeout, opts.Scrubber)
		}()
	}
	wg.Wait()

	status := gen.ServiceStatus{
		Name:   service,
		State:  gen.ServiceStateRunning,
		Health: gen.ServiceHealthHealthy,
		Checks: results,
	}
	if version != "" {
		status.Version = &version
	}
	for _, r := range results {
		if !r.Ok {
			status.Health = gen.ServiceHealthUnhealthy
		}
	}
	return status
}

// Healthy reports whether every check passed.
func Healthy(s gen.ServiceStatus) bool { return s.Health == gen.ServiceHealthHealthy }

func run(ctx context.Context, c Check, timeout time.Duration, scrub Scrubber) gen.HealthCheck {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	type outcome struct {
		detail string
		err    error
	}
	done := make(chan outcome, 1)
	go func() {
		d, err := c.Run(ctx)
		done <- outcome{d, err}
	}()

	var o outcome
	select {
	case o = <-done:
	case <-ctx.Done():
		// A check that ignores its context still can't hold the report up.
		o = outcome{err: ctx.Err()}
	}

	result := gen.HealthCheck{Name: c.Name, Ok: o.err == nil}
	detail := o.detail
	switch {
	case errors.Is(o.err, context.DeadlineExceeded):
		detail = fmt.Sprintf("no answer within %s", timeout)
	case o.err != nil:
		detail = o.err.Error()
	case detail == "":
		detail = c.Detail
	}
	if scrub != nil {
		detail = scrub.Scrub(detail)
	}
	if detail != "" {
		result.Detail = &detail
	}
	return result
}

// DirWritable checks that dir exists and a file can be created in it.
func DirWritable(name, dir string) Check {
	return Check{Name: name, Run: func(context.Context) (string, error) {
		info, err := os.Stat(dir)
		if err != nil {
			return "", fmt.Errorf("%s: %w", dir, errors.Unwrap(err))
		}
		if !info.IsDir() {
			return "", fmt.Errorf("%s is not a folder", dir)
		}
		f, err := os.CreateTemp(dir, ".starpath-health-*")
		if err != nil {
			return "", fmt.Errorf("%s is not writable", dir)
		}
		name := f.Name()
		_ = f.Close()
		_ = os.Remove(name)
		return filepath.Clean(dir), nil
	}}
}
