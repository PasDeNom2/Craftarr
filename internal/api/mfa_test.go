package api

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/craftarr/craftarr/v2/internal/auth"
	"github.com/craftarr/craftarr/v2/internal/secret"
	"github.com/craftarr/craftarr/v2/internal/store"
)

func TestTwoFactor(t *testing.T) {
	h := newHarness(t)
	h.srv.box = secret.NewBox(make([]byte, 32))
	const pw = "correct horse battery"
	expect(t, h.do("POST", "/api/setup", `{"username":"alix","password":"`+pw+`"}`, true), 201)

	// préparation : mot de passe exigé, secret et QR renvoyés, rien d'activé
	expect(t, h.do("POST", "/api/me/2fa/setup", `{"password":"faux"}`, true), 401)
	w := h.do("POST", "/api/me/2fa/setup", `{"password":"`+pw+`"}`, true)
	expect(t, w, 200)
	var setup struct {
		Secret, URI string
		QR          []string
	}
	json.Unmarshal(w.Body.Bytes(), &setup)
	if len(setup.Secret) != 32 || !strings.HasPrefix(setup.URI, "otpauth://totp/Craftarr:alix?") || len(setup.QR) < 21 || len(setup.QR[0]) != len(setup.QR) {
		t.Fatalf("préparation : %s", w.Body)
	}
	if !strings.Contains(h.do("GET", "/api/me", "", false).Body.String(), `"twoFactor":false`) {
		t.Fatal("activée trop tôt")
	}
	expect(t, h.do("POST", "/api/me/2fa/enable", `{"code":"000000"}`, true), 401)
	code, _ := auth.TOTPCode(setup.Secret, time.Now())
	w = h.do("POST", "/api/me/2fa/enable", `{"code":"`+code+`"}`, true)
	expect(t, w, 200)
	var rec struct{ RecoveryCodes []string }
	json.Unmarshal(w.Body.Bytes(), &rec)
	if len(rec.RecoveryCodes) != auth.RecoveryCodeCount {
		t.Fatalf("codes : %s", w.Body)
	}
	if n, ct, _ := h.srv.store.Secret(context.Background(), "totp", principalID(t, h)); n == nil || strings.Contains(string(ct), setup.Secret) {
		t.Fatal("secret absent ou en clair")
	}

	// connexion : le mot de passe seul n'ouvre pas de session
	h.cookie = nil
	w = h.do("POST", "/api/auth/login", `{"username":"alix","password":"`+pw+`"}`, true)
	expect(t, w, 200)
	var lr LoginResult
	json.Unmarshal(w.Body.Bytes(), &lr)
	if !lr.MFARequired || lr.Ticket == "" || lr.User != nil || h.cookie != nil {
		t.Fatalf("connexion sans second facteur : %s", w.Body)
	}
	expect(t, h.do("GET", "/api/me", "", false), 401)
	// le code déjà utilisé pour l'activation ne resert pas
	expect(t, h.do("POST", "/api/auth/mfa", `{"ticket":"`+lr.Ticket+`","code":"`+code+`"}`, true), 401)
	expect(t, h.do("POST", "/api/auth/mfa", `{"ticket":"inconnu","code":"123456"}`, true), 401)
	// code de secours : accepté une fois
	w = h.do("POST", "/api/auth/mfa", `{"ticket":"`+lr.Ticket+`","code":"`+strings.ToLower(rec.RecoveryCodes[0])+`"}`, true)
	expect(t, w, 200)
	if h.cookie == nil || !strings.Contains(w.Body.String(), `"twoFactor":true`) {
		t.Fatalf("session non ouverte : %s", w.Body)
	}
	// ticket à usage unique
	expect(t, h.do("POST", "/api/auth/mfa", `{"ticket":"`+lr.Ticket+`","code":"`+rec.RecoveryCodes[1]+`"}`, true), 401)
	w = h.do("GET", "/api/me/2fa", "", false)
	if !strings.Contains(w.Body.String(), `"recoveryLeft":9`) {
		t.Fatalf("état : %s", w.Body)
	}
	// le même code de secours ne resert pas
	h.cookie = nil
	json.Unmarshal(h.do("POST", "/api/auth/login", `{"username":"alix","password":"`+pw+`"}`, true).Body.Bytes(), &lr)
	expect(t, h.do("POST", "/api/auth/mfa", `{"ticket":"`+lr.Ticket+`","code":"`+rec.RecoveryCodes[0]+`"}`, true), 401)
	// cinq essais au plus par ticket
	for range 4 {
		h.do("POST", "/api/auth/mfa", `{"ticket":"`+lr.Ticket+`","code":"000000"}`, true)
	}
	w = h.do("POST", "/api/auth/mfa", `{"ticket":"`+lr.Ticket+`","code":"`+rec.RecoveryCodes[2]+`"}`, true)
	expect(t, w, 401)
	json.Unmarshal(h.do("POST", "/api/auth/login", `{"username":"alix","password":"`+pw+`"}`, true).Body.Bytes(), &lr)
	expect(t, h.do("POST", "/api/auth/mfa", `{"ticket":"`+lr.Ticket+`","code":"`+rec.RecoveryCodes[2]+`"}`, true), 200)

	// nouveaux codes, puis désactivation (mot de passe + code)
	w = h.do("POST", "/api/me/2fa/recovery", `{"password":"`+pw+`"}`, true)
	expect(t, w, 200)
	json.Unmarshal(w.Body.Bytes(), &rec)
	expect(t, h.do("POST", "/api/me/2fa/disable", `{"password":"`+pw+`","code":"000000"}`, true), 401)
	expect(t, h.do("POST", "/api/me/2fa/disable", `{"password":"`+pw+`","code":"`+rec.RecoveryCodes[0]+`"}`, true), 204)
	h.cookie = nil
	w = h.do("POST", "/api/auth/login", `{"username":"alix","password":"`+pw+`"}`, true)
	if h.cookie == nil || strings.Contains(w.Body.String(), `"mfaRequired":true`) {
		t.Fatalf("désactivation : %s", w.Body)
	}

	// journal : échec et connexion à deux facteurs notés
	w = h.do("GET", "/api/activity?action=auth.mfa,auth.2fa", "", false)
	expect(t, w, 200)
	for _, want := range []string{"auth.mfa_failed", "auth.2fa_enable", "auth.2fa_disable"} {
		if !strings.Contains(w.Body.String(), want) {
			t.Fatalf("journal sans %s : %s", want, w.Body)
		}
	}
}

