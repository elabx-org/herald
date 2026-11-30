package api

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"net/http"

	"github.com/elabx-org/herald/internal/audit"
	"github.com/elabx-org/herald/internal/config"
	"github.com/rs/zerolog/log"
)

// Key is the API key a request authenticated with.
type Key struct {
	Name     string
	hash     [32]byte
	admin    bool
	caps     map[string]bool
	prefixes [][]string // allow_refs, split into segments
	stacks   map[string]bool
}

// adminKey stands for HERALD_API_TOKEN, and for every request when auth is off.
func adminKey(token string) *Key {
	return &Key{Name: "admin", hash: sha256.Sum256([]byte(token)), admin: true}
}

func keyFromConfig(c config.KeyConfig) (*Key, bool) {
	raw, err := hex.DecodeString(c.TokenSHA256)
	if err != nil || len(raw) != 32 {
		log.Error().Str("key", c.Name).Msg("auth: key has an invalid token_sha256 — ignored")
		return nil, false
	}
	k := &Key{Name: c.Name, caps: map[string]bool{}, stacks: map[string]bool{}}
	copy(k.hash[:], raw)
	for _, cp := range c.Can {
		k.caps[cp] = true
	}
	k.admin = k.caps["admin"]
	for _, p := range c.AllowRefs {
		segs, err := config.ParseRefPrefix(p)
		if err != nil {
			log.Error().Err(err).Str("key", c.Name).Msg("auth: invalid allow_refs entry — key ignored")
			return nil, false
		}
		k.prefixes = append(k.prefixes, segs)
	}
	stacks := c.Stacks
	if len(stacks) == 0 {
		stacks = []string{c.Name}
	}
	for _, s := range stacks {
		k.stacks[s] = true
	}
	return k, true
}

// Can reports whether the key holds a capability (admin holds them all).
func (k *Key) Can(capability string) bool { return k.admin || k.caps[capability] }

// AllowsRef: one of the key's prefixes matches vault/item/field segment by segment.
// Names are compared exactly, so op://HomeLab/Tesco/ doesn't cover op://HomeLab/TescoOld/.
func (k *Key) AllowsRef(vault, item, field string) bool {
	if k.admin {
		return true
	}
	ref := []string{vault, item, field}
	for _, p := range k.prefixes {
		if matchSegments(p, ref) {
			return true
		}
	}
	return false
}

// AllowsItem: a prefix covers the whole item (every field of it), as rotation needs.
func (k *Key) AllowsItem(vault, item string) bool {
	if k.admin {
		return true
	}
	for _, p := range k.prefixes {
		if len(p) <= 2 && matchSegments(p, []string{vault, item}) {
			return true
		}
	}
	return false
}

func (k *Key) AllowsStack(stack string) bool { return k.admin || k.stacks[stack] }

func matchSegments(prefix, ref []string) bool {
	if len(prefix) > len(ref) {
		return false
	}
	for i, s := range prefix {
		if s != ref[i] {
			return false
		}
	}
	return true
}

type keyCtx struct{}

// keyFrom returns the request's key. Routes behind bearerAuth always have one; anything
// else gets a key with no rights.
func keyFrom(r *http.Request) *Key {
	if k, ok := r.Context().Value(keyCtx{}).(*Key); ok && k != nil {
		return k
	}
	return &Key{Name: "none", caps: map[string]bool{}, stacks: map[string]bool{}}
}

func withKey(r *http.Request, k *Key) *http.Request {
	return r.WithContext(context.WithValue(r.Context(), keyCtx{}, k))
}

// lookupKey compares the token's hash with every key in constant time.
func (s *Server) lookupKey(token string) *Key {
	if token == "" {
		return nil
	}
	sum := sha256.Sum256([]byte(token))
	var found *Key
	for _, k := range s.keys {
		if subtle.ConstantTimeCompare(sum[:], k.hash[:]) == 1 {
			found = k
		}
	}
	return found
}

// requireCap refuses requests whose key lacks the capability.
func (s *Server) requireCap(capability string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			k := keyFrom(r)
			if !k.Can(capability) {
				log.Warn().Str("key", k.Name).Str("path", r.URL.Path).Str("needs", capability).Msg("auth: capability refused")
				http.Error(w, "forbidden: this key can't "+capability, http.StatusForbidden)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// refuse answers 403 and records the attempt (refs and stack names only, never values).
func (s *Server) refuse(w http.ResponseWriter, k *Key, action, stack, why string) {
	log.Warn().Str("key", k.Name).Str("action", action).Str("stack", stack).Msg("auth: refused — " + why)
	if s.auditor != nil {
		s.auditor.Log(audit.Entry{Action: action + "-denied", Stack: stack, Key: k.Name, Error: why})
	}
	http.Error(w, "forbidden: "+why, http.StatusForbidden)
}
