package api

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humago"

	"github.com/craftarr/craftarr/v2/internal/auth"
	"github.com/craftarr/craftarr/v2/internal/store"
)

// ---- DTO (liste blanche de champs : aucune donnée sensible ne peut fuir par sérialisation) ----

type MeDTO struct {
	ID        string `json:"id"`
	Username  string `json:"username"`
	Role      string `json:"role" enum:"admin,user"`
	TwoFactor bool   `json:"twoFactor" doc:"Double authentification active"`
}

func meOf(u *store.User) MeDTO {
	return MeDTO{ID: u.ID, Username: u.Username, Role: u.Role, TwoFactor: u.TOTP}
}

type Credentials struct {
	Username string `json:"username" minLength:"2" maxLength:"32" pattern:"^[A-Za-z0-9_.\\-]+$" doc:"Nom de compte (lettres, chiffres, _ . -)"`
	Password string `json:"password" minLength:"1" maxLength:"256"`
}

type sessionOutput struct {
	SetCookie http.Cookie `header:"Set-Cookie"`
	Body      MeDTO
}

type setupStatus struct {
	Body struct {
		Needed bool `json:"needed" doc:"Vrai tant qu'aucun compte n'existe : l'interface propose alors de créer l'administrateur."`
	}
}

// reqKey permet aux handlers d'accéder à la requête HTTP brute (IP, TLS) sans la recopier dans chaque entrée.
type reqKey struct{}

func httpReq(ctx context.Context) *http.Request {
	r, _ := ctx.Value(reqKey{}).(*http.Request)
	return r
}

// requestMiddleware expose la requête HTTP aux handlers (Huma capture les middlewares à l'enregistrement
// des opérations : il doit donc être ajouté avant tout Register).
func (s *Server) requestMiddleware(ctx huma.Context, next func(huma.Context)) {
	r, _ := humago.Unwrap(ctx)
	next(huma.WithValue(ctx, reqKey{}, r))
}

type sessionState struct {
	Body struct {
		SetupNeeded bool   `json:"setupNeeded" doc:"Vrai tant qu'aucun compte n'existe"`
		User        *MeDTO `json:"user,omitempty" doc:"Utilisateur connecté, absent sans session valide"`
	}
}

