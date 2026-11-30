package api

import (
	"context"
	"fmt"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/elabx-org/herald/internal/audit"
	"github.com/elabx-org/herald/internal/cache"
	"github.com/elabx-org/herald/internal/config"
	"github.com/elabx-org/herald/internal/komodo"
	"github.com/elabx-org/herald/internal/provider"
	"github.com/elabx-org/herald/internal/provisioner"
	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/rs/zerolog/log"
)

const healthCacheTTL = 60 * time.Second

type Server struct {
	cfg     *config.Config
	router  *chi.Mux
	manager *provider.Manager
	auditor *audit.Logger
	cache   *cache.Store
	komodo  *komodo.Client
	prov    provisioner.Provisionable
	index   *Index

	keys         []*Key // HERALD_API_TOKEN ("admin") plus the scoped keys
	authDisabled bool   // no token and no keys: the API is open, every request acts as admin
	openKey      *Key

	healthMu        sync.RWMutex
	healthCached    *HealthResponse
	healthCheckedAt time.Time

	// stats — updated atomically on each materialize call
	statSyncs      atomic.Int64
	statResolved   atomic.Int64
	statCacheHits  atomic.Int64
	statStaleHits  atomic.Int64
	statFailed     atomic.Int64
}

func NewServer(cfg *config.Config, manager *provider.Manager) *Server {
	s := &Server{
		cfg:     cfg,
		manager: manager,
		index:   NewIndex(),
	}
	if cfg.APIToken != "" {
		s.keys = append(s.keys, adminKey(cfg.APIToken))
	}
	for _, kc := range cfg.Keys {
		if k, ok := keyFromConfig(kc); ok {
			s.keys = append(s.keys, k)
		}
	}
	s.authDisabled = cfg.APIToken == "" && len(cfg.Keys) == 0
	s.openKey = &Key{Name: "admin", admin: true}
	s.router = chi.NewRouter()
	s.router.Use(middleware.RequestID)
	s.router.Use(middleware.Recoverer)
	s.router.Use(middleware.Logger)
	s.mountRoutes()
	return s
}

func (s *Server) Router() http.Handler {
	return s.router
}

func (s *Server) SetAuditor(a *audit.Logger) {
	s.auditor = a
}

func (s *Server) SetCache(c *cache.Store) {
	s.cache = c
	s.index.SetDB(c.DB())
}

func (s *Server) SetKomodo(k *komodo.Client) {
	s.komodo = k
}

func (s *Server) SetProvisioner(p provisioner.Provisionable) {
	s.prov = p
}

func (s *Server) provisionerType() string {
	switch s.prov.(type) {
	case *provisioner.ConnectProvisioner:
		return "connect"
	case *provisioner.Provisioner:
		return "sdk"
	default:
		return ""
	}
}

func (s *Server) mountRoutes() {
	// Public (no auth)
	s.router.Get("/ping", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"ok":true}`))
	})
	s.router.Get("/v1/health", s.handleHealth)
	s.router.Get("/v1/stats", s.handleStats)

	// Protected routes (bearer token required when APIToken is set)
	s.router.Group(func(r chi.Router) {
		r.Use(s.bearerAuth)
		r.Use(func(next http.Handler) http.Handler {
			return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
				next.ServeHTTP(w, r)
			})
		})
		// Scoped keys are further limited inside the handlers (refs, stacks, items).
		r.With(s.requireCap("materialize")).Post("/v1/materialize/env", s.handleMaterializeEnv)
		r.With(s.requireCap("provision")).Post("/v1/provision", s.handleProvision)
		r.With(s.requireCap("rotate")).Post("/v1/rotate/{vault}/{itemID}", s.handleRotateVaultItem)
		// These see or touch every stack, so they need a full-access key.
		r.Group(func(r chi.Router) {
			r.Use(s.requireCap("admin"))
			r.Get("/v1/audit", s.handleAudit)
			r.Get("/v1/inventory", s.handleInventory)
			r.Get("/v1/inventory/{stack}", s.handleInventoryStack)
			r.Post("/v1/rotate/{itemID}", s.handleRotate) // no vault, so it can't be scoped
			r.Delete("/v1/cache/{stack}", s.handleCacheDelete)
			r.Delete("/v1/cache", s.handleCacheFlush)
		})
	})
}

func (s *Server) Start(ctx context.Context) error {
	addr := fmt.Sprintf("%s:%d", s.cfg.Server.Host, s.cfg.Server.Port)
	srv := &http.Server{
		Addr:         addr,
		Handler:      s.router,
		ReadTimeout:  15 * time.Second,
		WriteTimeout: 60 * time.Second,
		IdleTimeout:  60 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		log.Info().Str("addr", addr).Msg("herald listening")
		errCh <- srv.ListenAndServe()
	}()

	select {
	case <-ctx.Done():
		log.Info().Msg("shutting down")
		shutCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		return srv.Shutdown(shutCtx)
	case err := <-errCh:
		return err
	}
}
