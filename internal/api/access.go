package api

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/craftarr/craftarr/v2/internal/auth"
	"github.com/craftarr/craftarr/v2/internal/store"
)

const tagAccess = "Comptes et accès"

// sessionOnly : opération qui exige une vraie session (jamais une clé d'API).
var sessionOnly = map[string]any{metaNoKey: true}

type PermInfo struct {
	Name  string `json:"name"`
	Label string `json:"label"`
	Doc   string `json:"doc"`
}

// PermCatalog : droits accordables, pour l'interface.
var PermCatalog = []PermInfo{
	{"control", "Démarrer et arrêter", "Démarrer, arrêter et redémarrer le serveur."},
	{"console", "Console", "Envoyer des commandes et nommer des opérateurs : donne tous les pouvoirs du jeu."},
	{"players", "Joueurs", "Liste blanche, expulsions, messages et bannissements."},
	{"backup", "Sauvegarder", "Lancer une sauvegarde."},
	{"restore", "Restaurer", "Remettre le monde ou tout le serveur dans l'état d'une sauvegarde."},
	{"files.read", "Lire les fichiers", "Parcourir, lire et télécharger les fichiers du serveur."},
	{"files.write", "Modifier les fichiers", "Modifier, déposer, renommer et supprimer des fichiers."},
	{"content", "Mods et modpack", "Installer, mettre à jour, activer et retirer du contenu."},
	{"settings", "Réglages", "Réglages du jeu, nom, pochette et fréquence des sauvegardes."},
}

type GrantDTO struct {
	ServerID string   `json:"serverId"`
	UserID   string   `json:"userId"`
	Username string   `json:"username"`
	Perms    []string `json:"perms"`
}

type UserDTO struct {
	ID        string     `json:"id"`
	Username  string     `json:"username"`
	Role      string     `json:"role" enum:"admin,user"`
	Disabled  bool       `json:"disabled"`
	TwoFactor bool       `json:"twoFactor"`
	CreatedAt int64      `json:"createdAt"`
	Grants    []GrantDTO `json:"grants" doc:"Serveurs accessibles (comptes non administrateurs)"`
}

type KeyDTO struct {
	ID         string   `json:"id"`
	Name       string   `json:"name"`
	Prefix     string   `json:"prefix" doc:"Début de la clé, pour la reconnaître"`
	ReadOnly   bool     `json:"readOnly"`
	CreatedAt  int64    `json:"createdAt"`
	LastUsedAt int64    `json:"lastUsedAt,omitempty"`
	ExpiresAt  int64    `json:"expiresAt,omitempty"`
	Servers    []string `json:"servers" doc:"Serveurs accessibles avec cette clé ; vide = tous ceux du compte"`
}

func grantDTO(g store.Grant) GrantDTO {
	return GrantDTO{ServerID: g.ServerID, UserID: g.UserID, Username: g.Username, Perms: auth.Perm(g.Perms).Names()}
}

func keyDTO(k store.APIKey) KeyDTO {
	srv := k.Servers
	if srv == nil {
		srv = []string{}
	}
	return KeyDTO{ID: k.ID, Name: k.Name, Prefix: k.Prefix, ReadOnly: k.ReadOnly, CreatedAt: k.CreatedAt, LastUsedAt: k.LastUsedAt, ExpiresAt: k.ExpiresAt, Servers: srv}
}

type UserPath struct {
	User string `path:"user" minLength:"32" maxLength:"32" pattern:"^[0-9a-f]+$"`
}

type newPassword struct {
	Body struct {
		Username string `json:"username"`
		Password string `json:"password" doc:"Mot de passe généré, affiché une seule fois"`
	}
}

func requireAdmin(ctx context.Context) error {
	if !principal(ctx).admin() {
		return huma.Error403Forbidden("Réservé aux administrateurs.")
	}
	return nil
}

func userErr(err error) error {
	switch {
	case errors.Is(err, store.ErrNotFound):
		return huma.Error404NotFound("Compte introuvable.")
	case errors.Is(err, store.ErrLastAdmin):
		return huma.Error409Conflict("Il doit rester au moins un administrateur actif.")
	case errors.Is(err, store.ErrConflict):
		return huma.Error409Conflict("Ce nom de compte est déjà pris.")
	}
	return err
}

