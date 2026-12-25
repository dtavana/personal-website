package middleware

import (
	"crypto/subtle"
	"net/http"
	"strings"
)

// BearerAuth returns HTTP middleware that requires a matching Bearer token.
// It uses constant-time comparison to avoid timing side channels.
// If expectedToken is empty, all requests are rejected with 401 Unauthorized.
func BearerAuth(expectedToken string) func(http.Handler) http.Handler {
	expected := []byte(expectedToken)

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if len(expected) == 0 {
				http.Error(w, "unauthorized: auth token not configured", http.StatusUnauthorized)
				return
			}

			header := r.Header.Get("Authorization")
			token, ok := strings.CutPrefix(header, "Bearer ")
			if !ok || token == "" {
				w.Header().Set("WWW-Authenticate", `Bearer realm="api"`)
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}

			if subtle.ConstantTimeCompare([]byte(token), expected) != 1 {
				w.Header().Set("WWW-Authenticate", `Bearer realm="api"`)
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}

			next.ServeHTTP(w, r)
		})
	}
}
