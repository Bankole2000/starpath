package health_test

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Bankole2000/starpath/packages/contracts"
	"github.com/Bankole2000/starpath/packages/contracts/gen"
	"github.com/Bankole2000/starpath/packages/core/health"
	"github.com/Bankole2000/starpath/packages/core/log"
)

const timeout = 500 * time.Millisecond

// closedAddr returns an address nothing listens on.
func closedAddr(t *testing.T) string {
	t.Helper()
	l, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	_ = l.Close()
	return addr
}

// silentAddr accepts connections and never answers, like a hung server.
func silentAddr(t *testing.T) string {
	t.Helper()
	l, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var conns []net.Conn
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			conns = append(conns, c)
		}
	}()
	t.Cleanup(func() {
		_ = l.Close()
		for _, c := range conns {
			_ = c.Close()
		}
	})
	return l.Addr().String()
}

// fakeRedis answers AUTH (with password) and PING like Redis does.
func fakeRedis(t *testing.T, password string) string {
	t.Helper()
	l, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer func() { _ = c.Close() }()
				r := bufio.NewReader(c)
				authed := password == ""
				for {
					args, err := readCommand(r)
					if err != nil {
						return
					}
					switch strings.ToUpper(args[0]) {
					case "AUTH":
						if len(args) == 2 && args[1] == password {
							authed = true
							_, _ = c.Write([]byte("+OK\r\n"))
						} else {
							_, _ = c.Write([]byte("-WRONGPASS invalid username-password pair or user is disabled.\r\n"))
						}
					case "PING":
						if !authed {
							_, _ = c.Write([]byte("-NOAUTH Authentication required.\r\n"))
						} else {
							_, _ = c.Write([]byte("+PONG\r\n"))
						}
					}
				}
			}(c)
		}
	}()
	return l.Addr().String()
}

func readCommand(r *bufio.Reader) ([]string, error) {
	line, err := r.ReadString('\n')
	if err != nil {
		return nil, err
	}
	var n int
	if _, err := fmt.Sscanf(strings.TrimSpace(line), "*%d", &n); err != nil {
		return nil, err
	}
	args := make([]string, 0, n)
	for range n {
		if _, err := r.ReadString('\n'); err != nil { // $len
			return nil, err
		}
		v, err := r.ReadString('\n')
		if err != nil {
			return nil, err
		}
		args = append(args, strings.TrimRight(v, "\r\n"))
	}
	return args, nil
}

func detail(c gen.HealthCheck) string {
	if c.Detail == nil {
		return ""
	}
	return *c.Detail
}

func TestUnreachableDependenciesAreUnhealthyQuickly(t *testing.T) {
	closed := closedAddr(t)
	start := time.Now()
	s := health.Report(context.Background(), "pipeline", "0.1.0", health.Options{Timeout: timeout},
		health.Postgres("postgres", "postgres://starpath@"+closed+"/starpath?sslmode=disable&connect_timeout=1", "pw"),
		health.Redis("redis", "redis://"+closed+"/0", ""),
	)
	if health.Healthy(s) || s.Health != gen.ServiceHealthUnhealthy {
		t.Fatalf("want unhealthy, got %+v", s)
	}
	for _, c := range s.Checks {
		if c.Ok || detail(c) == "" {
			t.Errorf("%s: want a failed check with a reason, got %+v", c.Name, c)
		}
	}
	if took := time.Since(start); took > 3*timeout {
		t.Errorf("report took %s, longer than the timeout allows", took)
	}
}

func TestHungDependenciesTimeOut(t *testing.T) {
	silent := silentAddr(t)
	start := time.Now()
	s := health.Report(context.Background(), "pipeline", "", health.Options{Timeout: timeout},
		health.Postgres("postgres", "postgres://starpath@"+silent+"/starpath?sslmode=disable", ""),
		health.Redis("redis", "redis://"+silent+"/0", ""),
	)
	took := time.Since(start)
	if took > timeout+time.Second {
		t.Fatalf("report took %s; the %s timeout should bound it", took, timeout)
	}
	for _, c := range s.Checks {
		if c.Ok || !strings.Contains(detail(c), "no answer within") {
			t.Errorf("%s: want a timeout, got %+v", c.Name, c)
		}
	}
}

