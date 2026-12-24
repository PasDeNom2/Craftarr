package api

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/craftarr/craftarr/v2/internal/auth"
)

func TestAccessAndKeys(t *testing.T) {
	h := newHarness(t)
	expect(t, h.do("POST", "/api/setup", `{"username":"alix","password":"correct horse battery"}`, true), 201)
	adminCookie := h.cookie

	// création d'un compte : mot de passe généré, renvoyé une fois
	w := h.do("POST", "/api/users", `{"username":"bob","role":"user"}`, true)
	expect(t, w, 201)
	var np struct{ Username, Password string }
	json.Unmarshal(w.Body.Bytes(), &np)
	if np.Password == "" {
		t.Fatal("mot de passe absent")
	}
	expect(t, h.do("POST", "/api/users", `{"username":"BOB","role":"user"}`, true), 409)

	var list struct {
		Users []UserDTO
		Perms []PermInfo
	}
	w = h.do("GET", "/api/users", "", false)
	expect(t, w, 200)
	json.Unmarshal(w.Body.Bytes(), &list)
	if len(list.Users) != 2 || len(list.Perms) != len(auth.PermNames) || strings.Contains(w.Body.String(), "argon2") {
		t.Fatalf("liste : %s", w.Body)
	}
	var alixID, bobID string
	for _, u := range list.Users {
		if u.Username == "alix" {
			alixID = u.ID
		} else {
			bobID = u.ID
		}
	}

	// protections : soi-même, dernier administrateur
	expect(t, h.do("PATCH", "/api/users/"+alixID, `{"role":"user"}`, true), 409)
	expect(t, h.do("DELETE", "/api/users/"+alixID, "", true), 409)

	// bob, simple utilisateur : pas d'administration
	h.cookie = nil
	expect(t, h.do("POST", "/api/auth/login", `{"username":"bob","password":"`+np.Password+`"}`, true), 200)
	bobCookie := h.cookie
	expect(t, h.do("GET", "/api/users", "", false), 403)
	expect(t, h.do("POST", "/api/users", `{"username":"eve","role":"admin"}`, true), 403)

	// changement de mot de passe
	expect(t, h.do("PUT", "/api/me/password", `{"current":"faux","next":"un nouveau mot de passe"}`, true), 401)
	expect(t, h.do("PUT", "/api/me/password", `{"current":"`+np.Password+`","next":"court"}`, true), 422)
	expect(t, h.do("PUT", "/api/me/password", `{"current":"`+np.Password+`","next":"un nouveau mot de passe"}`, true), 204)
	expect(t, h.do("GET", "/api/me", "", false), 200) // la session courante reste ouverte

	// clés d'API
	w = h.do("POST", "/api/me/keys", `{"name":"ci","readOnly":false,"expiresDays":0}`, true)
	expect(t, w, 201)
	var ck struct {
		Key    KeyDTO
		Secret string
	}
	json.Unmarshal(w.Body.Bytes(), &ck)
	if !strings.HasPrefix(ck.Secret, KeyPrefix) || !strings.HasPrefix(ck.Secret, ck.Key.Prefix) {
		t.Fatalf("clé : %+v", ck)
	}
	w = h.do("POST", "/api/me/keys", `{"name":"lecture","readOnly":true,"expiresDays":30}`, true)
	expect(t, w, 201)
	var ro struct {
		Key    KeyDTO
		Secret string
	}
	json.Unmarshal(w.Body.Bytes(), &ro)
	w = h.do("GET", "/api/me/keys", "", false)
	if strings.Contains(w.Body.String(), ck.Secret) || strings.Count(w.Body.String(), `"id"`) != 2 {
		t.Fatalf("la liste ne doit jamais contenir la clé : %s", w.Body)
	}

	h.cookie = nil
	key := func(k string) []string { return []string{"Authorization", "Bearer " + k} }
	w = h.do("GET", "/api/me", "", false, key(ck.Secret)...)
	expect(t, w, 200)
	if !strings.Contains(w.Body.String(), `"username":"bob"`) {
		t.Fatalf("me par clé : %s", w.Body)
	}
	// une clé n'exige pas l'en-tête CSRF, mais ne gère ni les clés, ni les comptes, ni le mot de passe
	expect(t, h.do("POST", "/api/me/keys", `{"name":"x","readOnly":false,"expiresDays":0}`, false, key(ck.Secret)...), 403)
	expect(t, h.do("PUT", "/api/me/password", `{"current":"a","next":"bbbbbbbbbbbb"}`, false, key(ck.Secret)...), 403)
	expect(t, h.do("POST", "/api/auth/logout", "", false, key(ck.Secret)...), 403)
	// lecture seule : aucune écriture
	expect(t, h.do("GET", "/api/me", "", false, key(ro.Secret)...), 200)
	expect(t, h.do("POST", "/api/servers", `{"name":"x","kind":"vanilla","ramMb":1024}`, false, key(ro.Secret)...), 403)
	// clé invalide : 401, même accompagnée d'un cookie valide
	h.cookie = bobCookie
	expect(t, h.do("GET", "/api/me", "", false, key(KeyPrefix+"inconnue")...), 401)
	// « Basic … » est ajouté par un reverse proxy à mot de passe : la session reste valable
	expect(t, h.do("GET", "/api/me", "", false, "Authorization", "Basic Ym9iOng="), 200)
	h.cookie = nil
	expect(t, h.do("GET", "/api/me", "", false, "Authorization", "Basic Ym9iOng="), 401)
	h.cookie = nil

	// révocation
	h.cookie = bobCookie
	expect(t, h.do("DELETE", "/api/me/keys/"+ck.Key.ID, "", true), 204)
	h.cookie = nil
	expect(t, h.do("GET", "/api/me", "", false, key(ck.Secret)...), 401)

	// compte désactivé : sessions fermées, clés suspendues
	h.cookie = adminCookie
	expect(t, h.do("PATCH", "/api/users/"+bobID, `{"disabled":true}`, true), 200)
	h.cookie = bobCookie
	expect(t, h.do("GET", "/api/me", "", false), 401)
	h.cookie = nil
	expect(t, h.do("GET", "/api/me", "", false, key(ro.Secret)...), 401)

	// promotion puis suppression ; le dernier administrateur actif reste protégé
	h.cookie = adminCookie
	expect(t, h.do("PATCH", "/api/users/"+bobID, `{"disabled":false,"role":"admin"}`, true), 200)
	expect(t, h.do("DELETE", "/api/users/"+bobID, "", true), 204)
	expect(t, h.do("DELETE", "/api/users/"+bobID, "", true), 404)
}

func TestPerms(t *testing.T) {
	p, ok := auth.ParsePerms([]string{"files.write", "console"})
	if !ok || !p.Has(auth.PermFilesRead) || !p.Has(auth.PermConsole) || p.Has(auth.PermControl) || p.Has(auth.PermAdmin) {
		t.Fatalf("perms = %v", p.Names())
	}
	if _, ok := auth.ParsePerms([]string{"root"}); ok {
		t.Fatal("droit inconnu accepté")
	}
	if !auth.Perm(0).Has(auth.PermView) || auth.PermAll.Has(auth.PermAdmin) {
		t.Fatal("lecture / admin")
	}
}
