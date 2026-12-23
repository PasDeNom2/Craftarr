package api

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/craftarr/craftarr/v2/internal/notify"
)

func TestWebhooksAPI(t *testing.T) {
	h := newHarness(t)
	h.srv.notify = notify.New(h.srv.store, make([]byte, 32), slog.New(slog.NewTextHandler(io.Discard, nil)))
	got := 0
	dst := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { got++; w.WriteHeader(204) }))
	defer dst.Close()
	expect(t, h.do("POST", "/api/setup", `{"username":"alix","password":"correct horse battery"}`, true), 201)

	expect(t, h.do("POST", "/api/notifications", `{"name":"Discord","kind":"discord","url":"ftp://x"}`, true), 422)
	expect(t, h.do("POST", "/api/notifications", `{"name":"Discord","kind":"discord","url":"`+dst.URL+`/jeton","events":["inconnu"]}`, true), 422)
	w := h.do("POST", "/api/notifications", `{"name":"Discord","kind":"discord","url":"`+dst.URL+`/jeton","events":["server.crashed","backup.failed"]}`, true)
	expect(t, w, 201)
	var hk WebhookDTO
	json.Unmarshal(w.Body.Bytes(), &hk)
	if strings.Contains(w.Body.String(), "jeton") || hk.Host == "" || len(hk.Events) != 2 {
		t.Fatalf("création : %s", w.Body)
	}
	// modification sans URL : l'URL enregistrée est gardée
	expect(t, h.do("PATCH", "/api/notifications/"+hk.ID, `{"enabled":false}`, true), 200)
	w = h.do("POST", "/api/notifications/"+hk.ID+"/test", "", true)
	expect(t, w, 200)
	if got != 1 || !strings.Contains(w.Body.String(), `"lastOk":true`) {
		t.Fatalf("essai : %d %s", got, w.Body)
	}
	w = h.do("GET", "/api/notifications", "", false)
	expect(t, w, 200)
	if strings.Contains(w.Body.String(), "jeton") || !strings.Contains(w.Body.String(), `"kind":"player.join"`) {
		t.Fatalf("liste : %s", w.Body)
	}
	expect(t, h.do("DELETE", "/api/notifications/"+hk.ID, "", true), 204)
	expect(t, h.do("DELETE", "/api/notifications/"+hk.ID, "", true), 404)
}
