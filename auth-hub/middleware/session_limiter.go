package middleware

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"

	"github.com/labstack/echo/v5"
	"golang.org/x/time/rate"
)

// SessionLimiter gives proven sessions their own allowance; all other cookies share their caller's.
type SessionLimiter struct {
	callers  *RateLimiter
	sessions *RateLimiter
	key      []byte
}

// NewSessionLimiter applies the same rate and burst to callers and sessions.
func NewSessionLimiter(r rate.Limit, burst int) *SessionLimiter {
	key := make([]byte, sha256.Size)
	_, _ = rand.Read(key) // never returns an error
	return &SessionLimiter{
		callers:  NewRateLimiter(r, burst),
		sessions: NewRateLimiter(r, burst),
		key:      key,
	}
}

// Validating limits a route that succeeds only for a valid session.
func (sl *SessionLimiter) Validating() echo.MiddlewareFunc {
	return sl.middleware(true)
}

// Middleware limits a route whose success says nothing about the session.
func (sl *SessionLimiter) Middleware() echo.MiddlewareFunc {
	return sl.middleware(false)
}

func (sl *SessionLimiter) middleware(successProvesSession bool) echo.MiddlewareFunc {
	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c *echo.Context) error {
			var session string
			if cookie, err := c.Cookie("ory_kratos_session"); err == nil {
				session = sl.sessionKey(cookie.Value)
			}

			limiter := sl.sessions.knownLimiter(session)
			if limiter == nil {
				limiter = sl.callers.getLimiter(callerAddress(c))
			}
			if !limiter.Allow() {
				return tooManyRequests(c, limiter.Limit())
			}

			if err := next(c); err != nil {
				return err
			}
			if successProvesSession {
				sl.sessions.getLimiter(session)
			}
			return nil
		}
	}
}

// sessionKey keeps the cookie itself out of the limiter's memory.
func (sl *SessionLimiter) sessionKey(cookie string) string {
	mac := hmac.New(sha256.New, sl.key)
	mac.Write([]byte(cookie))
	return string(mac.Sum(nil))
}