func principalID(t *testing.T, h *harness) string {
	var me MeDTO
	json.Unmarshal(h.do("GET", "/api/me", "", false).Body.Bytes(), &me)
	return me.ID
}

func TestLimitedKeysAndActivity(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	expect(t, h.do("POST", "/api/setup", `{"username":"alix","password":"correct horse battery"}`, true), 201)
	a := &store.Server{Name: "A", Kind: "paper", RAMMB: 1024}
	b := &store.Server{Name: "B", Kind: "paper", RAMMB: 1024}
	h.srv.store.CreateServer(ctx, a)
	h.srv.store.CreateServer(ctx, b)

	expect(t, h.do("POST", "/api/me/keys", `{"name":"x","readOnly":false,"expiresDays":0,"servers":["`+strings.Repeat("0", 32)+`"]}`, true), 422)
	w := h.do("POST", "/api/me/keys", `{"name":"limitée","readOnly":false,"expiresDays":0,"servers":["`+a.ID+`"]}`, true)
	expect(t, w, 201)
	var ck struct {
		Key    KeyDTO
		Secret string
	}
	json.Unmarshal(w.Body.Bytes(), &ck)
	if len(ck.Key.Servers) != 1 || ck.Key.Servers[0] != a.ID {
		t.Fatalf("clé : %s", w.Body)
	}
	key, uRow, err := h.srv.store.APIKeyUser(ctx, auth.HashToken(ck.Secret), store.Now())
	if err != nil {
		t.Fatal(err)
	}
	p := &Principal{User: uRow, Key: key}
	pctx := context.WithValue(ctx, userKey, p)
	if p.admin() {
		t.Fatal("une clé limitée garde les droits d'administration")
	}
	if pm, ok, _ := h.srv.perms(pctx, a.ID); !ok || pm != auth.PermAll {
		t.Fatal("serveur autorisé refusé")
	}
	if _, ok, _ := h.srv.perms(pctx, b.ID); ok {
		t.Fatal("serveur hors de la clé accessible")
	}

	// journal : filtres, pagination, recherche, et limitation aux propres actions hors administration
	for i := range 5 {
		h.srv.store.Audit(ctx, store.AuditEntry{Actor: "bob", Action: "server.start", Target: "srv" + string(rune('a'+i))})
	}
	h.srv.store.Audit(ctx, store.AuditEntry{Actor: "bob", Action: "files.write", Target: "a", Detail: "=cmd|' /C calc'!A0"})
	w = h.do("GET", "/api/activity?limit=2&action=server.", "", false)
	expect(t, w, 200)
	var page struct {
		Entries  []ActivityEntry
		Next     int64
		Actors   []string
		Families []string
	}
	json.Unmarshal(w.Body.Bytes(), &page)
	if len(page.Entries) != 2 || page.Next == 0 || page.Entries[0].Target != "srve" || len(page.Families) < 2 {
		t.Fatalf("page : %s", w.Body)
	}
	before := page.Next
	page.Next = 0
	json.Unmarshal(h.do("GET", "/api/activity?limit=10&action=server.&before="+strconv.FormatInt(before, 10), "", false).Body.Bytes(), &page)
	if len(page.Entries) != 3 || page.Next != 0 {
		t.Fatalf("page 2 : %+v", page)
	}
	json.Unmarshal(h.do("GET", "/api/activity?q=calc", "", false).Body.Bytes(), &page)
	if len(page.Entries) != 1 {
		t.Fatalf("recherche : %+v", page)
	}
	// clé limitée : seulement les actions de son compte
	w = h.do("GET", "/api/activity", "", false, "Authorization", "Bearer "+ck.Secret)
	expect(t, w, 200)
	if strings.Contains(w.Body.String(), `"bob"`) {
		t.Fatalf("une clé limitée voit tout le journal : %s", w.Body)
	}
	// export CSV : BOM, point-virgule, formules neutralisées
	w = h.do("GET", "/api/activity.csv?actor=bob", "", false)
	expect(t, w, 200)
	body := w.Body.String()
	if !strings.HasPrefix(body, "\xEF\xBB\xBFdate;auteur;") || !strings.Contains(body, ";'=cmd") || !strings.Contains(w.Header().Get("Content-Disposition"), "attachment") {
		t.Fatalf("csv : %q", body)
	}
}

