package authz

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"fmt"
	"regexp"
	"strings"
	"sync"

	"golang.org/x/crypto/argon2"

	"github.com/Bankole2000/starpath/packages/contracts/gen"
	"github.com/Bankole2000/starpath/packages/core/errs"
)

// Token is a credential as its holder sends it: sp_<kind>_<prefix>_<secret>. The prefix is
// stored and shown in lists; the secret is shown once and stored only as an argon2id hash.
type Token struct {
	Type   PrincipalType
	Prefix string
	Secret string
}

// String is the whole credential. It is a secret: never log it.
func (t Token) String() string { return "sp_" + kinds[t.Type] + "_" + t.Prefix + "_" + t.Secret }

const prefixAlphabet = "abcdefghijklmnopqrstuvwxyz0123456789"

// PrefixLength and SecretBytes are fixed by the credential format (M2 wave contract).
const (
	PrefixLength = 8
	SecretBytes  = 32
)

// NewToken returns a new random credential for a principal of type t.
func NewToken(t PrincipalType) (Token, error) {
	if _, ok := kinds[t]; !ok {
		return Token{}, errs.New(gen.ErrInternal, errs.WithMessage("Unknown principal type."))
	}
	prefix := make([]byte, PrefixLength)
	for i := range prefix {
		// Rejection sampling keeps every character equally likely: 252 = 7 × 36.
		for {
			var b [1]byte
			if _, err := rand.Read(b[:]); err != nil {
				return Token{}, errs.Wrap(gen.ErrInternal, err)
			}
			if b[0] < 252 {
				prefix[i] = prefixAlphabet[int(b[0])%len(prefixAlphabet)]
				break
			}
		}
	}
	secret := make([]byte, SecretBytes)
	if _, err := rand.Read(secret); err != nil {
		return Token{}, errs.Wrap(gen.ErrInternal, err)
	}
	return Token{Type: t, Prefix: string(prefix), Secret: base64.RawURLEncoding.EncodeToString(secret)}, nil
}

var tokenPattern = regexp.MustCompile(`^sp_(op|app|agt)_([a-z0-9]{8})_([A-Za-z0-9_-]{43})$`)

// ParseToken reads a credential. Anything else is AUTH_UNAUTHENTICATED, with no hint of what
// was wrong.
func ParseToken(s string) (Token, error) {
	m := tokenPattern.FindStringSubmatch(s)
	if m == nil {
		return Token{}, unauthenticated()
	}
	for t, k := range kinds {
		if k == m[1] {
			return Token{Type: t, Prefix: m[2], Secret: m[3]}, nil
		}
	}
	return Token{}, unauthenticated()
}

// BearerToken returns the credential of an Authorization header value ("Bearer <credential>").
func BearerToken(header string) (Token, error) {
	scheme, cred, ok := strings.Cut(header, " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") {
		return Token{}, unauthenticated()
	}
	return ParseToken(strings.TrimSpace(cred))
}

func unauthenticated() error {
	return errs.New(gen.ErrAuthUnauthenticated)
}

// HashParams are the argon2id parameters of new hashes. Stored hashes carry their own, so
// these can be raised later without invalidating existing credentials.
type HashParams struct {
	Memory  uint32 // KiB
	Time    uint32
	Threads uint8
	KeyLen  uint32
	SaltLen int
}

// DefaultHashParams follow the OWASP minimum for argon2id (19 MiB, 2 passes, 1 thread). The
// secrets are 256 random bits, so the hash guards against a leaked table, not guessing.
var DefaultHashParams = HashParams{Memory: 19 * 1024, Time: 2, Threads: 1, KeyLen: 32, SaltLen: 16}

// HashSecret returns the argon2id hash of secret in the PHC string format.
func HashSecret(secret string, p HashParams) (string, error) {
	salt := make([]byte, p.SaltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", errs.Wrap(gen.ErrInternal, err)
	}
	key := argon2.IDKey([]byte(secret), salt, p.Time, p.Memory, p.Threads, p.KeyLen)
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s", argon2.Version, p.Memory, p.Time, p.Threads,
		base64.RawStdEncoding.EncodeToString(salt), base64.RawStdEncoding.EncodeToString(key)), nil
}

// VerifySecret reports whether secret matches an argon2id hash from HashSecret. A hash it
// can't read never matches.
func VerifySecret(secret, encoded string) bool {
	parts := strings.Split(encoded, "$")
	if len(parts) != 6 || parts[1] != "argon2id" || parts[2] != fmt.Sprintf("v=%d", argon2.Version) {
		return false
	}
	var memory, passes uint32
	var threads uint8
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &memory, &passes, &threads); err != nil ||
		memory == 0 || memory > 1<<21 || passes == 0 || passes > 16 || threads == 0 {
		return false
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil {
		return false
	}
	want, err := base64.RawStdEncoding.DecodeString(parts[5])
	if err != nil || len(want) == 0 || len(want) > 128 {
		return false
	}
	got := argon2.IDKey([]byte(secret), salt, passes, memory, threads, uint32(len(want))) //nolint:gosec // at most 128
	return subtle.ConstantTimeCompare(got, want) == 1
}

// verifyCache remembers which (secret, hash) pairs verified, so a credential's argon2id hash
// is computed once per process rather than on every request. It holds SHA-256 digests,
// never secrets, and only results: the credential row (revocation, expiry, scopes) is still
// read on every request. When full, it starts over.
type verifyCache struct {
	mu   sync.Mutex
	max  int
	seen map[[32]byte]struct{}
}

func newVerifyCache(maxEntries int) *verifyCache {
	return &verifyCache{max: maxEntries, seen: map[[32]byte]struct{}{}}
}

func cacheKey(secret, encoded string) [32]byte {
	return sha256.Sum256([]byte(encoded + "\x00" + secret))
}

func (c *verifyCache) verify(secret, encoded string) bool {
	if c == nil || c.max <= 0 {
		return VerifySecret(secret, encoded)
	}
	key := cacheKey(secret, encoded)
	c.mu.Lock()
	_, ok := c.seen[key]
	c.mu.Unlock()
	if ok {
		return true
	}
	if !VerifySecret(secret, encoded) {
		return false
	}
	c.mu.Lock()
	if len(c.seen) >= c.max {
		c.seen = map[[32]byte]struct{}{}
	}
	c.seen[key] = struct{}{}
	c.mu.Unlock()
	return true
}
