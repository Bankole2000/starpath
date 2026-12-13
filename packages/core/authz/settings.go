package authz

import (
	"strconv"
	"strings"
	"time"

	"github.com/Bankole2000/starpath/packages/contracts/gen"
	"github.com/Bankole2000/starpath/packages/core/errs"
)

// Settings are the authorization settings, each with its default (PRD BR-002, BR-005; M2
// wave contract).
type Settings struct {
	// CredentialTTL is how long a new credential lasts unless it names its own expiry
	// (CREDENTIAL_DEFAULT_TTL_DAYS, default 90 days).
	CredentialTTL time.Duration
	// DefaultLimit is every credential's rate limit unless its application sets one
	// (RATE_LIMIT_DEFAULT_RPS, default 50; RATE_LIMIT_DEFAULT_BURST, default 100).
	DefaultLimit Limit
	// SearchMaxResults is the largest page a list returns (SEARCH_MAX_RESULTS, default 50).
	SearchMaxResults int
	// VerifyCacheSize is how many verified credentials a process remembers, so each hash
	// is computed once (CREDENTIAL_VERIFY_CACHE_SIZE, default 10000; 0 turns it off).
	VerifyCacheSize int
}

// DefaultSettings are the settings with nothing set.
var DefaultSettings = Settings{
	CredentialTTL:    90 * 24 * time.Hour,
	DefaultLimit:     Limit{RPS: 50, Burst: 100},
	SearchMaxResults: 50,
	VerifyCacheSize:  10000,
}

// LoadSettings reads the settings from the environment through getenv. Values that are
// not whole numbers in range are CONFIG_INVALID, each problem listed.
func LoadSettings(getenv func(string) string) (Settings, error) {
	s := DefaultSettings
	var problems []map[string]string
	read := func(name string, minimum int, set func(int)) {
		raw := strings.TrimSpace(getenv(name))
		if raw == "" {
			return
		}
		n, err := strconv.Atoi(raw)
		if err != nil || n < minimum {
			problems = append(problems, map[string]string{"path": name, "source": "environment",
				"message": "Must be a whole number of at least " + strconv.Itoa(minimum) + "."})
			return
		}
		set(n)
	}
	read("CREDENTIAL_DEFAULT_TTL_DAYS", 1, func(n int) { s.CredentialTTL = time.Duration(n) * 24 * time.Hour })
	read("RATE_LIMIT_DEFAULT_RPS", 1, func(n int) { s.DefaultLimit.RPS = n })
	read("RATE_LIMIT_DEFAULT_BURST", 1, func(n int) { s.DefaultLimit.Burst = n })
	read("SEARCH_MAX_RESULTS", 1, func(n int) { s.SearchMaxResults = n })
	read("CREDENTIAL_VERIFY_CACHE_SIZE", 0, func(n int) { s.VerifyCacheSize = n })
	if len(problems) > 0 {
		return s, errs.New(gen.ErrConfigInvalid, errs.WithDetail("problems", problems))
	}
	return s, nil
}