func (s *Server) registerAuth() {
	// Point d'entrée unique de l'interface au chargement : un seul aller-retour, jamais de 401.
	huma.Register(s.API, huma.Operation{
		OperationID: "session", Method: http.MethodGet, Path: "/api/session", Tags: []string{"Authentification"},
		Summary: "État de la session et de l'initialisation", Metadata: map[string]any{metaPublic: true},
	}, func(ctx context.Context, _ *struct{}) (*sessionState, error) {
		out := &sessionState{}
		if p := principal(ctx); p != nil {
			me := meOf(p.User)
			out.Body.User = &me
			return out, nil
		}
		n, err := s.store.CountUsers(ctx)
		if err != nil {
			return nil, err
		}
		out.Body.SetupNeeded = n == 0
		return out, nil
	})

	huma.Register(s.API, huma.Operation{
		OperationID: "setup-status", Method: http.MethodGet, Path: "/api/setup", Tags: []string{"Authentification"},
		Summary: "Indique si l'instance doit être initialisée", Metadata: map[string]any{metaPublic: true},
	}, func(ctx context.Context, _ *struct{}) (*setupStatus, error) {
		n, err := s.store.CountUsers(ctx)
		if err != nil {
			return nil, err
		}
		out := &setupStatus{}
		out.Body.Needed = n == 0
		return out, nil
	})

	huma.Register(s.API, huma.Operation{
		OperationID: "setup", Method: http.MethodPost, Path: "/api/setup", Tags: []string{"Authentification"},
		Summary: "Crée le premier compte administrateur", DefaultStatus: http.StatusCreated,
		Description: "Possible une seule fois, tant qu'aucun compte n'existe. Ouvre directement une session.",
		Metadata:    map[string]any{metaPublic: true},
	}, func(ctx context.Context, in *struct{ Body Credentials }) (*sessionOutput, error) {
		if err := auth.ValidatePassword(in.Body.Password); err != nil {
			return nil, huma.Error422UnprocessableEntity(err.Error())
		}
		hash, err := auth.HashPassword(in.Body.Password)
		if err != nil {
			return nil, err
		}
		u := &store.User{Username: in.Body.Username, PasswordHash: hash}
		if err := s.store.CreateFirstAdmin(ctx, u); errors.Is(err, store.ErrConflict) {
			return nil, huma.Error409Conflict("L'instance est déjà initialisée.")
		} else if err != nil {
			return nil, err
		}
		r := httpReq(ctx)
		s.store.Audit(ctx, store.AuditEntry{UserID: u.ID, Actor: u.Username, Action: "auth.setup", IP: s.clientIP(r)})
		return s.openSession(ctx, r, u)
	})

	huma.Register(s.API, huma.Operation{
		OperationID: "login", Method: http.MethodPost, Path: "/api/auth/login", Tags: []string{"Authentification"},
		Summary: "Ouvre une session", Metadata: map[string]any{metaPublic: true},
		Description: "Si le compte a la double authentification, aucune session n'est ouverte : la réponse porte mfaRequired et un ticket à confirmer avec /api/auth/mfa.",
		Errors:      []int{http.StatusUnauthorized, http.StatusTooManyRequests},
	}, func(ctx context.Context, in *struct{ Body Credentials }) (*loginOutput, error) {
		r := httpReq(ctx)
		ip := s.clientIP(r)
		ukey := "u:" + strings.ToLower(in.Body.Username)
		if blocked, wait := s.userLim.Blocked(ukey); blocked {
			return nil, tooMany(wait)
		}
		if blocked, wait := s.ipLim.Blocked("ip:" + ip); blocked {
			return nil, tooMany(wait)
		}
		u, err := s.store.UserByName(ctx, in.Body.Username)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return nil, err
		}
		ok := false
		if u == nil {
			auth.BurnVerify(in.Body.Password) // même durée que si le compte existait
		} else {
			if ok, err = auth.VerifyPassword(u.PasswordHash, in.Body.Password); err != nil {
				s.log.Error("empreinte illisible", "user", u.Username, "err", err)
				ok = false
			}
		}
		if !ok || u.Disabled {
			s.userLim.Fail(ukey)
			s.ipLim.Fail("ip:" + ip)
			s.store.Audit(ctx, store.AuditEntry{Actor: in.Body.Username, Action: "auth.login_failed", IP: ip})
			return nil, huma.Error401Unauthorized("Nom de compte ou mot de passe incorrect.")
		}
		s.userLim.Reset(ukey)
		if auth.IsLegacyHash(u.PasswordHash) { // compte importé de la v1 : bcrypt → argon2id
			if h, err := auth.HashPassword(in.Body.Password); err == nil {
				if err := s.store.SetPassword(ctx, u.ID, h); err != nil {
					s.log.Warn("conversion de l'empreinte v1", "user", u.Username, "err", err)
				}
			}
		}
		if u.TOTP {
			return &loginOutput{Body: LoginResult{MFARequired: true, Ticket: s.newTicket(u.ID)}}, nil
		}
		s.store.Audit(ctx, store.AuditEntry{UserID: u.ID, Actor: u.Username, Action: "auth.login", IP: ip})
		so, err := s.openSession(ctx, r, u)
		if err != nil {
			return nil, err
		}
		me := so.Body
		return &loginOutput{SetCookie: []http.Cookie{so.SetCookie}, Body: LoginResult{User: &me}}, nil
	})

	huma.Register(s.API, huma.Operation{
		OperationID: "logout", Method: http.MethodPost, Path: "/api/auth/logout", Tags: []string{"Authentification"},
		Summary: "Ferme la session courante", DefaultStatus: http.StatusNoContent, Metadata: map[string]any{metaNoKey: true},
	}, func(ctx context.Context, _ *struct{}) (*struct {
		SetCookie http.Cookie `header:"Set-Cookie"`
	}, error) {
		p := principal(ctx)
		if err := s.store.DeleteSession(ctx, p.SessionID); err != nil {
			return nil, err
		}
		out := &struct {
			SetCookie http.Cookie `header:"Set-Cookie"`
		}{SetCookie: s.sessionCookie(httpReq(ctx), "", 0)}
		return out, nil
	})

	huma.Register(s.API, huma.Operation{
		OperationID: "me", Method: http.MethodGet, Path: "/api/me", Tags: []string{"Authentification"},
		Summary: "Utilisateur connecté",
	}, func(ctx context.Context, _ *struct{}) (*struct{ Body MeDTO }, error) {
		return &struct{ Body MeDTO }{Body: meOf(principal(ctx).User)}, nil
	})
}

func (s *Server) openSession(ctx context.Context, r *http.Request, u *store.User) (*sessionOutput, error) {
	tok, h := auth.NewToken()
	now := store.Now()
	if err := s.store.CreateSession(ctx, &store.Session{
		IDHash: h, UserID: u.ID, CreatedAt: now, LastSeenAt: now,
		ExpiresAt: now + s.cfg.SessionTTL.Milliseconds(), IP: s.clientIP(r), UserAgent: r.UserAgent(),
	}); err != nil {
		return nil, err
	}
	return &sessionOutput{SetCookie: s.sessionCookie(r, tok, s.cfg.SessionTTL), Body: meOf(u)}, nil
}

type retryErr struct {
	huma.StatusError
	after time.Duration
}

func (e retryErr) GetHeaders() http.Header {
	return http.Header{"Retry-After": []string{strconv.Itoa(int(e.after.Seconds()) + 1)}}
}

func tooMany(wait time.Duration) error {
	min := int(wait.Minutes()) + 1
	return retryErr{huma.Error429TooManyRequests("Trop de tentatives. Réessayez dans " + strconv.Itoa(min) + " min."), wait}
}
