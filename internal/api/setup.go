package api

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"errors"
	"net/http"
	"strings"
	"sync"

	"github.com/danielgtaylor/huma/v2"

	"github.com/craftarr/craftarr/v2/internal/auth"
	"github.com/craftarr/craftarr/v2/internal/store"
)

// Initialisation : tant qu'aucun compte n'existe, n'importe qui peut atteindre la page. Un code affiché dans les
// journaux de Craftarr prouve que la personne a accès à la machine.

// PreviousInstall : installation de la v1 trouvée à côté, que l'écran d'accueil propose de reprendre.
type PreviousInstall struct {
	Found   func() bool
	Check   func(ctx context.Context) error                                        // la reprise est-elle possible maintenant ?
	Import  func(ctx context.Context, line func(string)) (notes []string, _ error) // reprise complète
	Restart func()                                                                 // Docker relance Craftarr avec les serveurs repris
}

type importState struct {
	State string   `json:"state" enum:"running,done,failed"`
	Line  string   `json:"line" doc:"Étape en cours"`
	Error string   `json:"error,omitempty"`
	Notes []string `json:"notes" doc:"Ce qui n'a pas été repris, ou qu'il faut savoir"`
}

type setupState struct {
	code string // vide : non demandé (tests, génération de l'OpenAPI)
	prev *PreviousInstall
	mu   sync.Mutex
	job  *importState
}

// NewSetupCode : code à usage unique, facile à recopier.
func NewSetupCode() string {
	const abc = "ABCDEFGHJKMNPQRSTUVWXYZ23456789"
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	for i := range b {
		b[i] = abc[int(b[i])%len(abc)]
	}
	return string(b[:4]) + "-" + string(b[4:])
}

type setupStatus struct {
	Body struct {
		Needed       bool `json:"needed" doc:"Vrai tant qu'aucun compte n'existe : l'interface propose alors de créer l'administrateur."`
		CodeRequired bool `json:"codeRequired" doc:"Le code affiché dans les journaux de Craftarr est demandé"`
		Previous     bool `json:"previous" doc:"Une installation de l'ancienne version peut être reprise"`
	}
}

type SetupInput struct {
	Credentials
	Code string `json:"code,omitempty" maxLength:"32" doc:"Code affiché dans les journaux de Craftarr au premier démarrage"`
}

func (s *Server) checkSetupCode(ctx context.Context, code string) error {
	if s.setup.code == "" {
		return nil
	}
	ip := "setup:" + s.clientIP(httpReq(ctx))
	if blocked, wait := s.ipLim.Blocked(ip); blocked {
		return tooMany(wait)
	}
	clean := strings.ToUpper(strings.NewReplacer("-", "", " ", "").Replace(code))
	if subtle.ConstantTimeCompare([]byte(clean), []byte(strings.ReplaceAll(s.setup.code, "-", ""))) != 1 {
		s.ipLim.Fail(ip)
		return huma.Error403Forbidden("Code de premier démarrage incorrect : il est affiché dans les journaux de Craftarr.")
	}
	return nil
}

func (s *Server) registerSetup() {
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
		if n == 0 {
			out.Body.CodeRequired = s.setup.code != ""
			out.Body.Previous = s.setup.prev != nil && s.setup.prev.Found()
		}
		return out, nil
	})

	huma.Register(s.API, huma.Operation{
		OperationID: "setup", Method: http.MethodPost, Path: "/api/setup", Tags: []string{"Authentification"},
		Summary: "Crée le premier compte administrateur", DefaultStatus: http.StatusCreated,
		Description: "Possible une seule fois, tant qu'aucun compte n'existe, avec le code affiché dans les journaux de Craftarr. Ouvre directement une session.",
		Metadata:    map[string]any{metaPublic: true},
		Errors:      []int{http.StatusForbidden, http.StatusConflict, http.StatusTooManyRequests},
	}, func(ctx context.Context, in *struct{ Body SetupInput }) (*sessionOutput, error) {
		if n, err := s.store.CountUsers(ctx); err != nil {
			return nil, err
		} else if n > 0 {
			return nil, huma.Error409Conflict("L'instance est déjà initialisée.")
		}
		if err := s.checkSetupCode(ctx, in.Body.Code); err != nil {
			return nil, err
		}
		if err := auth.ValidatePassword(in.Body.Password); err != nil {
			return nil, huma.Error422UnprocessableEntity(err.Error())
		}
		s.setup.mu.Lock()
		importing := s.setup.job != nil && s.setup.job.State == "running"
		s.setup.mu.Unlock()
		if importing {
			return nil, huma.Error409Conflict("La reprise de l'ancienne installation est en cours.")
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
		OperationID: "setupImport", Method: http.MethodPost, Path: "/api/setup/import", Tags: []string{"Authentification"},
		Summary:     "Reprend l'installation de l'ancienne version",
		Description: "Le premier appel lance la reprise ; les suivants donnent son avancement. L'ancienne installation n'est jamais modifiée. Craftarr redémarre une fois la reprise terminée.",
		Metadata:    map[string]any{metaPublic: true},
		Errors:      []int{http.StatusForbidden, http.StatusConflict, http.StatusTooManyRequests},
	}, func(ctx context.Context, in *struct {
		Body struct {
			Code  string `json:"code" maxLength:"32"`
			Retry bool   `json:"retry,omitempty" doc:"Relancer une reprise qui a échoué (ce qui est déjà repris ne l'est pas deux fois)"`
		}
	}) (*struct{ Body importState }, error) {
		if err := s.checkSetupCode(ctx, in.Body.Code); err != nil {
			return nil, err
		}
		prev := s.setup.prev
		s.setup.mu.Lock()
		defer s.setup.mu.Unlock()
		if j := s.setup.job; j != nil && !(j.State == "failed" && in.Body.Retry) {
			return &struct{ Body importState }{*j}, nil
		}
		n, err := s.store.CountUsers(ctx)
		if err != nil {
			return nil, err
		}
		if prev == nil || !prev.Found() || (n > 0 && s.setup.job == nil) {
			return nil, huma.Error409Conflict("Aucune ancienne installation à reprendre.")
		}
		if err := prev.Check(ctx); err != nil {
			return nil, huma.Error409Conflict(err.Error())
		}
		job := &importState{State: "running", Notes: []string{}}
		s.setup.job = job
		go s.runImport(prev, job)
		return &struct{ Body importState }{*job}, nil
	})
}

func (s *Server) runImport(prev *PreviousInstall, job *importState) {
	set := func(fn func()) { s.setup.mu.Lock(); fn(); s.setup.mu.Unlock() }
	notes, err := prev.Import(context.Background(), func(l string) { set(func() { job.Line = l }) })
	set(func() {
		if notes != nil {
			job.Notes = notes
		}
		if err != nil {
			job.State, job.Error = "failed", err.Error()
		} else {
			job.State = "done"
		}
	})
	if err != nil {
		s.log.Error("reprise de l'ancienne installation", "err", err)
		return
	}
	s.log.Info("ancienne installation reprise : redémarrage de Craftarr")
	prev.Restart()
}
