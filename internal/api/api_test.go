package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/craftarr/craftarr/v2/internal/config"
	"github.com/craftarr/craftarr/v2/internal/store"
)

type harness struct {
	t      *testing.T
	srv    *Server
	cookie *http.Cookie
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	st, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "t.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	cfg := &config.Config{SessionTTL: 24 * time.Hour, CookieSecure: config.CookieSecureAuto}
	spa := SPA(fstest.MapFS{
		"index.html":         {Data: []byte("<!doctype html>app")},
		"assets/app-1.js":    {Data: []byte("console.log(1)")},
		"assets/app-1.js.gz": {Data: []byte("GZ")},
	})
	return &harness{t: t, srv: New(cfg, st, slog.New(slog.NewTextHandler(io.Discard, nil)), spa)}
}

// do envoie une requête ; csrf ajoute l'en-tête X-Craftarr.
func (h *harness) do(method, path, body string, csrf bool, hdr ...string) *httptest.ResponseRecorder {
	h.t.Helper()
	var rd io.Reader
	if body != "" {
		rd = strings.NewReader(body)
	}
	r := httptest.NewRequest(method, path, rd)
	r.RemoteAddr = "192.168.1.10:5555"
	if body != "" {
		r.Header.Set("Content-Type", "application/json")
	}
	if csrf {
		r.Header.Set("X-Craftarr", "1")
	}
	for i := 0; i+1 < len(hdr); i += 2 {
		r.Header.Set(hdr[i], hdr[i+1])
	}
	if h.cookie != nil {
		r.AddCookie(h.cookie)
	}
	w := httptest.NewRecorder()
	h.srv.ServeHTTP(w, r)
	for _, c := range w.Result().Cookies() {
		if c.MaxAge < 0 {
			h.cookie = nil
		} else {
			h.cookie = c
		}
	}
	return w
}

func expect(t *testing.T, w *httptest.ResponseRecorder, status int) {
	t.Helper()
	if w.Code != status {
		t.Fatalf("statut %d, attendu %d — %s", w.Code, status, w.Body.String())
	}
}

// Le premier compte ne se crée qu'avec le code des journaux.
func TestSetupCode(t *testing.T) {
	h := newHarness(t)
	h.srv.setup.code = "ABCD-2345"
	if w := h.do("GET", "/api/setup", "", false); !strings.Contains(w.Body.String(), `"codeRequired":true`) || strings.Contains(w.Body.String(), "ABCD") {
		t.Fatalf("état : %s", w.Body)
	}
	body := func(code string) string {
		return `{"username":"alix","password":"correct horse battery","code":"` + code + `"}`
	}
	expect(t, h.do("POST", "/api/setup", `{"username":"alix","password":"correct horse battery"}`, true), 403)
	expect(t, h.do("POST", "/api/setup", body("AAAA-AAAA"), true), 403)
	expect(t, h.do("POST", "/api/setup/import", `{"code":"AAAA-AAAA"}`, true), 403)
	expect(t, h.do("POST", "/api/setup/import", `{"code":"ABCD-2345"}`, true), 409) // rien à reprendre
	expect(t, h.do("POST", "/api/setup", body("abcd 2345"), true), 201)
	expect(t, h.do("POST", "/api/setup", body("ABCD-2345"), true), 409)
	// au-delà de 20 essais, l'adresse est bloquée même avec le bon code
	h = newHarness(t)
	h.srv.setup.code = "ABCD-2345"
	for range 20 {
		expect(t, h.do("POST", "/api/setup", body("AAAA-AAAA"), true), 403)
	}
	expect(t, h.do("POST", "/api/setup", body("ABCD-2345"), true), 429)
}

