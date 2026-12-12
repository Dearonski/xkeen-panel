package server

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"log"
	"net/http"
	"time"
	"xkeen-panel/internal/api"
	"xkeen-panel/internal/auth"
	"xkeen-panel/internal/coreupdate"
	"xkeen-panel/internal/geoip"
	"xkeen-panel/internal/infraupdate"
	"xkeen-panel/internal/keenetic"
	"xkeen-panel/internal/models"
	"xkeen-panel/internal/monitor"
	"xkeen-panel/internal/sse"
	"xkeen-panel/internal/updater"
	"xkeen-panel/internal/xkeen"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
)

type Server struct {
	config       *models.Config
	userManager  *auth.UserManager
	subscription *xkeen.SubscriptionManager
	watchdog     *monitor.Watchdog
	detector     *xkeen.Detector
	pool         *xkeen.PoolStore
	sites        *xkeen.SiteManager
	geoip        *geoip.Matcher
	eventBus     *sse.EventBus
	updater      *updater.Updater
	coreUpdater  *coreupdate.Updater
	infraUpdater *infraupdate.Updater
	settings     *api.PanelSettingsHandler
	frontendFS   fs.FS
}

func New(cfg *models.Config, um *auth.UserManager, sub *xkeen.SubscriptionManager, wd *monitor.Watchdog, det *xkeen.Detector, pool *xkeen.PoolStore, sites *xkeen.SiteManager, matcher *geoip.Matcher, bus *sse.EventBus, upd *updater.Updater, core *coreupdate.Updater, infra *infraupdate.Updater, settings *api.PanelSettingsHandler, frontendFS fs.FS) *Server {
	return &Server{
		config:       cfg,
		userManager:  um,
		subscription: sub,
		watchdog:     wd,
		detector:     det,
		pool:         pool,
		sites:        sites,
		geoip:        matcher,
		eventBus:     bus,
		updater:      upd,
		coreUpdater:  core,
		infraUpdater: infra,
		settings:     settings,
		frontendFS:   frontendFS,
	}
}