func TestCheckIgnoringItsContextStillTimesOut(t *testing.T) {
	stuck := health.Check{Name: "stuck", Run: func(context.Context) (string, error) {
		time.Sleep(5 * time.Second)
		return "", nil
	}}
	start := time.Now()
	s := health.Report(context.Background(), "x", "", health.Options{Timeout: timeout}, stuck)
	if time.Since(start) > timeout+time.Second || s.Checks[0].Ok {
		t.Fatalf("a stuck check held the report or passed: %+v", s)
	}
}

func TestRedisAuthentication(t *testing.T) {
	addr := fakeRedis(t, "right-password-123")
	for name, c := range map[string]struct {
		password string
		ok       bool
		want     string
	}{
		"right password": {"right-password-123", true, ""},
		"wrong password": {"wrong-password-456", false, "WRONGPASS"},
		"no password":    {"", false, "NOAUTH"},
	} {
		t.Run(name, func(t *testing.T) {
			r := &log.Redactor{}
			r.Add(c.password)
			s := health.Report(context.Background(), "x", "", health.Options{Timeout: timeout, Scrubber: r},
				health.Redis("redis", "redis://"+addr+"/0", c.password))
			got := s.Checks[0]
			if got.Ok != c.ok || !strings.Contains(detail(got), c.want) {
				t.Fatalf("got %+v", got)
			}
			if c.password != "" && strings.Contains(detail(got), c.password) {
				t.Fatalf("detail leaks the password: %q", detail(got))
			}
		})
	}
}

func TestReportMatchesTheStatusSchemaAndDirCheck(t *testing.T) {
	dir := t.TempDir()
	s := health.Report(context.Background(), "pipeline", "0.1.0", health.Options{},
		health.DirWritable("data-dir", dir),
		health.DirWritable("missing-dir", dir+"/nope"),
	)
	if !s.Checks[0].Ok || s.Checks[1].Ok || health.Healthy(s) {
		t.Fatalf("unexpected: %+v", s)
	}
	status := gen.Status{Deployment: "starpath", Healthy: false, Services: []gen.ServiceStatus{s}}
	data, err := json.Marshal(status)
	if err != nil {
		t.Fatal(err)
	}
	if err := contracts.ValidateJSON(contracts.SchemaStatus, data); err != nil {
		t.Fatalf("report does not match status.v1.json: %v\n%s", err, data)
	}
}

// Integration: the real services from docker-compose.yml (CI's packages job sets these).
func TestRealPostgresAndRedis(t *testing.T) {
	dbURL, redisURL := os.Getenv("STARPATH_TEST_DATABASE_URL"), os.Getenv("STARPATH_TEST_REDIS_URL")
	if dbURL == "" || redisURL == "" {
		t.Skip("STARPATH_TEST_DATABASE_URL and STARPATH_TEST_REDIS_URL not set (docker compose up -d)")
	}
	s := health.Report(context.Background(), "pipeline", "test", health.Options{Timeout: 5 * time.Second},
		health.Postgres("postgres", dbURL, ""),
		health.PostGIS("postgis-extension", dbURL, ""),
		health.Redis("redis", redisURL, ""),
	)
	for _, c := range s.Checks {
		if !c.Ok {
			t.Errorf("%s failed: %s", c.Name, detail(c))
		}
	}
	if !strings.HasPrefix(detail(s.Checks[0]), "PostgreSQL ") || !strings.HasPrefix(detail(s.Checks[1]), "PostGIS ") {
		t.Errorf("want versions in details, got %q and %q", detail(s.Checks[0]), detail(s.Checks[1]))
	}
}
