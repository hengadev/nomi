package httpx

import (
	"net/http"
	"strings"
)

// RequireToken gates every request behind a static bearer token. If token is
// empty the middleware is a no-op so local development works with no
// environment set. When the token is present it accepts either an
// Authorization: Bearer <token> header or a nomi_token cookie — the Bearer
// header is used by SSR fetch calls that SvelteKit injects it into, and the
// cookie is sent automatically by the browser on client-side fetches.
func RequireToken(token string, next http.Handler) http.Handler {
	if token == "" {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if bearerMatches(r, token) || cookieMatches(r, token) {
			next.ServeHTTP(w, r)
			return
		}
		WriteError(w, http.StatusUnauthorized, "unauthorized")
	})
}

func bearerMatches(r *http.Request, token string) bool {
	auth := r.Header.Get("Authorization")
	return strings.HasPrefix(auth, "Bearer ") && auth[len("Bearer "):] == token
}

func cookieMatches(r *http.Request, token string) bool {
	c, err := r.Cookie("nomi_token")
	return err == nil && c.Value == token
}