func (s *Server) Handler() http.Handler {
	r := chi.NewRouter()

	// Middleware
	r.Use(middleware.Logger)
	r.Use(middleware.Recoverer)

	// Login rate limiter: 5 attempts per minute
	rateLimiter := api.NewRateLimiter(5, time.Minute)

	// Handlers
	authHandler := api.NewAuthHandler(s.userManager, rateLimiter, s.config)
	webAuthnHandler := api.NewWebAuthnHandler(s.userManager, rateLimiter, s.config)
	updateHandler := api.NewUpdateHandler(s.updater)
	coreUpdateHandler := api.NewCoreUpdateHandler(s.coreUpdater)
	infraUpdateHandler := api.NewInfraUpdateHandler(s.infraUpdater)
	devicesHandler := api.NewDevicesHandler(s.detector, keenetic.DefaultAddr)
	setupHandler := api.NewSetupHandler(s.detector, s.subscription, s.watchdog, devicesHandler)
	sitesHandler := api.NewSitesHandler(s.sites)
	handlers := api.NewHandlers(s.config, s.subscription, s.watchdog, s.detector, s.pool, s.geoip)

	// API routes
	r.Route("/api", func(r chi.Router) {
		// Authentication, no JWT required
		r.Route("/auth", func(r chi.Router) {
			r.Get("/status", authHandler.HandleAuthStatus)
			r.Post("/setup", authHandler.HandleSetup)
			r.Post("/setup/confirm", authHandler.HandleSetupConfirm)
			r.With(api.RateLimitMiddleware(rateLimiter, s.config.TrustProxyHeaders)).Post("/login", authHandler.HandleLogin)
			r.With(api.RateLimitMiddleware(rateLimiter, s.config.TrustProxyHeaders)).Post("/login/passkey/begin", webAuthnHandler.HandleLoginBegin)
			r.With(api.RateLimitMiddleware(rateLimiter, s.config.TrustProxyHeaders)).Post("/login/passkey/finish", webAuthnHandler.HandleLoginFinish)
		})

		// SSE routes: JWT required, no timeout
		r.Group(func(r chi.Router) {
			r.Use(api.AuthMiddleware(s.userManager))

			r.Get("/events", sse.HandleEvents(s.eventBus, s.watchdog))
			r.Get("/servers/check", sse.HandleStreamLatency(s.subscription, s.config.ProbeConcurrency, time.Duration(s.config.ProbeTimeoutMs)*time.Millisecond))
		})

		// Protected REST routes: JWT and a timeout
		r.Group(func(r chi.Router) {
			r.Use(api.AuthMiddleware(s.userManager))
			r.Use(middleware.Timeout(30 * time.Second))

			r.Get("/status", handlers.HandleStatus)

			r.Get("/subscription", handlers.HandleGetSubscription)
			r.Post("/subscription", handlers.HandleUpdateSubscription)
			r.Post("/subscription/refresh", handlers.HandleRefreshSubscription)
			r.Post("/subscriptions", handlers.HandleAddSubscription)
			r.Put("/subscriptions/{id}", handlers.HandlePatchSubscription)
			r.Delete("/subscriptions/{id}", handlers.HandleDeleteSubscription)

			r.Get("/servers", handlers.HandleGetServers)
			r.Post("/servers/select", handlers.HandleSelectServer)
			r.Post("/servers/check", handlers.HandleCheckServers)
			r.Post("/servers/country", handlers.HandleSetCountry)

			// Passkey management
			r.Post("/account/passkey/register/begin", webAuthnHandler.HandleRegisterBegin)
			r.Post("/account/passkey/register/finish", webAuthnHandler.HandleRegisterFinish)
			r.Get("/account/passkey", webAuthnHandler.HandlePasskeyList)
			r.Delete("/account/passkey", webAuthnHandler.HandlePasskeyDelete)

			r.Post("/xkeen/restart", handlers.HandleRestart)
			r.Post("/xkeen/start", handlers.HandleStart)
			r.Post("/xkeen/stop", handlers.HandleStop)
			r.Post("/xkeen/selftest", handlers.HandleSelfTest)

			r.Get("/xkeen/settings", handlers.HandleGetSettings)
			r.Put("/xkeen/settings", handlers.HandleUpdateSettings)
			r.Get("/xkeen/lists/{name}", handlers.HandleGetList)
			r.Put("/xkeen/lists/{name}", handlers.HandleUpdateList)

			r.Post("/mihomo/sync", handlers.HandleMihomoSync)

			r.Get("/setup/state", setupHandler.HandleState)
			r.Post("/setup/policy", setupHandler.HandlePolicy)
			r.Post("/setup/finish", setupHandler.HandleFinish)

			r.Get("/panel/settings", s.settings.HandleGet)
			r.Put("/panel/settings", s.settings.HandlePut)

			r.Get("/devices", devicesHandler.HandleList)
			r.Post("/devices/vpn", devicesHandler.HandleSetVPN)
			r.Post("/devices/new", devicesHandler.HandleNewDevicesVPN)

			r.Get("/pool", handlers.HandlePoolStatus)
			r.Post("/pool/enable", handlers.HandlePoolEnable)
			r.Post("/pool/disable", handlers.HandlePoolDisable)
			r.Post("/pool/sync", handlers.HandlePoolSync)
			r.Post("/pool/pin", handlers.HandlePoolPin)
			r.Post("/pool/auto", handlers.HandlePoolAuto)
			r.Post("/pool/members", handlers.HandlePoolMember)

			r.Get("/sites", sitesHandler.HandleList)
			r.Post("/sites", sitesHandler.HandleCreate)
			r.Post("/sites/{id}/check", sitesHandler.HandleCheck)
			r.Delete("/sites/{id}", sitesHandler.HandleDelete)
			r.Post("/sites/{id}/lock", sitesHandler.HandleLock)
			r.Put("/sites/{id}/source", sitesHandler.HandleSource)
			r.Get("/sites/sources", sitesHandler.HandleSources)
			r.Delete("/sites/{id}/lock", sitesHandler.HandleUnlock)

			r.Get("/update", updateHandler.HandleStatus)
			r.Post("/update/check", updateHandler.HandleCheck)
			r.Post("/update/apply", updateHandler.HandleApply)
			r.Put("/update/settings", updateHandler.HandleSettings)
			r.Get("/core/update", coreUpdateHandler.HandleStatus)
			r.Post("/core/update/check", coreUpdateHandler.HandleCheck)
			r.Post("/core/update/apply", coreUpdateHandler.HandleApply)
			r.Get("/infra/update", infraUpdateHandler.HandleStatus)
			r.Post("/infra/update/check", infraUpdateHandler.HandleCheck)
			r.Post("/infra/update/{item}/apply", infraUpdateHandler.HandleApply)

			r.Get("/logs", handlers.HandleLogs)

			// Watchdog toggle
			r.Post("/watchdog/toggle", func(w http.ResponseWriter, r *http.Request) {
				var req struct {
					Active bool `json:"active"`
				}
				if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(http.StatusBadRequest)
					json.NewEncoder(w).Encode(map[string]string{"error": "неверный формат"})
					return
				}
				s.watchdog.SetActive(req.Active)
				w.Header().Set("Content-Type", "application/json")
				json.NewEncoder(w).Encode(map[string]bool{"active": req.Active})
			})
		})
	})

	// SPA fallback: serve the frontend
	if s.frontendFS != nil {
		fileServer := http.FileServer(http.FS(s.frontendFS))
		r.Get("/*", func(w http.ResponseWriter, r *http.Request) {
			// Try to serve a static file
			path := r.URL.Path
			if path == "/" {
				path = "/index.html"
			}

			// Check whether the file exists
			f, err := s.frontendFS.Open(path[1:]) // drop the leading /
			if err == nil {
				f.Close()
				fileServer.ServeHTTP(w, r)
				return
			}

			// SPA fallback: serve index.html
			r.URL.Path = "/"
			fileServer.ServeHTTP(w, r)
		})
	}

	return r
}

func (s *Server) Start() error {
	addr := fmt.Sprintf(":%d", s.config.Port)
	log.Printf("Сервер запущен на %s", addr)
	return http.ListenAndServe(addr, s.Handler())
}