// Le journal montre des noms, pas des identifiants, y compris pour les entrées des versions précédentes.
func TestActivityNames(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	expect(t, h.do("POST", "/api/setup", `{"username":"alix","password":"correct horse battery"}`, true), 201)
	st := h.srv.store
	sv := &store.Server{Name: "Survie", Kind: "modpack", RAMMB: 1024, Pack: store.Pack{Source: "modrinth", ProjectID: "PPP", Name: "Cobblemon"}}
	if err := st.CreateServer(ctx, sv); err != nil {
		t.Fatal(err)
	}
	st.ReplaceInstalled(ctx, sv.ID, nil, []store.InstalledFile{{Path: "mods/s.jar", SHA256: "a", Origin: "mod", Source: "modrinth", ProjectID: "AANobbMI", Name: "Sodium"}})
	bk := &store.Backup{ID: store.NewID(), ServerID: sv.ID, SnapshotID: "x", Trigger: "manuelle", CreatedAt: time.Date(2026, 12, 26, 14, 3, 0, 0, time.Local).UnixMilli()}
	if err := st.InsertBackup(ctx, bk); err != nil {
		t.Fatal(err)
	}
	gone := store.NewID()
	want := []string{"survie (Sodium)", "survie (Cobblemon)", "survie (Cobblemon)", "survie (modrinth:inconnu)", "survie (2026-12-26 14:03)", "survie " + gone, "survie server.properties"}
	for _, e := range [][2]string{{"mod.add", "survie (modrinth:AANobbMI)"}, {"server.create", "survie (modrinth:PPP)"}, {"pack.install", "survie (modrinth:PPP@v1)"},
		{"mod.add", "survie (modrinth:inconnu)"}, {"backup.restore", "survie " + bk.ID}, {"backup.delete", "survie " + gone}, {"file.write", "survie server.properties"}} {
		st.Audit(ctx, store.AuditEntry{Actor: "alix", Action: e[0], Target: e[1]})
	}
	var page struct{ Entries []ActivityEntry }
	json.Unmarshal(h.do("GET", "/api/activity?limit=7", "", false).Body.Bytes(), &page)
	for i, w := range want {
		if got := page.Entries[len(want)-1-i].Target; got != w {
			t.Errorf("%q, attendu %q", got, w)
		}
	}
	if b := h.do("GET", "/api/activity.csv", "", false).Body.String(); !strings.Contains(b, "survie (Sodium)") {
		t.Error(b)
	}
	// une clé révoquée est désignée par son nom
	w := h.do("POST", "/api/me/keys", `{"name":"sauvegardes du NAS","readOnly":true,"expiresDays":0}`, true)
	expect(t, w, 201)
	var ck struct{ Key KeyDTO }
	json.Unmarshal(w.Body.Bytes(), &ck)
	expect(t, h.do("DELETE", "/api/me/keys/"+ck.Key.ID, "", true), 204)
	json.Unmarshal(h.do("GET", "/api/activity?limit=1&action=key.revoke", "", false).Body.Bytes(), &page)
	if len(page.Entries) != 1 || page.Entries[0].Target != "sauvegardes du NAS" {
		t.Errorf("%+v", page.Entries)
	}
}
