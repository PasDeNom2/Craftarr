package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"

	"github.com/craftarr/craftarr/v2/internal/hub"
)

// clientMsg : message envoyé par l'interface. {t:"sub"|"unsub", topic, epoch?, after?}
type clientMsg struct {
	T     string `json:"t"`
	Topic string `json:"topic"`
	Epoch int64  `json:"epoch,omitempty"`
	After uint64 `json:"after,omitempty"`
}

// handleWS : WebSocket multiplexé /api/ws. Authentifié par le cookie de session ; l'en-tête Origin doit
// correspondre à l'hôte (vérifié par la bibliothèque), ce qui bloque le détournement depuis un autre site.
func (s *Server) handleWS(w http.ResponseWriter, r *http.Request) {
	if s.mgr == nil {
		writeProblem(w, http.StatusServiceUnavailable, "Temps réel indisponible.")
		return
	}
	p, err := s.sessionFromRequest(r)
	if err != nil && !errors.Is(err, errBadKey) {
		writeProblem(w, http.StatusInternalServerError, "Erreur interne.")
		return
	}
	if p == nil {
		writeProblem(w, http.StatusUnauthorized, "Session absente ou expirée.")
		return
	}
	c, err := websocket.Accept(w, r, &websocket.AcceptOptions{CompressionMode: websocket.CompressionContextTakeover})
	if err != nil {
		return // réponse d'erreur déjà écrite (origine refusée…)
	}
	c.SetReadLimit(4 << 10)
	ctx, cancel := context.WithCancel(context.WithoutCancel(r.Context()))
	defer cancel()

	// droits : un administrateur voit tout ; compte et réponse sont mis en cache 30 s (vérifiée à chaque publication)
	user, userAt := p.User, time.Now()
	var mu sync.Mutex
	cache := map[string]struct {
		ok bool
		at time.Time
	}{}
	allow := func(id string) bool {
		if !p.keyAllows(id) {
			return false
		}
		mu.Lock()
		defer mu.Unlock()
		if time.Since(userAt) >= 30*time.Second { // le rôle a pu changer pendant la connexion
			u, err := s.store.UserByID(context.Background(), user.ID)
			if err != nil || u.Disabled {
				return false
			}
			user, userAt = u, time.Now()
		}
		if user.Role == "admin" {
			return true
		}
		if e, hit := cache[id]; hit && time.Since(e.at) < 30*time.Second {
			return e.ok
		}
		ok, err := s.store.CanAccessServer(context.Background(), user, id)
		ok = ok && err == nil
		cache[id] = struct {
			ok bool
			at time.Time
		}{ok, time.Now()}
		return ok
	}
	conn := hub.NewConn(allow)
	defer s.hub.Remove(conn)

	go func() { // lecture des abonnements
		defer cancel()
		for {
			_, data, err := c.Read(ctx)
			if err != nil {
				return
			}
			var m clientMsg
			if json.Unmarshal(data, &m) != nil {
				continue
			}
			switch {
			case m.T == "sub" && m.Topic == "fleet":
				var extra [][]byte
				if s.tasks != nil {
					for _, ti := range s.tasks.Active() {
						if allow(ti.ServerID) {
							extra = append(extra, hub.Encode(map[string]any{"t": "task", "d": ti}))
						}
					}
				}
				s.mgr.SubscribeFleet(conn, extra...)
			case m.T == "sub" && m.Topic == "stats":
				s.mgr.SubscribeStats(conn)
			case m.T == "sub" && strings.HasPrefix(m.Topic, "srv:") && strings.HasSuffix(m.Topic, ":logs"):
				id := strings.TrimSuffix(strings.TrimPrefix(m.Topic, "srv:"), ":logs")
				if allow(id) {
					s.mgr.SubscribeLogs(conn, id, m.Epoch, m.After)
				}
			case m.T == "unsub":
				s.hub.Unsubscribe(conn, m.Topic)
			}
		}
	}()

	ping := time.NewTicker(30 * time.Second)
	defer ping.Stop()
	recheck := time.NewTicker(time.Minute)
	defer recheck.Stop()
	for {
		select {
		case <-ctx.Done():
			c.Close(websocket.StatusNormalClosure, "")
			return
		case <-conn.Done:
			c.Close(websocket.StatusPolicyViolation, "client trop lent")
			return
		case b := <-conn.Send:
			wctx, wcancel := context.WithTimeout(ctx, 10*time.Second)
			err := c.Write(wctx, websocket.MessageText, b)
			wcancel()
			if err != nil {
				return
			}
		case <-ping.C:
			pctx, pcancel := context.WithTimeout(ctx, 10*time.Second)
			err := c.Ping(pctx)
			pcancel()
			if err != nil {
				return
			}
		case <-recheck.C: // session révoquée ou expirée : la connexion se ferme
			if p, err := s.sessionFromRequest(r); err != nil || p == nil {
				c.Close(4001, "session expirée")
				return
			}
		}
	}
}
