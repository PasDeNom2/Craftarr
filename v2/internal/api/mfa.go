package api

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/craftarr/craftarr/v2/internal/auth"
	"github.com/craftarr/craftarr/v2/internal/qr"
	"github.com/craftarr/craftarr/v2/internal/store"
)

// ---- double authentification (TOTP) ----

const (
	mfaTicketTTL   = 5 * time.Minute
	mfaMaxTries    = 5
	totpOwner      = "totp"
	totpOwnerSetup = "totp-pending"
	totpIssuer     = "Craftarr"
)

// mfaTicket : mot de passe vérifié, second facteur attendu.
type mfaTicket struct {
	userID string
	exp    time.Time
	tries  int
}

// LoginResult : session ouverte (user), ou second facteur demandé (mfaRequired + ticket).
type LoginResult struct {
	User        *MeDTO `json:"user,omitempty"`
	MFARequired bool   `json:"mfaRequired"`
	Ticket      string `json:"ticket,omitempty" doc:"À renvoyer avec le code à /api/auth/mfa, valable 5 minutes"`
}

type loginOutput struct {
	SetCookie []http.Cookie `header:"Set-Cookie"`
	Body      LoginResult
}

func (s *Server) newTicket(userID string) string {
	tok, h := auth.NewToken()
	s.mfaMu.Lock()
	defer s.mfaMu.Unlock()
	now := time.Now()
	for k, t := range s.tickets {
		if now.After(t.exp) {
			delete(s.tickets, k)
		}
	}
	s.tickets[h] = &mfaTicket{userID: userID, exp: now.Add(mfaTicketTTL)}
	return tok
}

// totpSecret : secret déchiffré d'un compte (owner : totp ou totp-pending).
func (s *Server) totpSecret(ctx context.Context, owner, userID string) (string, error) {
	n, ct, err := s.store.Secret(ctx, owner, userID)
	if err != nil {
		return "", err
	}
	b, err := s.box.Open(owner, userID, n, ct)
	return string(b), err
}

// checkSecondFactor : code TOTP (consommé) ou code de secours (consommé). method décrit ce qui a servi.
func (s *Server) checkSecondFactor(ctx context.Context, u *store.User, code string) (method string, ok bool, err error) {
	if auth.LooksLikeRecoveryCode(code) {
		ok, err = s.store.UseRecoveryCode(ctx, u.ID, auth.HashRecoveryCode(code))
		return "code de secours", ok, err
	}
	sec, err := s.totpSecret(ctx, totpOwner, u.ID)
	if errors.Is(err, store.ErrNotFound) {
		return "", false, nil
	} else if err != nil {
		return "", false, err
	}
	step, valid := auth.VerifyTOTP(sec, code, time.Now(), u.TOTPStep)
	if !valid {
		return "", false, nil
	}
	ok, err = s.store.AcceptTOTPStep(ctx, u.ID, step)
	return "application", ok, err
}

func (s *Server) mfaAvailable() error {
	if s.box == nil {
		return huma.Error503ServiceUnavailable("Double authentification indisponible (clé de l'instance absente).")
	}
	return nil
}

// verifyPassword : mot de passe du compte connecté, avec limitation des essais.
func (s *Server) verifyPassword(ctx context.Context, pw string) error {
	p := principal(ctx)
	ukey := "u:" + strings.ToLower(p.User.Username)
	if blocked, wait := s.userLim.Blocked(ukey); blocked {
		return tooMany(wait)
	}
	if ok, _ := auth.VerifyPassword(p.User.PasswordHash, pw); !ok {
		s.userLim.Fail(ukey)
		return huma.Error401Unauthorized("Mot de passe incorrect.")
	}
	return nil
}

type MFAStatus struct {
	Enabled      bool `json:"enabled"`
	RecoveryLeft int  `json:"recoveryLeft" doc:"Codes de secours restants"`
	Available    bool `json:"available" doc:"Faux si l'instance ne peut pas chiffrer le secret"`
}

type recoveryOutput struct {
	Body struct {
		RecoveryCodes []string `json:"recoveryCodes" doc:"Affichés une seule fois"`
	}
}

