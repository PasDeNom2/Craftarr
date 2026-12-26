// Package api expose l'API HTTP (Huma v2 : handlers typés, OpenAPI 3.1 générée depuis les types Go)
// et sert l'interface web embarquée.
package api

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humago"

	"github.com/craftarr/craftarr/v2/internal/auth"
	"github.com/craftarr/craftarr/v2/internal/automation"
	"github.com/craftarr/craftarr/v2/internal/backup"
	"github.com/craftarr/craftarr/v2/internal/config"
	"github.com/craftarr/craftarr/v2/internal/hub"
	"github.com/craftarr/craftarr/v2/internal/install"
	"github.com/craftarr/craftarr/v2/internal/notify"
	"github.com/craftarr/craftarr/v2/internal/players"
	"github.com/craftarr/craftarr/v2/internal/router"
	"github.com/craftarr/craftarr/v2/internal/secret"
	"github.com/craftarr/craftarr/v2/internal/selfupdate"
	"github.com/craftarr/craftarr/v2/internal/servers"
	"github.com/craftarr/craftarr/v2/internal/store"
	"github.com/craftarr/craftarr/v2/internal/tasks"
	"github.com/craftarr/craftarr/v2/internal/world"
)

// Version est injectée à la compilation (-ldflags "-X …/api.Version=…").
var Version = "2.0.0-dev"

type Server struct {
	cfg     *config.Config
	store   *store.Store
	log     *slog.Logger
	userLim *auth.Limiter // échecs de connexion par nom de compte
	ipLim   *auth.Limiter // échecs de connexion par adresse IP
	started time.Time
	API     huma.API
	handler http.Handler

	mgr      *servers.Manager
	versions *servers.Versions
	hub      *hub.Hub
	inst     *install.Service
	tasks    *tasks.Runner
	backups  *backup.Service
	players  *players.Service
	autos    *automation.Service
	notify   *notify.Service
	world    *world.Service
	box      *secret.Box // chiffrement des secrets TOTP (nil : double authentification indisponible)

	mfaMu   sync.Mutex
	router  *router.Service
	tickets map[string]*mfaTicket // connexion en attente du second facteur, par empreinte du ticket
	setup   setupState
	updater *selfupdate.Service

	creating sync.Mutex // une création de serveur à la fois : le port choisi est encore libre à l'enregistrement
}

// metaPublic : opération accessible sans session. metaNoKey : opération refusée à une clé d'API (comptes,
// clés, mot de passe) : une clé volée ne doit pas pouvoir créer d'autres accès.
const (
	metaPublic = "public"
	metaNoKey  = "nokey"
)

// Deps : services branchés sur l'API (absents pour la génération de l'OpenAPI et certains tests).
type Deps struct {
	Servers     *servers.Manager
	Versions    *servers.Versions
	Hub         *hub.Hub
	Install     *install.Service
	Tasks       *tasks.Runner
	Backups     *backup.Service
	Players     *players.Service
	Automations *automation.Service
	Notify      *notify.Service
	World       *world.Service
	Router      *router.Service
	Key         []byte // clé maîtresse de l'instance (secret.key)
	SetupCode   string // code demandé pour créer le premier compte
	Previous    *PreviousInstall
	Updater     *selfupdate.Service
}

// New assemble l'API, les middlewares et le service de la SPA (spa peut être nil en développement).
func New(cfg *config.Config, st *store.Store, log *slog.Logger, spa http.Handler, deps ...Deps) *Server {
	s := &Server{
		cfg: cfg, store: st, log: log, started: time.Now(),
		userLim: auth.NewLimiter(5, 15*time.Minute),
		ipLim:   auth.NewLimiter(20, 15*time.Minute),
	}
	if len(deps) > 0 {
		s.mgr, s.versions, s.hub = deps[0].Servers, deps[0].Versions, deps[0].Hub
		s.inst, s.tasks, s.backups, s.players = deps[0].Install, deps[0].Tasks, deps[0].Backups, deps[0].Players
		s.autos, s.notify, s.world = deps[0].Automations, deps[0].Notify, deps[0].World
		s.router, s.updater = deps[0].Router, deps[0].Updater
		s.setup.code, s.setup.prev = deps[0].SetupCode, deps[0].Previous
		if len(deps[0].Key) > 0 {
			s.box = secret.NewBox(deps[0].Key)
		}
	}
	s.tickets = map[string]*mfaTicket{}
	mux := http.NewServeMux()
	hc := huma.DefaultConfig("Craftarr API", Version)
	hc.OpenAPIPath = "/api/openapi"
	hc.DocsPath = "" // la page de doc de Huma charge des scripts externes, incompatibles avec la CSP
	hc.SchemasPath = "/api/schemas"
	hc.Info.Description = "API de Craftarr v2. Authentification par cookie de session ; les requêtes qui modifient un état exigent l'en-tête X-Craftarr: 1."
	s.API = humago.New(mux, hc)
	s.API.UseMiddleware(s.requestMiddleware, s.authMiddleware)

	s.registerSystem()
	s.registerAuth()
	s.registerSetup()
	s.registerServers()
	s.registerContent()
	s.registerBackups()
	s.registerPlayers()
	s.registerSettings()
	s.registerFiles()
	s.registerAccess()
	s.registerAutomations()
	s.registerNotifications()
	s.registerMFA()
	s.registerActivity()
	s.registerWorld()
	s.registerOffsite()
	s.registerStorage()
	s.registerPurge()
	s.registerDiag()
	s.registerModules()
	s.registerRouter()
	s.registerSources()
	s.registerUpdate()
	mux.HandleFunc("GET /api/ws", s.handleWS)

	if spa != nil {
		mux.Handle("/", spa)
	}
	s.handler = s.securityHeaders(s.csrf(mux))
	return s
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) { s.handler.ServeHTTP(w, r) }