func TestSetupImport(t *testing.T) {
	h := newHarness(t)
	h.srv.setup.code = "ABCD-2345"
	fail, done := true, make(chan bool, 1)
	h.srv.setup.prev = &PreviousInstall{Found: func() bool { return true }, Check: func(context.Context) error { return nil }, Restart: func() { done <- true },
		Import: func(_ context.Context, line func(string)) ([]string, error) {
			line("copie")
			if fail {
				return nil, errors.New("disque plein")
			}
			return []string{"à savoir"}, nil
		}}
	poll := func(body, want string) string {
		for range 100 {
			if w := h.do("POST", "/api/setup/import", body, true); w.Code == 200 && strings.Contains(w.Body.String(), want) {
				return w.Body.String()
			}
			body = `{"code":"ABCD-2345"}`
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("jamais %s", want)
		return ""
	}
	if s := poll(`{"code":"ABCD-2345"}`, `"failed"`); !strings.Contains(s, "disque plein") {
		t.Fatal(s)
	}
	fail = false
	if s := poll(`{"code":"ABCD-2345","retry":true}`, `"done"`); !strings.Contains(s, "à savoir") {
		t.Fatal(s)
	}
	<-done
}

func TestSetupLoginFlow(t *testing.T) {
	h := newHarness(t)

	w := h.do("GET", "/api/setup", "", false)
	expect(t, w, 200)
	if !strings.Contains(w.Body.String(), `"needed":true`) {
		t.Fatalf("setup doit être demandé : %s", w.Body)
	}

	// /api/me sans session
	expect(t, h.do("GET", "/api/me", "", false), 401)
	// /api/session est public et ne renvoie jamais 401
	w = h.do("GET", "/api/session", "", false)
	expect(t, w, 200)
	if !strings.Contains(w.Body.String(), `"setupNeeded":true`) || strings.Contains(w.Body.String(), `"user"`) {
		t.Fatalf("session anonyme : %s", w.Body)
	}

	// mot de passe trop court
	expect(t, h.do("POST", "/api/setup", `{"username":"alix","password":"court"}`, true), 422)
	// nom de compte invalide (validation par le schéma)
	expect(t, h.do("POST", "/api/setup", `{"username":"a l","password":"0123456789"}`, true), 422)

	w = h.do("POST", "/api/setup", `{"username":"alix","password":"correct horse battery"}`, true)
	expect(t, w, 201)
	if h.cookie == nil || h.cookie.Name != "craftarr" || !h.cookie.HttpOnly || h.cookie.SameSite != http.SameSiteStrictMode {
		t.Fatalf("cookie de session incorrect : %+v", h.cookie)
	}
	if strings.Contains(w.Body.String(), "argon2") || strings.Contains(w.Body.String(), "password") {
		t.Fatalf("la réponse ne doit contenir aucune donnée sensible : %s", w.Body)
	}

	// second setup refusé
	h2cookie := h.cookie
	h.cookie = nil
	expect(t, h.do("POST", "/api/setup", `{"username":"bob","password":"correct horse battery"}`, true), 409)
	h.cookie = h2cookie

	w = h.do("GET", "/api/session", "", false)
	if !strings.Contains(w.Body.String(), `"username":"alix"`) || !strings.Contains(w.Body.String(), `"setupNeeded":false`) {
		t.Fatalf("session connectée : %s", w.Body)
	}
	w = h.do("GET", "/api/me", "", false)
	expect(t, w, 200)
	var me MeDTO
	json.Unmarshal(w.Body.Bytes(), &me)
	if me.Username != "alix" || me.Role != "admin" {
		t.Fatalf("me = %+v", me)
	}

	// déconnexion : le cookie est effacé et la session révoquée côté serveur
	old := h.cookie
	expect(t, h.do("POST", "/api/auth/logout", "", true), 204)
	if h.cookie != nil {
		t.Fatal("le cookie doit être effacé")
	}
	h.cookie = old
	expect(t, h.do("GET", "/api/me", "", false), 401)
	h.cookie = nil

	// reconnexion (nom insensible à la casse)
	expect(t, h.do("POST", "/api/auth/login", `{"username":"ALIX","password":"correct horse battery"}`, true), 200)
	expect(t, h.do("GET", "/api/me", "", false), 200)
}

func TestCSRFHeaderRequired(t *testing.T) {
	h := newHarness(t)
	w := h.do("POST", "/api/setup", `{"username":"alix","password":"correct horse battery"}`, false)
	expect(t, w, 403)
	if n, _ := h.srv.store.CountUsers(context.Background()); n != 0 {
		t.Fatal("la requête sans en-tête ne doit rien créer")
	}
}

func TestLoginRateLimit(t *testing.T) {
	h := newHarness(t)
	h.do("POST", "/api/setup", `{"username":"alix","password":"correct horse battery"}`, true)
	h.cookie = nil
	for i := 0; i < 5; i++ {
		expect(t, h.do("POST", "/api/auth/login", `{"username":"alix","password":"mauvais-mot-de-passe"}`, true), 401)
	}
	w := h.do("POST", "/api/auth/login", `{"username":"alix","password":"correct horse battery"}`, true)
	expect(t, w, 429)
	if w.Header().Get("Retry-After") == "" {
		t.Fatal("Retry-After manquant")
	}
	var why struct{ Detail string }
	if json.Unmarshal(w.Body.Bytes(), &why); !strings.HasPrefix(why.Detail, "Trop de tentatives. Réessayez dans ") {
		t.Fatalf("le délai n'est pas annoncé : %s", w.Body)
	}
	// un compte inexistant renvoie la même erreur qu'un mauvais mot de passe
	w = h.do("POST", "/api/auth/login", `{"username":"personne","password":"xxxxxxxxxx"}`, true)
	expect(t, w, 401)
}

func TestSecureCookieBehindTLSProxy(t *testing.T) {
	h := newHarness(t)
	h.srv.cfg.TrustProxy = true
	h.do("POST", "/api/setup", `{"username":"alix","password":"correct horse battery"}`, true, "X-Forwarded-Proto", "https")
	if h.cookie == nil || h.cookie.Name != "__Host-craftarr" || !h.cookie.Secure {
		t.Fatalf("attendu un cookie __Host- sécurisé, obtenu %+v", h.cookie)
	}
	expect(t, h.do("GET", "/api/me", "", false), 200)
}

func TestHealthAndHeaders(t *testing.T) {
	h := newHarness(t)
	w := h.do("GET", "/api/healthz", "", false)
	expect(t, w, 200)
	if !strings.Contains(w.Body.String(), `"status":"ok"`) {
		t.Fatal(w.Body.String())
	}
	if csp := w.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "script-src 'self'") {
		t.Fatalf("CSP absente : %q", csp)
	}
	expect(t, h.do("GET", "/api/openapi.json", "", false), 200)
}

func TestSPA(t *testing.T) {
	h := newHarness(t)
	w := h.do("GET", "/s/atm10/console", "", false)
	expect(t, w, 200)
	if w.Body.String() != "<!doctype html>app" || w.Header().Get("Cache-Control") != "no-cache" {
		t.Fatalf("une route client doit renvoyer index.html non mis en cache : %q", w.Header().Get("Cache-Control"))
	}
	w = h.do("GET", "/assets/app-1.js", "", false, "Accept-Encoding", "gzip, br")
	expect(t, w, 200)
	if w.Header().Get("Content-Encoding") != "gzip" || !strings.Contains(w.Header().Get("Cache-Control"), "immutable") {
		t.Fatalf("asset : encodage %q, cache %q", w.Header().Get("Content-Encoding"), w.Header().Get("Cache-Control"))
	}
	expect(t, h.do("GET", "/assets/absent.js", "", false), 404)
	expect(t, h.do("GET", "/api/inexistant", "", false), 404)
}
