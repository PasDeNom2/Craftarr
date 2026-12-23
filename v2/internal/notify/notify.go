// Package notify envoie les événements de l'instance à des webhooks (Discord ou JSON générique).
// L'envoi est asynchrone : une file bornée, trois tentatives au plus, le délai Retry-After respecté.
// Les URL sont chiffrées en base (elles contiennent souvent un jeton) et jamais renvoyées par l'API.
package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/craftarr/craftarr/v2/internal/events"
	"github.com/craftarr/craftarr/v2/internal/i18n"
	"github.com/craftarr/craftarr/v2/internal/secret"
	"github.com/craftarr/craftarr/v2/internal/store"
)

type Service struct {
	st     *store.Store
	box    *secret.Box
	log    *slog.Logger
	client *http.Client
	queue  chan events.Event
	// Blocked : hôtes refusés comme destination (le proxy du socket Docker, par exemple).
	Blocked []string
	// Backoff : attentes entre deux tentatives (remplacées dans les tests).
	Backoff []time.Duration
}

func New(st *store.Store, key []byte, log *slog.Logger) *Service {
	return &Service{
		st: st, box: secret.NewBox(key), log: log, queue: make(chan events.Event, 256),
		client: &http.Client{
			Timeout: 10 * time.Second,
			// pas de redirection : la destination est celle que l'administrateur a saisie, rien d'autre
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		Backoff: []time.Duration{2 * time.Second, 8 * time.Second},
	}
}

// Sink met l'événement en file sans jamais bloquer (événement perdu si la file est pleine).
func (s *Service) Sink(e events.Event) {
	select {
	case s.queue <- e:
	default:
		s.log.Warn("notifications : file pleine, événement ignoré", "événement", e.Kind)
	}
}

func (s *Service) Run(ctx context.Context) {
	sem := make(chan struct{}, 4)
	for {
		select {
		case <-ctx.Done():
			return
		case e := <-s.queue:
			hooks, err := s.st.Webhooks(ctx)
			if err != nil {
				s.log.Warn("notifications", "err", err)
				continue
			}
			for _, h := range hooks {
				if !Matches(h, e) {
					continue
				}
				sem <- struct{}{}
				go func(h store.Webhook) {
					defer func() { <-sem }()
					s.deliver(ctx, h, e)
				}(h)
			}
		}
	}
}

// Matches : webhook actif, abonné à cet événement et à ce serveur (ou événement de toute l'instance).
func Matches(h store.Webhook, e events.Event) bool {
	return h.Enabled && slices.Contains(h.Events, string(e.Kind)) && (len(h.Servers) == 0 || e.Server == "" || slices.Contains(h.Servers, e.Server))
}

// ---- URL ----

// CheckURL vérifie une URL de webhook et renvoie l'hôte affiché.
func (s *Service) CheckURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	u, err := url.Parse(raw)
	if err != nil || len(raw) > 2048 || (u.Scheme != "https" && u.Scheme != "http") || u.Hostname() == "" {
		return "", errors.New("URL invalide : http:// ou https:// attendu")
	}
	if u.User != nil {
		return "", errors.New("URL invalide : identifiants dans l'URL non acceptés")
	}
	for _, b := range s.Blocked {
		if b != "" && strings.EqualFold(u.Hostname(), b) {
			return "", errors.New("cette destination est interne à Craftarr")
		}
	}
	return u.Host, nil
}

func (s *Service) Seal(id, raw string) (nonce, ct []byte) {
	return s.box.Seal("webhook", id, []byte(strings.TrimSpace(raw)))
}

func (s *Service) url(ctx context.Context, id string) (string, error) {
	n, ct, err := s.st.Secret(ctx, "webhook", id)
	if err != nil {
		return "", err
	}
	b, err := s.box.Open("webhook", id, n, ct)
	return string(b), err
}

// ---- envoi ----