// ---- middlewares HTTP ----

// csrf exige l'en-tête X-Craftarr: 1 sur toute requête /api qui modifie un état. Un formulaire ou une
// image d'un autre site ne peut pas l'ajouter, et un fetch cross-origin avec cet en-tête déclenche un
// pré-vol CORS que Craftarr refuse. Complète le cookie SameSite=Strict.
func (s *Server) csrf(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") {
			switch r.Method {
			case http.MethodGet, http.MethodHead, http.MethodOptions:
			default:
				// une clé d'API n'est pas envoyée d'office par le navigateur : pas de CSRF possible
				if r.Header.Get("X-Craftarr") != "1" && bearer(r) == "" {
					writeProblem(w, http.StatusForbidden, "En-tête X-Craftarr manquant (protection CSRF).")
					return
				}
			}
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) securityHeaders(next http.Handler) http.Handler {
	const csp = "default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self' data: blob:; font-src 'self'; " +
		"connect-src 'self'; worker-src 'self' blob:; frame-ancestors 'none'; base-uri 'none'; form-action 'self'; object-src 'none'"
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", csp)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Cross-Origin-Opener-Policy", "same-origin")
		h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=(), payment=()")
		if s.isSecure(r) {
			h.Set("Strict-Transport-Security", "max-age=31536000")
		}
		next.ServeHTTP(w, r)
	})
}

func writeProblem(w http.ResponseWriter, status int, detail string) {
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(status)
	w.Write([]byte(`{"status":` + itoa(status) + `,"title":"` + http.StatusText(status) + `","detail":` + quote(detail) + `}`))
}

// ---- authentification (middleware Huma, vérifié par opération) ----

type ctxKey int

const userKey ctxKey = 1

// Principal : utilisateur authentifié attaché au contexte de la requête.
type Principal struct {
	User      *store.User
	SessionID string        // empreinte de la session (vide pour une clé d'API)
	Key       *store.APIKey // clé d'API utilisée, le cas échéant
}

// admin : administrateur, sauf avec une clé limitée à certains serveurs (qui n'agit que sur eux).
func (p *Principal) admin() bool { return p != nil && p.User.Role == "admin" && !p.limited() }

// limited : clé d'API restreinte à une liste de serveurs.
func (p *Principal) limited() bool { return p != nil && p.Key != nil && len(p.Key.Servers) > 0 }

// keyAllows : la clé éventuelle donne-t-elle accès à ce serveur ?
func (p *Principal) keyAllows(serverID string) bool {
	return !p.limited() || slices.Contains(p.Key.Servers, serverID)
}

func principal(ctx context.Context) *Principal {
	p, _ := ctx.Value(userKey).(*Principal)
	return p
}

func (s *Server) authMiddleware(ctx huma.Context, next func(huma.Context)) {
	op := ctx.Operation()
	r, _ := humago.Unwrap(ctx)
	p, err := s.sessionFromRequest(r)
	if errors.Is(err, errBadKey) {
		huma.WriteErr(s.API, ctx, http.StatusUnauthorized, "Clé d'API invalide, expirée ou révoquée.")
		return
	}
	if err != nil {
		s.log.Error("lecture de session", "err", err)
		huma.WriteErr(s.API, ctx, http.StatusInternalServerError, "Erreur interne.")
		return
	}
	if p == nil && !(op != nil && op.Metadata[metaPublic] == true) {
		huma.WriteErr(s.API, ctx, http.StatusUnauthorized, "Session absente ou expirée.")
		return
	}
	if p != nil && p.Key != nil {
		if op != nil && op.Metadata[metaNoKey] == true {
			huma.WriteErr(s.API, ctx, http.StatusForbidden, "Opération impossible avec une clé d'API : connectez-vous.")
			return
		}
		if p.Key.ReadOnly && op != nil && op.Method != http.MethodGet && op.Method != http.MethodHead {
			huma.WriteErr(s.API, ctx, http.StatusForbidden, "Clé d'API en lecture seule.")
			return
		}
	}
	if p != nil {
		ctx = huma.WithValue(ctx, userKey, p)
	}
	next(ctx)
}