func (s *Server) registerMFA() {
	huma.Register(s.API, huma.Operation{
		OperationID: "loginMFA", Method: http.MethodPost, Path: "/api/auth/mfa", Tags: []string{"Authentification"},
		Summary: "Second facteur de connexion", Description: "Code à 6 chiffres de l'application, ou un code de secours (utilisable une fois).",
		Metadata: map[string]any{metaPublic: true}, Errors: []int{http.StatusUnauthorized, http.StatusTooManyRequests},
	}, func(ctx context.Context, in *struct {
		Body struct {
			Ticket string `json:"ticket" minLength:"1" maxLength:"128"`
			Code   string `json:"code" minLength:"1" maxLength:"32"`
		}
	}) (*loginOutput, error) {
		r := httpReq(ctx)
		ip := s.clientIP(r)
		if blocked, wait := s.ipLim.Blocked("ip:" + ip); blocked {
			return nil, tooMany(wait)
		}
		h := auth.HashToken(in.Body.Ticket)
		s.mfaMu.Lock()
		t := s.tickets[h]
		if t != nil && time.Now().After(t.exp) {
			delete(s.tickets, h)
			t = nil
		}
		s.mfaMu.Unlock()
		if t == nil {
			return nil, huma.Error401Unauthorized("Délai dépassé : reconnectez-vous.")
		}
		u, err := s.store.UserByID(ctx, t.userID)
		if err != nil || u.Disabled || !u.TOTP {
			return nil, huma.Error401Unauthorized("Délai dépassé : reconnectez-vous.")
		}
		if err := s.mfaAvailable(); err != nil {
			return nil, err
		}
		method, ok, err := s.checkSecondFactor(ctx, u, in.Body.Code)
		if err != nil {
			return nil, err
		}
		if !ok {
			s.mfaMu.Lock()
			t.tries++
			if t.tries >= mfaMaxTries {
				delete(s.tickets, h)
			}
			s.mfaMu.Unlock()
			s.ipLim.Fail("ip:" + ip)
			s.store.Audit(ctx, store.AuditEntry{UserID: u.ID, Actor: u.Username, Action: "auth.mfa_failed", IP: ip})
			if t.tries >= mfaMaxTries {
				return nil, huma.Error401Unauthorized("Trop de codes incorrects : reconnectez-vous.")
			}
			return nil, huma.Error401Unauthorized("Code incorrect.")
		}
		s.mfaMu.Lock()
		delete(s.tickets, h)
		s.mfaMu.Unlock()
		s.store.Audit(ctx, store.AuditEntry{UserID: u.ID, Actor: u.Username, Action: "auth.login", IP: ip, Detail: "double authentification : " + method})
		so, err := s.openSession(ctx, r, u)
		if err != nil {
			return nil, err
		}
		me := so.Body
		return &loginOutput{SetCookie: []http.Cookie{so.SetCookie}, Body: LoginResult{User: &me}}, nil
	})

	huma.Register(s.API, huma.Operation{
		OperationID: "mfaStatus", Method: http.MethodGet, Path: "/api/me/2fa", Tags: []string{tagAccess},
		Summary: "État de ma double authentification", Metadata: sessionOnly,
	}, func(ctx context.Context, _ *struct{}) (*struct{ Body MFAStatus }, error) {
		u := principal(ctx).User
		n, err := s.store.RecoveryCodesLeft(ctx, u.ID)
		if err != nil {
			return nil, err
		}
		return &struct{ Body MFAStatus }{Body: MFAStatus{Enabled: u.TOTP, RecoveryLeft: n, Available: s.box != nil}}, nil
	})

	huma.Register(s.API, huma.Operation{
		OperationID: "mfaSetup", Method: http.MethodPost, Path: "/api/me/2fa/setup", Tags: []string{tagAccess},
		Summary: "Préparer la double authentification", Description: "Renvoie un nouveau secret (et son QR code) à ajouter dans une application d'authentification ; rien n'est activé avant la confirmation par un code.",
		Metadata: sessionOnly, Errors: []int{http.StatusUnauthorized, http.StatusConflict},
	}, func(ctx context.Context, in *struct {
		Body struct {
			Password string `json:"password" minLength:"1" maxLength:"256"`
		}
	}) (*struct {
		Body struct {
			Secret string   `json:"secret" doc:"À saisir à la main si le QR code ne peut pas être lu"`
			URI    string   `json:"uri" doc:"Adresse otpauth://"`
			QR     []string `json:"qr" doc:"Modules du QR code, une chaîne de 0 et de 1 par ligne"`
		}
	}, error) {
		if err := s.mfaAvailable(); err != nil {
			return nil, err
		}
		u := principal(ctx).User
		if u.TOTP {
			return nil, huma.Error409Conflict("La double authentification est déjà active.")
		}
		if err := s.verifyPassword(ctx, in.Body.Password); err != nil {
			return nil, err
		}
		sec := auth.NewTOTPSecret()
		n, ct := s.box.Seal(totpOwnerSetup, u.ID, []byte(sec))
		if err := s.store.PutSecret(ctx, totpOwnerSetup, u.ID, n, ct); err != nil {
			return nil, err
		}
		uri := auth.TOTPURI(sec, u.Username, totpIssuer)
		m, err := qr.Encode(uri)
		if err != nil {
			return nil, err
		}
		out := &struct {
			Body struct {
				Secret string   `json:"secret" doc:"À saisir à la main si le QR code ne peut pas être lu"`
				URI    string   `json:"uri" doc:"Adresse otpauth://"`
				QR     []string `json:"qr" doc:"Modules du QR code, une chaîne de 0 et de 1 par ligne"`
			}
		}{}
		out.Body.Secret, out.Body.URI = sec, uri
		for _, row := range m {
			var b strings.Builder
			for _, d := range row {
				b.WriteByte("01"[boolIdx(d)])
			}
			out.Body.QR = append(out.Body.QR, b.String())
		}
		return out, nil
	})

	huma.Register(s.API, huma.Operation{
		OperationID: "mfaEnable", Method: http.MethodPost, Path: "/api/me/2fa/enable", Tags: []string{tagAccess},
		Summary: "Activer la double authentification", Description: "Confirme avec un code de l'application. Renvoie les codes de secours, une seule fois. Ferme les autres sessions.",
		Metadata: sessionOnly, Errors: []int{http.StatusUnauthorized, http.StatusConflict},
	}, func(ctx context.Context, in *struct {
		Body struct {
			Code string `json:"code" minLength:"6" maxLength:"8"`
		}
	}) (*recoveryOutput, error) {
		if err := s.mfaAvailable(); err != nil {
			return nil, err
		}
		p := principal(ctx)
		if p.User.TOTP {
			return nil, huma.Error409Conflict("La double authentification est déjà active.")
		}
		sec, err := s.totpSecret(ctx, totpOwnerSetup, p.User.ID)
		if errors.Is(err, store.ErrNotFound) {
			return nil, huma.Error409Conflict("Recommencez la préparation de la double authentification.")
		} else if err != nil {
			return nil, err
		}
		step, ok := auth.VerifyTOTP(sec, in.Body.Code, time.Now(), 0)
		if !ok {
			return nil, huma.Error401Unauthorized("Code incorrect : vérifiez l'heure de votre téléphone.")
		}
		n, ct := s.box.Seal(totpOwner, p.User.ID, []byte(sec))
		if err := s.store.PutSecret(ctx, totpOwner, p.User.ID, n, ct); err != nil {
			return nil, err
		}
		s.store.DeleteSecret(ctx, totpOwnerSetup, p.User.ID)
		codes, hashes := auth.NewRecoveryCodes()
		if err := s.store.EnableTOTP(ctx, p.User.ID, step, hashes); err != nil {
			return nil, err
		}
		if _, err := s.store.DB.ExecContext(ctx, `DELETE FROM auth_sessions WHERE user_id = ? AND id_hash <> ?`, p.User.ID, p.SessionID); err != nil {
			return nil, err
		}
		s.audit(ctx, "auth.2fa_enable", "")
		out := &recoveryOutput{}
		out.Body.RecoveryCodes = codes
		return out, nil
	})

	huma.Register(s.API, huma.Operation{
		OperationID: "mfaDisable", Method: http.MethodPost, Path: "/api/me/2fa/disable", Tags: []string{tagAccess},
		Summary: "Désactiver la double authentification", Description: "Demande le mot de passe et un code (application ou secours).",
		Metadata: sessionOnly, DefaultStatus: http.StatusNoContent, Errors: []int{http.StatusUnauthorized},
	}, func(ctx context.Context, in *struct {
		Body struct {
			Password string `json:"password" minLength:"1" maxLength:"256"`
			Code     string `json:"code" minLength:"1" maxLength:"32"`
		}
	}) (*struct{}, error) {
		if err := s.mfaAvailable(); err != nil {
			return nil, err
		}
		u := principal(ctx).User
		if !u.TOTP {
			return nil, nil
		}
		if err := s.verifyPassword(ctx, in.Body.Password); err != nil {
			return nil, err
		}
		if _, ok, err := s.checkSecondFactor(ctx, u, in.Body.Code); err != nil {
			return nil, err
		} else if !ok {
			s.userLim.Fail("u:" + strings.ToLower(u.Username))
			return nil, huma.Error401Unauthorized("Code incorrect.")
		}
		if err := s.store.DisableTOTP(ctx, u.ID); err != nil {
			return nil, err
		}
		s.audit(ctx, "auth.2fa_disable", "")
		return nil, nil
	})

	huma.Register(s.API, huma.Operation{
		OperationID: "mfaRecovery", Method: http.MethodPost, Path: "/api/me/2fa/recovery", Tags: []string{tagAccess},
		Summary: "Nouveaux codes de secours", Description: "Remplace tous les codes existants. Renvoyés une seule fois.",
		Metadata: sessionOnly, Errors: []int{http.StatusUnauthorized, http.StatusConflict},
	}, func(ctx context.Context, in *struct {
		Body struct {
			Password string `json:"password" minLength:"1" maxLength:"256"`
		}
	}) (*recoveryOutput, error) {
		u := principal(ctx).User
		if !u.TOTP {
			return nil, huma.Error409Conflict("La double authentification n'est pas active.")
		}
		if err := s.verifyPassword(ctx, in.Body.Password); err != nil {
			return nil, err
		}
		codes, hashes := auth.NewRecoveryCodes()
		if err := s.store.ReplaceRecoveryCodes(ctx, u.ID, hashes); err != nil {
			return nil, err
		}
		s.audit(ctx, "auth.2fa_recovery", "")
		out := &recoveryOutput{}
		out.Body.RecoveryCodes = codes
		return out, nil
	})

	huma.Register(s.API, huma.Operation{
		OperationID: "resetUserMFA", Method: http.MethodDelete, Path: "/api/users/{user}/2fa", Tags: []string{tagAccess},
		Summary: "Retirer la double authentification d'un compte", Description: "Pour un compte qui a perdu son téléphone et ses codes de secours. Ferme ses sessions.",
		Metadata: sessionOnly, DefaultStatus: http.StatusNoContent,
	}, func(ctx context.Context, in *UserPath) (*struct{}, error) {
		if err := requireAdmin(ctx); err != nil {
			return nil, err
		}
		if in.User == principal(ctx).User.ID {
			return nil, huma.Error409Conflict("Pour votre propre compte, passez par Mon compte (un code est demandé).")
		}
		u, err := s.store.UserByID(ctx, in.User)
		if err != nil {
			return nil, userErr(err)
		}
		if err := s.store.DisableTOTP(ctx, u.ID); err != nil {
			return nil, err
		}
		if err := s.store.DeleteUserSessions(ctx, u.ID); err != nil {
			return nil, err
		}
		s.audit(ctx, "user.2fa_reset", u.Username)
		return nil, nil
	})
}

func boolIdx(b bool) int {
	if b {
		return 1
	}
	return 0
}
