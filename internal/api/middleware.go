package api

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5/middleware"
	"github.com/google/uuid"
	"golang.org/x/time/rate"
)

type ctxKey string

const (
	ctxRequestID ctxKey = "request_id"
	ctxActor     ctxKey = "actor"
)

// noStore prevents browsers and intermediaries from caching API responses.
// Source health and run state change frequently; a cached response makes the
// UI show stale "no connector registered" errors after the worker is fixed.
func noStore(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		next.ServeHTTP(w, r)
	})
}

func requestID(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := strings.TrimSpace(r.Header.Get("X-Request-ID"))
		if id == "" {
			id = uuid.NewString()
		}
		w.Header().Set("X-Request-ID", id)
		ctx := context.WithValue(r.Context(), ctxRequestID, id)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func requestIDFrom(ctx context.Context) string {
	if v, ok := ctx.Value(ctxRequestID).(string); ok {
		return v
	}
	return ""
}

func accessLog(log *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			start := time.Now()
			ww := middleware.NewWrapResponseWriter(w, r.ProtoMajor)
			next.ServeHTTP(ww, r)
			log.Info("http request",
				"method", r.Method, "path", r.URL.Path, "status", ww.Status(),
				"bytes", ww.BytesWritten(), "duration_ms", time.Since(start).Milliseconds(),
				"request_id", requestIDFrom(r.Context()), "remote", r.RemoteAddr)
		})
	}
}

func cors(allowedOrigin string) func(http.Handler) http.Handler {
	allowAll := strings.TrimSpace(allowedOrigin) == "*"
	allowedSet := map[string]bool{}
	for _, part := range strings.Split(allowedOrigin, ",") {
		if o := strings.TrimSpace(part); o != "" {
			allowedSet[o] = true
		}
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			origin := strings.TrimSpace(r.Header.Get("Origin"))
			if origin != "" && (allowAll || allowedSet[origin]) {
				w.Header().Set("Access-Control-Allow-Origin", origin)
				w.Header().Set("Vary", "Origin")
				w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PATCH, DELETE, OPTIONS")
				w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization, X-API-Key, X-Admin-Key, X-Operator, X-Request-ID")
				w.Header().Set("Access-Control-Max-Age", "600")
			}
			if r.Method == http.MethodOptions {
				w.WriteHeader(http.StatusNoContent)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// apiKeyAuth protects all endpoints when an API key is configured. A valid
// admin key also grants access so operators do not need to send two keys for
// administrative calls.
func apiKeyAuth(key, adminKey string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		if key == "" {
			return next
		}
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !validKey(r, "X-API-Key", key) &&
				!(adminKey != "" && validKey(r, "X-Admin-Key", adminKey)) {
				writeError(w, r, http.StatusUnauthorized, "unauthorized", "valid API key required")
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// adminAuth protects mutations. When no admin key is configured, the API is in
// single-user local mode; this is logged at startup and documented in README.
func adminAuth(key string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		if key == "" {
			return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				actor := strings.TrimSpace(r.Header.Get("X-Operator"))
				if actor == "" {
					actor = "local-operator"
				}
				next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), ctxActor, actor)))
			})
		}
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !validKey(r, "X-Admin-Key", key) {
				writeError(w, r, http.StatusUnauthorized, "admin_required", "valid admin key required")
				return
			}
			actor := strings.TrimSpace(r.Header.Get("X-Operator"))
			if actor == "" {
				actor = "admin"
			}
			next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), ctxActor, actor)))
		})
	}
}

func validKey(r *http.Request, header, expected string) bool {
	if expected == "" {
		return false
	}
	got := strings.TrimSpace(r.Header.Get(header))
	if got == "" {
		if auth := strings.TrimSpace(r.Header.Get("Authorization")); len(auth) >= 7 && strings.EqualFold(auth[:7], "Bearer ") {
			got = strings.TrimSpace(auth[7:])
		}
	}
	if got == "" {
		return false
	}
	gotSum := sha256.Sum256([]byte(got))
	expSum := sha256.Sum256([]byte(expected))
	return subtle.ConstantTimeCompare(gotSum[:], expSum[:]) == 1
}

func actorFrom(r *http.Request) string {
	if v, ok := r.Context().Value(ctxActor).(string); ok && v != "" {
		return v
	}
	return "operator"
}

// rateLimiter is an in-memory per-IP token bucket. It is appropriate for the
// single-user MVP; multi-instance deployments need a shared limiter.
type rateLimiter struct {
	mu        sync.Mutex
	limit     rate.Limit
	burst     int
	clients   map[string]*clientBucket
	lastSweep time.Time
}

type clientBucket struct {
	limiter *rate.Limiter
	seen    time.Time
}

func newRateLimiter(perMinute int) *rateLimiter {
	if perMinute <= 0 {
		perMinute = 240
	}
	return &rateLimiter{
		limit:     rate.Limit(float64(perMinute) / 60.0),
		burst:     perMinute,
		clients:   map[string]*clientBucket{},
		lastSweep: time.Now(),
	}
}

func (l *rateLimiter) middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ip := clientIP(r)
		l.mu.Lock()
		b, ok := l.clients[ip]
		now := time.Now()
		if !ok {
			b = &clientBucket{limiter: rate.NewLimiter(l.limit, l.burst)}
			l.clients[ip] = b
		}
		b.seen = now
		if now.Sub(l.lastSweep) > 10*time.Minute {
			for k, v := range l.clients {
				if now.Sub(v.seen) > 30*time.Minute {
					delete(l.clients, k)
				}
			}
			l.lastSweep = now
		}
		allowed := b.limiter.Allow()
		l.mu.Unlock()
		if !allowed {
			w.Header().Set("Retry-After", "10")
			writeError(w, r, http.StatusTooManyRequests, "rate_limited", "too many requests")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func clientIP(r *http.Request) string {
	if r.RemoteAddr == "" {
		return "unknown"
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}
