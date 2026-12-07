package agent

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/labstack/echo/v4"
)

const (
	maxFailures = 5
	failWindow  = time.Minute
	banFor      = 5 * time.Minute
)

// Auth validates bearer tokens. Only the SHA-256 of the token is stored.
type Auth struct {
	hash [32]byte

	mu     sync.Mutex
	fails  map[string][]time.Time
	banned map[string]time.Time
}

// LoadOrCreateAuth loads the stored token hash, or creates a fresh token.
// The plaintext token is returned only when newly generated.
func LoadOrCreateAuth(s Settings) (*Auth, string, error) {
	path := filepath.Join(s.DataDir, "token.sha256")
	a := &Auth{fails: map[string][]time.Time{}, banned: map[string]time.Time{}}
	if b, err := os.ReadFile(path); err == nil && !s.RotateToken {
		raw, err := hex.DecodeString(strings.TrimSpace(string(b)))
		if err == nil && len(raw) == 32 {
			copy(a.hash[:], raw)
			return a, "", nil
		}
	}
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return nil, "", err
	}
	token := "dx_" + hex.EncodeToString(buf)
	a.hash = sha256.Sum256([]byte(token))
	if err := os.MkdirAll(s.DataDir, 0o700); err != nil {
		return nil, "", err
	}
	if err := os.WriteFile(path, []byte(hex.EncodeToString(a.hash[:])), 0o600); err != nil {
		return nil, "", err
	}
	return a, token, nil
}

func clientIP(r *http.Request) string {
	h, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return h
}

func (a *Auth) isBanned(ip string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	until, ok := a.banned[ip]
	if ok && time.Now().Before(until) {
		return true
	}
	delete(a.banned, ip)
	return false
}

func (a *Auth) recordFailure(ip string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	now := time.Now()
	recent := a.fails[ip][:0]
	for _, t := range a.fails[ip] {
		if now.Sub(t) < failWindow {
			recent = append(recent, t)
		}
	}
	recent = append(recent, now)
	a.fails[ip] = recent
	if len(recent) >= maxFailures {
		a.banned[ip] = now.Add(banFor)
		delete(a.fails, ip)
		log.Printf("[Security] %s banned for %s after repeated auth failures", ip, banFor)
	}
}

func (a *Auth) valid(token string) bool {
	sum := sha256.Sum256([]byte(token))
	return subtle.ConstantTimeCompare(sum[:], a.hash[:]) == 1
}

// Middleware enforces bearer authentication with brute-force protection.
func (a *Auth) Middleware(next echo.HandlerFunc) echo.HandlerFunc {
	return func(c echo.Context) error {
		ip := clientIP(c.Request())
		if a.isBanned(ip) {
			return c.JSON(http.StatusTooManyRequests, map[string]string{"error": "too many failed attempts"})
		}
		h := c.Request().Header.Get("Authorization")
		token, ok := strings.CutPrefix(h, "Bearer ")
		if !ok || !a.valid(token) {
			a.recordFailure(ip)
			log.Printf("[Security] auth failure from %s on %s %s", ip, c.Request().Method, c.Request().URL.Path)
			return c.JSON(http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
		}
		return next(c)
	}
}

// Audit logs every mutating request after it completes.
func Audit(next echo.HandlerFunc) echo.HandlerFunc {
	return func(c echo.Context) error {
		err := next(c)
		r := c.Request()
		if r.Method != http.MethodGet {
			log.Printf("[Audit] ip=%s %s %s status=%d", clientIP(r), r.Method, r.URL.Path, c.Response().Status)
		}
		return err
	}
}

// ReadOnly rejects every non-GET request when the agent is in read-only mode.
func ReadOnly(enabled bool) echo.MiddlewareFunc {
	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c echo.Context) error {
			if enabled && c.Request().Method != http.MethodGet {
				return c.JSON(http.StatusForbidden, map[string]string{"error": "agent is in read-only mode"})
			}
			return next(c)
		}
	}
}
