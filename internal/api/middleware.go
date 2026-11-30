package api

import (
	"net/http"
	"strings"

	"github.com/rs/zerolog/log"
)

// bearerAuth finds the request's key (HERALD_API_TOKEN is the full-access "admin" key; the
// scoped keys come from config). With no token and no keys configured the API is open, as
// before, and every request acts as admin.
func (s *Server) bearerAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.authDisabled {
			next.ServeHTTP(w, withKey(r, s.openKey))
			return
		}
		token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		k := s.lookupKey(token)
		if k == nil {
			log.Warn().Str("path", r.URL.Path).Str("remote", r.RemoteAddr).Msg("auth: unknown token")
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, withKey(r, k))
	})
}