// KeyPrefix : début de toute clé d'API Craftarr (repérable par les scanners de secrets).
const KeyPrefix = "cft_"

// LegacyKeyPrefix : clés de Craftarr v1 reprises par l'import (même empreinte SHA-256 hexadécimale).
const LegacyKeyPrefix = "cra_"

// bearer : clé d'API de l'en-tête « Authorization: Bearer … ».
func bearer(r *http.Request) string {
	h := r.Header.Get("Authorization")
	if len(h) > 7 && strings.EqualFold(h[:7], "bearer ") {
		return strings.TrimSpace(h[7:])
	}
	return ""
}

// errBadKey : en-tête Authorization présent mais clé invalide, expirée ou révoquée.
var errBadKey = errors.New("clé d'API invalide")

// sessionFromRequest lit le cookie, valide la session et prolonge son expiration (au plus toutes les 5 min).
func (s *Server) sessionFromRequest(r *http.Request) (*Principal, error) {
	// « Basic … » vient d'un reverse proxy protégé par mot de passe : ce n'est pas une clé, la session compte
	basic := strings.HasPrefix(strings.ToLower(r.Header.Get("Authorization")), "basic ")
	if k := bearer(r); k != "" || (r.Header.Get("Authorization") != "" && !basic) {
		// une clé fournie est la seule source d'identité de la requête, même si un cookie l'accompagne
		if !(strings.HasPrefix(k, KeyPrefix) || strings.HasPrefix(k, LegacyKeyPrefix)) || len(k) > 128 {
			return nil, errBadKey
		}
		key, u, err := s.store.APIKeyUser(r.Context(), auth.HashToken(k), store.Now())
		if err == store.ErrNotFound {
			return nil, errBadKey
		}
		if err != nil {
			return nil, err
		}
		return &Principal{User: u, Key: key}, nil
	}
	tok := ""
	for _, name := range []string{cookieSecure, cookiePlain} {
		if c, err := r.Cookie(name); err == nil && c.Value != "" {
			tok = c.Value
			break
		}
	}
	if tok == "" || len(tok) > 128 {
		return nil, nil
	}
	h := auth.HashToken(tok)
	now := store.Now()
	se, u, err := s.store.SessionUser(r.Context(), h, now)
	if err == store.ErrNotFound {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if now-se.LastSeenAt > (5 * time.Minute).Milliseconds() {
		if err := s.store.TouchSession(r.Context(), h, now, now+s.cfg.SessionTTL.Milliseconds()); err != nil {
			s.log.Warn("prolongation de session", "err", err)
		}
	}
	return &Principal{User: u, SessionID: h}, nil
}

// ---- cookie de session ----

const (
	cookieSecure = "__Host-craftarr" // préfixe __Host- : Secure, Path=/, sans Domain, imposé par le navigateur
	cookiePlain  = "craftarr"        // HTTP simple (réseau local sans TLS)
)

// isSecure : la requête est-elle arrivée en HTTPS (directement ou via un proxy de confiance) ?
func (s *Server) isSecure(r *http.Request) bool {
	switch s.cfg.CookieSecure {
	case config.CookieSecureAlways:
		return true
	case config.CookieSecureNever:
		return false
	}
	if r.TLS != nil {
		return true
	}
	return s.cfg.TrustProxy && strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
}

func (s *Server) sessionCookie(r *http.Request, token string, maxAge time.Duration) http.Cookie {
	secure := s.isSecure(r)
	name := cookiePlain
	if secure {
		name = cookieSecure
	}
	c := http.Cookie{Name: name, Value: token, Path: "/", HttpOnly: true, Secure: secure, SameSite: http.SameSiteStrictMode}
	if maxAge > 0 {
		c.MaxAge = int(maxAge.Seconds())
	} else {
		c.MaxAge = -1
	}
	return c
}

// clientIP : adresse du client (X-Forwarded-For seulement si le proxy est déclaré de confiance). Seule la
// dernière valeur compte : c'est celle qu'ajoute ce proxy, les précédentes viennent du client.
func (s *Server) clientIP(r *http.Request) string {
	if s.cfg.TrustProxy {
		if xff := strings.Join(r.Header.Values("X-Forwarded-For"), ","); xff != "" {
			return strings.TrimSpace(xff[strings.LastIndexByte(xff, ',')+1:])
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}