// Payload : corps envoyé pour un événement.
func Payload(kind string, e events.Event) []byte {
	at := time.UnixMilli(e.At).UTC().Format(time.RFC3339)
	if kind == "discord" {
		color := 0x8B8D98
		switch {
		case e.Bad:
			color = 0xE5484D
		case e.Kind == events.ServerStarted || e.Kind == events.BackupDone || e.Kind == events.AutomationDone:
			color = 0x30A46C
		case e.Kind == events.PlayerJoin || e.Kind == events.PlayerLeave:
			color = 0x3E63DD
		}
		embed := map[string]any{"description": i18n.T(e.Text), "color": color, "timestamp": at}
		if e.ServerName != "" {
			embed["footer"] = map[string]any{"text": e.ServerName}
		}
		b, _ := json.Marshal(map[string]any{"username": "Craftarr", "embeds": []any{embed}, "allowed_mentions": map[string]any{"parse": []string{}}})
		return b
	}
	b, _ := json.Marshal(map[string]any{
		"event": e.Kind, "text": i18n.T(e.Text), "at": at, "error": e.Bad,
		"server": map[string]any{"id": e.Server, "name": e.ServerName},
	})
	return b
}

// deliver envoie avec reprises, puis note le résultat sur le webhook.
func (s *Service) deliver(ctx context.Context, h store.Webhook, e events.Event) error {
	err := s.send(ctx, h, e)
	detail := "envoyé"
	if err != nil {
		detail = err.Error()
		s.log.Warn("notification non remise", "webhook", h.Name, "err", err)
	}
	s.st.SetWebhookResult(context.WithoutCancel(ctx), h.ID, time.Now().UnixMilli(), err == nil, detail)
	return err
}

func (s *Service) send(ctx context.Context, h store.Webhook, e events.Event) error {
	raw, err := s.url(ctx, h.ID)
	if err != nil {
		return errors.New("URL illisible : enregistrez-la à nouveau")
	}
	if _, err := s.CheckURL(raw); err != nil {
		return err
	}
	body := Payload(h.Kind, e)
	var last error
	for try := 0; ; try++ {
		wait, err := s.post(ctx, raw, body)
		if err == nil {
			return nil
		}
		last = err
		if try >= len(s.Backoff) || wait < 0 {
			return last
		}
		if wait == 0 {
			wait = s.Backoff[try]
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(wait):
		}
	}
}

// post : wait < 0 = échec définitif ; wait > 0 = délai demandé par le destinataire.
func (s *Service) post(ctx context.Context, raw string, body []byte) (time.Duration, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, raw, bytes.NewReader(body))
	if err != nil {
		return -1, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "Craftarr")
	res, err := s.client.Do(req)
	if err != nil {
		if ue := (*url.Error)(nil); errors.As(err, &ue) {
			err = ue.Err // pas d'URL (et donc de jeton) dans le message
		}
		return 0, fmt.Errorf("destinataire injoignable : %v", err)
	}
	defer res.Body.Close()
	io.Copy(io.Discard, io.LimitReader(res.Body, 64<<10))
	switch {
	case res.StatusCode >= 200 && res.StatusCode < 300:
		return 0, nil
	case res.StatusCode == http.StatusTooManyRequests:
		d := 5 * time.Second
		if sec, err := strconv.ParseFloat(res.Header.Get("Retry-After"), 64); err == nil && sec > 0 {
			d = min(time.Duration(sec*float64(time.Second)), 30*time.Second)
		}
		return d, errors.New("trop de messages (429)")
	case res.StatusCode >= 500:
		return 0, fmt.Errorf("erreur du destinataire (%d)", res.StatusCode)
	case res.StatusCode >= 300 && res.StatusCode < 400:
		return -1, fmt.Errorf("redirection refusée (%d)", res.StatusCode)
	}
	return -1, fmt.Errorf("refusé par le destinataire (%d)", res.StatusCode)
}

// Test envoie un message d'essai tout de suite et renvoie le résultat.
func (s *Service) Test(ctx context.Context, h store.Webhook, by string) error {
	once := *s
	once.Backoff = nil // une seule tentative : la réponse est attendue par l'interface
	return once.deliver(ctx, h, events.Event{Kind: "test", Text: "Message d'essai envoyé par " + by + " depuis Craftarr.", At: time.Now().UnixMilli()})
}