func (s *Server) userDTO(ctx context.Context, u store.User) (UserDTO, error) {
	d := UserDTO{ID: u.ID, Username: u.Username, Role: u.Role, Disabled: u.Disabled, TwoFactor: u.TOTP, CreatedAt: u.CreatedAt, Grants: []GrantDTO{}}
	if u.Role != "admin" {
		gs, err := s.store.UserGrants(ctx, u.ID)
		if err != nil {
			return d, err
		}
		for _, g := range gs {
			d.Grants = append(d.Grants, grantDTO(g))
		}
	}
	return d, nil
}

func (s *Server) registerAccess() {
	// ---- comptes (administrateurs) ----
	huma.Register(s.API, huma.Operation{
		OperationID: "listUsers", Method: http.MethodGet, Path: "/api/users", Tags: []string{tagAccess},
		Summary: "Comptes et leurs accès", Metadata: sessionOnly,
	}, func(ctx context.Context, _ *struct{}) (*struct {
		Body struct {
			Users []UserDTO  `json:"users"`
			Perms []PermInfo `json:"perms" doc:"Droits accordables sur un serveur"`
		}
	}, error) {
		if err := requireAdmin(ctx); err != nil {
			return nil, err
		}
		us, err := s.store.Users(ctx)
		if err != nil {
			return nil, err
		}
		out := &struct {
			Body struct {
				Users []UserDTO  `json:"users"`
				Perms []PermInfo `json:"perms" doc:"Droits accordables sur un serveur"`
			}
		}{}
		out.Body.Users, out.Body.Perms = []UserDTO{}, PermCatalog
		for _, u := range us {
			d, err := s.userDTO(ctx, u)
			if err != nil {
				return nil, err
			}
			out.Body.Users = append(out.Body.Users, d)
		}
		return out, nil
	})

	huma.Register(s.API, huma.Operation{
		OperationID: "createUser", Method: http.MethodPost, Path: "/api/users", Tags: []string{tagAccess},
		Summary: "Créer un compte", Description: "Le mot de passe est généré et renvoyé une seule fois.",
		Metadata: sessionOnly, DefaultStatus: http.StatusCreated,
	}, func(ctx context.Context, in *struct {
		Body struct {
			Username string `json:"username" minLength:"2" maxLength:"32" pattern:"^[A-Za-z0-9_.\\-]+$"`
			Role     string `json:"role" enum:"admin,user"`
		}
	}) (*newPassword, error) {
		if err := requireAdmin(ctx); err != nil {
			return nil, err
		}
		pw := auth.RandomPassword()
		h, err := auth.HashPassword(pw)
		if err != nil {
			return nil, err
		}
		u := &store.User{Username: in.Body.Username, PasswordHash: h, Role: in.Body.Role}
		if err := s.store.CreateUser(ctx, u); err != nil {
			return nil, userErr(err)
		}
		s.audit(ctx, "user.create", u.Username)
		out := &newPassword{}
		out.Body.Username, out.Body.Password = u.Username, pw
		return out, nil
	})

	huma.Register(s.API, huma.Operation{
		OperationID: "updateUser", Method: http.MethodPatch, Path: "/api/users/{user}", Tags: []string{tagAccess},
		Summary: "Changer le rôle ou désactiver un compte", Description: "Désactiver un compte ferme ses sessions et suspend ses clés d'API.",
		Metadata: sessionOnly,
	}, func(ctx context.Context, in *struct {
		UserPath
		Body struct {
			Role     *string `json:"role,omitempty" enum:"admin,user"`
			Disabled *bool   `json:"disabled,omitempty"`
		}
	}) (*struct{ Body UserDTO }, error) {
		if err := requireAdmin(ctx); err != nil {
			return nil, err
		}
		if in.User == principal(ctx).User.ID {
			return nil, huma.Error409Conflict("Vous ne pouvez pas modifier votre propre compte ici.")
		}
		u, err := s.store.UserByID(ctx, in.User)
		if err != nil {
			return nil, userErr(err)
		}
		role, disabled := u.Role, u.Disabled
		if in.Body.Role != nil {
			role = *in.Body.Role
		}
		if in.Body.Disabled != nil {
			disabled = *in.Body.Disabled
		}
		if err := s.store.UpdateUser(ctx, u.ID, role, disabled); err != nil {
			return nil, userErr(err)
		}
		if role != u.Role {
			s.audit(ctx, "user.role", u.Username+" → "+role)
		}
		if disabled != u.Disabled {
			s.audit(ctx, map[bool]string{true: "user.disable", false: "user.enable"}[disabled], u.Username)
		}
		u.Role, u.Disabled = role, disabled
		d, err := s.userDTO(ctx, *u)
		return &struct{ Body UserDTO }{Body: d}, err
	})

	huma.Register(s.API, huma.Operation{
		OperationID: "resetUserPassword", Method: http.MethodPost, Path: "/api/users/{user}/password", Tags: []string{tagAccess},
		Summary: "Générer un nouveau mot de passe", Description: "Ferme toutes les sessions du compte. Renvoyé une seule fois.",
		Metadata: sessionOnly,
	}, func(ctx context.Context, in *UserPath) (*newPassword, error) {
		if err := requireAdmin(ctx); err != nil {
			return nil, err
		}
		u, err := s.store.UserByID(ctx, in.User)
		if err != nil {
			return nil, userErr(err)
		}
		pw := auth.RandomPassword()
		h, err := auth.HashPassword(pw)
		if err != nil {
			return nil, err
		}
		if err := s.store.SetPassword(ctx, u.ID, h); err != nil {
			return nil, userErr(err)
		}
		if err := s.store.DeleteUserSessions(ctx, u.ID); err != nil {
			return nil, err
		}
		s.audit(ctx, "user.password_reset", u.Username)
		out := &newPassword{}
		out.Body.Username, out.Body.Password = u.Username, pw
		return out, nil
	})

	huma.Register(s.API, huma.Operation{
		OperationID: "deleteUser", Method: http.MethodDelete, Path: "/api/users/{user}", Tags: []string{tagAccess},
		Summary: "Supprimer un compte", Description: "Supprime aussi ses sessions, ses clés d'API et ses droits.",
		Metadata: sessionOnly, DefaultStatus: http.StatusNoContent,
	}, func(ctx context.Context, in *UserPath) (*struct{}, error) {
		if err := requireAdmin(ctx); err != nil {
			return nil, err
		}
		if in.User == principal(ctx).User.ID {
			return nil, huma.Error409Conflict("Vous ne pouvez pas supprimer votre propre compte.")
		}
		u, err := s.store.UserByID(ctx, in.User)
		if err != nil {
			return nil, userErr(err)
		}
		if err := s.store.DeleteUser(ctx, u.ID); err != nil {
			return nil, userErr(err)
		}
		s.audit(ctx, "user.delete", u.Username)
		return nil, nil
	})

	// ---- droits par serveur ----
	huma.Register(s.API, huma.Operation{
		OperationID: "serverAccess", Method: http.MethodGet, Path: "/api/servers/{id}/access", Tags: []string{tagAccess},
		Summary: "Comptes ayant accès au serveur", Metadata: sessionOnly,
	}, func(ctx context.Context, in *serverPath) (*struct {
		Body struct {
			Grants []GrantDTO `json:"grants"`
		}
	}, error) {
		if _, err := s.access(ctx, in.ID, auth.PermAdmin); err != nil {
			return nil, err
		}
		gs, err := s.store.Grants(ctx, in.ID)
		if err != nil {
			return nil, err
		}
		out := &struct {
			Body struct {
				Grants []GrantDTO `json:"grants"`
			}
		}{}
		out.Body.Grants = []GrantDTO{}
		for _, g := range gs {
			out.Body.Grants = append(out.Body.Grants, grantDTO(g))
		}
		return out, nil
	})

	huma.Register(s.API, huma.Operation{
		OperationID: "setServerAccess", Method: http.MethodPut, Path: "/api/servers/{id}/access/{user}", Tags: []string{tagAccess},
		Summary:     "Accorder ou modifier l'accès d'un compte",
		Description: "perms vide : lecture seule (voir le serveur, sa console, ses joueurs, ses réglages et ses sauvegardes).",
		Metadata:    sessionOnly,
	}, func(ctx context.Context, in *struct {
		ServerID
		UserPath
		Body struct {
			Perms []string `json:"perms" maxItems:"16"`
		}
	}) (*struct{ Body GrantDTO }, error) {
		sv, err := s.access(ctx, in.ID, auth.PermAdmin)
		if err != nil {
			return nil, err
		}
		pm, ok := auth.ParsePerms(in.Body.Perms)
		if !ok {
			return nil, huma.Error422UnprocessableEntity("Droit inconnu.")
		}
		u, err := s.store.UserByID(ctx, in.User)
		if err != nil {
			return nil, userErr(err)
		}
		if u.Role == "admin" {
			return nil, huma.Error409Conflict("Un administrateur a déjà tous les droits.")
		}
		if err := s.store.SetGrant(ctx, u.ID, sv.ID, int64(pm)); err != nil {
			return nil, err
		}
		s.audit(ctx, "access.grant", sv.Slug+" → "+u.Username+" ("+strings.Join(append([]string{"lecture"}, pm.Names()...), ", ")+")")
		return &struct{ Body GrantDTO }{Body: GrantDTO{ServerID: sv.ID, UserID: u.ID, Username: u.Username, Perms: pm.Names()}}, nil
	})

	huma.Register(s.API, huma.Operation{
		OperationID: "revokeServerAccess", Method: http.MethodDelete, Path: "/api/servers/{id}/access/{user}", Tags: []string{tagAccess},
		Summary: "Retirer l'accès d'un compte", Metadata: sessionOnly, DefaultStatus: http.StatusNoContent,
	}, func(ctx context.Context, in *struct {
		ServerID
		UserPath
	}) (*struct{}, error) {
		sv, err := s.access(ctx, in.ID, auth.PermAdmin)
		if err != nil {
			return nil, err
		}
		u, err := s.store.UserByID(ctx, in.User)
		if err != nil {
			return nil, userErr(err)
		}
		if err := s.store.DeleteGrant(ctx, u.ID, sv.ID); err != nil {
			return nil, err
		}
		s.audit(ctx, "access.revoke", sv.Slug+" → "+u.Username)
		return nil, nil
	})

	// ---- mon compte : mot de passe et clés d'API ----
	huma.Register(s.API, huma.Operation{
		OperationID: "changePassword", Method: http.MethodPut, Path: "/api/me/password", Tags: []string{tagAccess},
		Summary: "Changer son mot de passe", Description: "Ferme les autres sessions du compte.",
		Metadata: sessionOnly, DefaultStatus: http.StatusNoContent, Errors: []int{http.StatusUnauthorized, http.StatusTooManyRequests},
	}, func(ctx context.Context, in *struct {
		Body struct {
			Current string `json:"current" minLength:"1" maxLength:"256"`
			Next    string `json:"next" minLength:"1" maxLength:"256"`
		}
	}) (*struct{}, error) {
		p := principal(ctx)
		ukey := "u:" + strings.ToLower(p.User.Username)
		if blocked, wait := s.userLim.Blocked(ukey); blocked {
			return nil, tooMany(wait)
		}
		if ok, _ := auth.VerifyPassword(p.User.PasswordHash, in.Body.Current); !ok {
			s.userLim.Fail(ukey)
			return nil, huma.Error401Unauthorized("Mot de passe actuel incorrect.")
		}
		if err := auth.ValidatePassword(in.Body.Next); err != nil {
			return nil, huma.Error422UnprocessableEntity(capitalize(err.Error()) + ".")
		}
		h, err := auth.HashPassword(in.Body.Next)
		if err != nil {
			return nil, err
		}
		if err := s.store.SetPassword(ctx, p.User.ID, h); err != nil {
			return nil, err
		}
		if _, err := s.store.DB.ExecContext(ctx, `DELETE FROM auth_sessions WHERE user_id = ? AND id_hash <> ?`, p.User.ID, p.SessionID); err != nil {
			return nil, err
		}
		s.audit(ctx, "auth.password_change", "")
		return nil, nil
	})

	huma.Register(s.API, huma.Operation{
		OperationID: "listKeys", Method: http.MethodGet, Path: "/api/me/keys", Tags: []string{tagAccess},
		Summary: "Mes clés d'API", Metadata: sessionOnly,
	}, func(ctx context.Context, _ *struct{}) (*struct {
		Body struct {
			Keys []KeyDTO `json:"keys"`
		}
	}, error) {
		ks, err := s.store.APIKeys(ctx, principal(ctx).User.ID)
		if err != nil {
			return nil, err
		}
		out := &struct {
			Body struct {
				Keys []KeyDTO `json:"keys"`
			}
		}{}
		out.Body.Keys = []KeyDTO{}
		for _, k := range ks {
			out.Body.Keys = append(out.Body.Keys, keyDTO(k))
		}
		return out, nil
	})

	huma.Register(s.API, huma.Operation{
		OperationID: "createKey", Method: http.MethodPost, Path: "/api/me/keys", Tags: []string{tagAccess},
		Summary:     "Créer une clé d'API",
		Description: "La clé agit avec les droits de son compte (ou en lecture seule). Elle est renvoyée une seule fois : Craftarr n'en garde que l'empreinte. À envoyer dans l'en-tête « Authorization: Bearer … ».",
		Metadata:    sessionOnly, DefaultStatus: http.StatusCreated,
	}, func(ctx context.Context, in *struct {
		Body struct {
			Name        string   `json:"name" minLength:"1" maxLength:"48"`
			ReadOnly    bool     `json:"readOnly"`
			ExpiresDays int      `json:"expiresDays" minimum:"0" maximum:"3650" doc:"0 = n'expire jamais"`
			Servers     []string `json:"servers,omitempty" maxItems:"200" doc:"Limiter la clé à ces serveurs (ids) ; absent ou vide = tous ceux du compte. Une clé limitée n'a aucun droit d'administration de l'instance."`
		}
	}) (*struct {
		Body struct {
			Key    KeyDTO `json:"key"`
			Secret string `json:"secret" doc:"La clé complète, affichée une seule fois"`
		}
	}, error) {
		p := principal(ctx)
		tok, _ := auth.NewToken()
		secret := KeyPrefix + tok
		h := auth.HashToken(secret)
		k := &store.APIKey{UserID: p.User.ID, Name: strings.TrimSpace(in.Body.Name), Prefix: secret[:len(KeyPrefix)+6], ReadOnly: in.Body.ReadOnly}
		if k.Name == "" {
			return nil, huma.Error422UnprocessableEntity("Le nom est obligatoire.")
		}
		if in.Body.ExpiresDays > 0 {
			k.ExpiresAt = time.Now().Add(time.Duration(in.Body.ExpiresDays) * 24 * time.Hour).UnixMilli()
		}
		for _, id := range slices.Compact(slices.Sorted(slices.Values(in.Body.Servers))) {
			_, ok, err := s.perms(ctx, id)
			if err != nil {
				return nil, err
			}
			if _, e := s.store.ServerByID(ctx, id); e != nil {
				ok = false
			}
			if !ok {
				return nil, huma.Error422UnprocessableEntity("Serveur inconnu ou inaccessible : " + id + ".")
			}
			k.Servers = append(k.Servers, id)
		}
		if err := s.store.CreateAPIKey(ctx, k, h); errors.Is(err, store.ErrConflict) {
			return nil, huma.Error409Conflict("Trop de clés : révoquez-en une d'abord.")
		} else if err != nil {
			return nil, err
		}
		s.audit(ctx, "key.create", k.Name)
		out := &struct {
			Body struct {
				Key    KeyDTO `json:"key"`
				Secret string `json:"secret" doc:"La clé complète, affichée une seule fois"`
			}
		}{}
		out.Body.Key, out.Body.Secret = keyDTO(*k), secret
		return out, nil
	})

	huma.Register(s.API, huma.Operation{
		OperationID: "deleteKey", Method: http.MethodDelete, Path: "/api/me/keys/{key}", Tags: []string{tagAccess},
		Summary: "Révoquer une clé d'API", Metadata: sessionOnly, DefaultStatus: http.StatusNoContent,
	}, func(ctx context.Context, in *struct {
		Key string `path:"key" minLength:"32" maxLength:"32" pattern:"^[0-9a-f]+$"`
	}) (*struct{}, error) {
		name := in.Key[:8]
		keys, _ := s.store.APIKeys(ctx, principal(ctx).User.ID)
		for _, k := range keys {
			if k.ID == in.Key {
				name = k.Name
			}
		}
		if err := s.store.DeleteAPIKey(ctx, principal(ctx).User.ID, in.Key); errors.Is(err, store.ErrNotFound) {
			return nil, huma.Error404NotFound("Clé introuvable.")
		} else if err != nil {
			return nil, err
		}
		s.audit(ctx, "key.revoke", name)
		return nil, nil
	})
}

func capitalize(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}
