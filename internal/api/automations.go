package api

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/danielgtaylor/huma/v2"

	"github.com/craftarr/craftarr/v2/internal/auth"
	"github.com/craftarr/craftarr/v2/internal/automation"
	"github.com/craftarr/craftarr/v2/internal/events"
	"github.com/craftarr/craftarr/v2/internal/store"
)

const tagAuto = "Automatisations et notifications"

// ---- automatisations ----

// AutomationStep : une étape d'une suite (action = steps).
type AutomationStep struct {
	Type    string `json:"type" enum:"say,wait,command,power,backup"`
	Message string `json:"message,omitempty" maxLength:"200" doc:"say : annonce aux joueurs"`
	Seconds int    `json:"seconds,omitempty" minimum:"0" maximum:"3600" doc:"wait : durée en secondes"`
	Command string `json:"command,omitempty" maxLength:"200" doc:"command : commande de console, sans « / »"`
	Action  string `json:"action,omitempty" enum:"start,stop,restart," doc:"power"`
}

type AutomationDTO struct {
	ID           string           `json:"id"`
	Name         string           `json:"name"`
	Action       string           `json:"action" enum:"restart,stop,start,backup,command,steps"`
	Command      string           `json:"command"`
	Steps        []AutomationStep `json:"steps"`
	Trigger      string           `json:"trigger" enum:"daily,interval,empty,cron,event"`
	At           string           `json:"at" doc:"HH:MM (daily), fuseau de l'instance"`
	Days         int              `json:"days" doc:"Jours (daily) : lundi = 1, mardi = 2, … dimanche = 64"`
	EveryMinutes int              `json:"everyMinutes" doc:"Période (interval) ou durée sans joueur (empty)"`
	Cron         string           `json:"cron" doc:"Expression cron à 5 champs (cron), fuseau de l'instance"`
	Event        string           `json:"event" doc:"Événement déclencheur (event)"`
	Players      string           `json:"players" enum:"any,online,empty" doc:"Condition sur les joueurs au moment d'exécuter"`
	WarnMinutes  int              `json:"warnMinutes" doc:"Préavis aux joueurs avant un redémarrage ou un arrêt"`
	Enabled      bool             `json:"enabled"`
	Running      bool             `json:"running"`
	NextAt       int64            `json:"nextAt,omitempty"`
	LastRunAt    int64            `json:"lastRunAt,omitempty"`
	LastOK       bool             `json:"lastOk"`
	LastDetail   string           `json:"lastDetail"`
}

type AutomationBody struct {
	Name         string           `json:"name" minLength:"1" maxLength:"48"`
	Action       string           `json:"action" enum:"restart,stop,start,backup,command,steps"`
	Command      string           `json:"command,omitempty" maxLength:"200"`
	Steps        []AutomationStep `json:"steps,omitempty" maxItems:"20"`
	Trigger      string           `json:"trigger" enum:"daily,interval,empty,cron,event"`
	At           string           `json:"at,omitempty" maxLength:"5"`
	Days         int              `json:"days,omitempty" minimum:"0" maximum:"127"`
	EveryMinutes int              `json:"everyMinutes,omitempty" minimum:"0" maximum:"10080"`
	Cron         string           `json:"cron,omitempty" maxLength:"100"`
	Event        string           `json:"event,omitempty" maxLength:"32"`
	Players      string           `json:"players,omitempty" enum:"any,online,empty,"`
	WarnMinutes  int              `json:"warnMinutes,omitempty" minimum:"0" maximum:"30"`
	Enabled      bool             `json:"enabled"`
}

type AutomationRunDTO struct {
	At         int64  `json:"at"`
	DurationMS int64  `json:"durationMs"`
	Status     string `json:"status" enum:"ok,failed,skipped"`
	Reason     string `json:"reason"`
	Detail     string `json:"detail"`
}

type AutoPath struct {
	ServerID
	Auto string `path:"auto" minLength:"32" maxLength:"32" pattern:"^[0-9a-f]+$"`
}

// autoPerm : droits requis pour créer, modifier, supprimer ou lancer une automatisation
// (pour une suite : l'union des droits de ses étapes ; une annonce demande la console).
func autoPerm(a store.Automation) auth.Perm {
	one := func(action string) auth.Perm {
		switch action {
		case "backup":
			return auth.PermBackup
		case "command", "say":
			return auth.PermConsole
		case "wait":
			return auth.PermView
		}
		return auth.PermControl
	}
	if a.Action != "steps" {
		return one(a.Action)
	}
	var p auth.Perm
	for _, st := range a.Steps {
		if st.Type == "power" {
			p |= auth.PermControl
		} else {
			p |= one(st.Type)
		}
	}
	return p
}

func (s *Server) autoDTO(a store.Automation) AutomationDTO {
	d := AutomationDTO{ID: a.ID, Name: a.Name, Action: a.Action, Command: a.Command, Steps: []AutomationStep{}, Trigger: a.Trigger, At: a.At,
		Days: a.Days, EveryMinutes: a.EveryMinutes, Cron: a.Cron, Event: a.Event, Players: a.Players, WarnMinutes: a.WarnMinutes,
		Enabled: a.Enabled, Running: s.autos.Running(a.ID), LastRunAt: a.LastRunAt, LastOK: a.LastOK, LastDetail: a.LastDetail}
	for _, st := range a.Steps {
		d.Steps = append(d.Steps, AutomationStep(st))
	}
	if n := s.autos.NextRun(a); !n.IsZero() {
		d.NextAt = n.UnixMilli()
	}
	return d
}

func (s *Server) autoAccess(ctx context.Context, id string, need auth.Perm) (*store.Server, error) {
	if s.autos == nil {
		return nil, huma.Error503ServiceUnavailable("Automatisations indisponibles.")
	}
	return s.access(ctx, id, need)
}

func autoErr(err error) error {
	switch {
	case errors.Is(err, store.ErrNotFound):
		return huma.Error404NotFound("Automatisation introuvable.")
	case errors.Is(err, store.ErrConflict):
		return huma.Error409Conflict("Trop d'automatisations sur ce serveur.")
	}
	return err
}

func (b AutomationBody) model() store.Automation {
	a := store.Automation{Name: b.Name, Action: b.Action, Command: b.Command, Trigger: b.Trigger, At: b.At, Days: b.Days,
		EveryMinutes: b.EveryMinutes, Cron: b.Cron, Event: b.Event, Players: b.Players, WarnMinutes: b.WarnMinutes, Enabled: b.Enabled}
	for _, st := range b.Steps {
		a.Steps = append(a.Steps, store.Step(st))
	}
	return a
}

func (s *Server) registerAutomations() {
	huma.Register(s.API, huma.Operation{
		OperationID: "listAutomations", Method: http.MethodGet, Path: "/api/servers/{id}/automations", Tags: []string{tagAuto},
		Summary: "Automatisations d'un serveur",
	}, func(ctx context.Context, in *ServerID) (*struct {
		Body struct {
			Automations []AutomationDTO `json:"automations"`
			TimeZone    string          `json:"timeZone" doc:"Fuseau horaire des heures fixes"`
			Events      []EventInfo     `json:"events" doc:"Événements qui peuvent déclencher une automatisation"`
		}
	}, error) {
		sv, err := s.autoAccess(ctx, in.ID, auth.PermView)
		if err != nil {
			return nil, err
		}
		as, err := s.store.Automations(ctx, sv.ID)
		if err != nil {
			return nil, err
		}
		out := &struct {
			Body struct {
				Automations []AutomationDTO `json:"automations"`
				TimeZone    string          `json:"timeZone" doc:"Fuseau horaire des heures fixes"`
				Events      []EventInfo     `json:"events" doc:"Événements qui peuvent déclencher une automatisation"`
			}
		}{}
		out.Body.Automations, out.Body.TimeZone, out.Body.Events = []AutomationDTO{}, s.autos.Location().String(), []EventInfo{}
		for _, k := range automation.TriggerEvents {
			for _, c := range events.Catalog {
				if c.Kind == k {
					out.Body.Events = append(out.Body.Events, EventInfo{Kind: string(k), Label: c.Label})
				}
			}
		}
		for _, a := range as {
			out.Body.Automations = append(out.Body.Automations, s.autoDTO(a))
		}
		return out, nil
	})

	huma.Register(s.API, huma.Operation{
		OperationID: "createAutomation", Method: http.MethodPost, Path: "/api/servers/{id}/automations", Tags: []string{tagAuto},
		Summary: "Créer une automatisation", DefaultStatus: http.StatusCreated,
	}, func(ctx context.Context, in *struct {
		ServerID
		Body AutomationBody
	}) (*struct{ Body AutomationDTO }, error) {
		a := in.Body.model()
		if err := automation.Validate(&a); err != nil {
			return nil, huma.Error422UnprocessableEntity(capitalize(err.Error()) + ".")
		}
		sv, err := s.autoAccess(ctx, in.ID, autoPerm(a))
		if err != nil {
			return nil, err
		}
		a.ServerID, a.CreatedBy = sv.ID, principal(ctx).User.ID
		if err := s.store.CreateAutomation(ctx, &a); err != nil {
			return nil, autoErr(err)
		}
		s.audit(ctx, "automation.create", sv.Slug+" ("+a.Name+")")
		return &struct{ Body AutomationDTO }{Body: s.autoDTO(a)}, nil
	})

	huma.Register(s.API, huma.Operation{
		OperationID: "updateAutomation", Method: http.MethodPut, Path: "/api/servers/{id}/automations/{auto}", Tags: []string{tagAuto},
		Summary: "Modifier une automatisation",
	}, func(ctx context.Context, in *struct {
		AutoPath
		Body AutomationBody
	}) (*struct{ Body AutomationDTO }, error) {
		a := in.Body.model()
		if err := automation.Validate(&a); err != nil {
			return nil, huma.Error422UnprocessableEntity(capitalize(err.Error()) + ".")
		}
		sv, err := s.autoAccess(ctx, in.ID, autoPerm(a))
		if err != nil {
			return nil, err
		}
		old, err := s.store.Automation(ctx, sv.ID, in.Auto)
		if err != nil {
			return nil, autoErr(err)
		}
		if _, err := s.access(ctx, sv.ID, autoPerm(*old)); err != nil {
			return nil, err
		}
		a.ID, a.ServerID, a.CreatedAt, a.LastRunAt, a.LastOK, a.LastDetail = old.ID, sv.ID, old.CreatedAt, old.LastRunAt, old.LastOK, old.LastDetail
		if err := s.store.UpdateAutomation(ctx, &a); err != nil {
			return nil, autoErr(err)
		}
		s.audit(ctx, "automation.update", sv.Slug+" ("+a.Name+")")
		return &struct{ Body AutomationDTO }{Body: s.autoDTO(a)}, nil
	})

	huma.Register(s.API, huma.Operation{
		OperationID: "deleteAutomation", Method: http.MethodDelete, Path: "/api/servers/{id}/automations/{auto}", Tags: []string{tagAuto},
		Summary: "Supprimer une automatisation", DefaultStatus: http.StatusNoContent,
	}, func(ctx context.Context, in *AutoPath) (*struct{}, error) {
		sv, err := s.autoAccess(ctx, in.ID, auth.PermView)
		if err != nil {
			return nil, err
		}
		a, err := s.store.Automation(ctx, sv.ID, in.Auto)
		if err != nil {
			return nil, autoErr(err)
		}
		if _, err := s.access(ctx, sv.ID, autoPerm(*a)); err != nil {
			return nil, err
		}
		if err := s.store.DeleteAutomation(ctx, sv.ID, a.ID); err != nil {
			return nil, autoErr(err)
		}
		s.audit(ctx, "automation.delete", sv.Slug+" ("+a.Name+")")
		return nil, nil
	})

	huma.Register(s.API, huma.Operation{
		OperationID: "runAutomation", Method: http.MethodPost, Path: "/api/servers/{id}/automations/{auto}/run", Tags: []string{tagAuto},
		Summary: "Exécuter maintenant", Description: "Sans préavis aux joueurs. Le résultat apparaît dans lastDetail.", DefaultStatus: http.StatusAccepted,
	}, func(ctx context.Context, in *AutoPath) (*struct{}, error) {
		sv, err := s.autoAccess(ctx, in.ID, auth.PermView)
		if err != nil {
			return nil, err
		}
		a, err := s.store.Automation(ctx, sv.ID, in.Auto)
		if err != nil {
			return nil, autoErr(err)
		}
		if _, err := s.access(ctx, sv.ID, autoPerm(*a)); err != nil {
			return nil, err
		}
		if err := s.autos.RunNow(context.WithoutCancel(ctx), *a); err != nil {
			return nil, huma.Error409Conflict(capitalize(err.Error()) + ".")
		}
		return nil, nil
	})

	huma.Register(s.API, huma.Operation{
		OperationID: "automationRuns", Method: http.MethodGet, Path: "/api/servers/{id}/automations/{auto}/runs", Tags: []string{tagAuto},
		Summary: "Historique des exécutions", Description: "Les 50 dernières, la plus récente d'abord (passages ignorés compris).",
	}, func(ctx context.Context, in *AutoPath) (*struct {
		Body struct {
			Runs []AutomationRunDTO `json:"runs"`
		}
	}, error) {
		sv, err := s.autoAccess(ctx, in.ID, auth.PermView)
		if err != nil {
			return nil, err
		}
		a, err := s.store.Automation(ctx, sv.ID, in.Auto)
		if err != nil {
			return nil, autoErr(err)
		}
		runs, err := s.store.AutomationRuns(ctx, a.ID)
		if err != nil {
			return nil, err
		}
		out := &struct {
			Body struct {
				Runs []AutomationRunDTO `json:"runs"`
			}
		}{}
		out.Body.Runs = []AutomationRunDTO{}
		for _, r := range runs {
			out.Body.Runs = append(out.Body.Runs, AutomationRunDTO(r))
		}
		return out, nil
	})
}

// ---- notifications ----

type WebhookDTO struct {
	ID         string   `json:"id"`
	Name       string   `json:"name"`
	Kind       string   `json:"kind" enum:"discord,json"`
	Host       string   `json:"host" doc:"Hôte de destination ; l'URL complète n'est jamais renvoyée"`
	Events     []string `json:"events"`
	Servers    []string `json:"servers" doc:"Serveurs suivis ; vide = tous"`
	Enabled    bool     `json:"enabled"`
	LastAt     int64    `json:"lastAt,omitempty"`
	LastOK     bool     `json:"lastOk"`
	LastDetail string   `json:"lastDetail"`
}

type EventInfo struct {
	Kind  string `json:"kind"`
	Label string `json:"label"`
}

func hookDTO(h store.Webhook) WebhookDTO {
	return WebhookDTO{ID: h.ID, Name: h.Name, Kind: h.Kind, Host: h.Host, Events: h.Events, Servers: h.Servers, Enabled: h.Enabled,
		LastAt: h.LastAt, LastOK: h.LastOK, LastDetail: h.LastDetail}
}

type HookPath struct {
	Hook string `path:"hook" minLength:"32" maxLength:"32" pattern:"^[0-9a-f]+$"`
}

type hookBody struct {
	Name    *string  `json:"name,omitempty" maxLength:"48"`
	Kind    *string  `json:"kind,omitempty" enum:"discord,json"`
	URL     *string  `json:"url,omitempty" maxLength:"2048" doc:"Laisser vide pour garder l'URL enregistrée"`
	Events  []string `json:"events,omitempty" maxItems:"16"`
	Servers []string `json:"servers,omitempty" maxItems:"200"`
	Enabled *bool    `json:"enabled,omitempty"`
}

func (s *Server) notifyAccess(ctx context.Context) error {
	if s.notify == nil {
		return huma.Error503ServiceUnavailable("Notifications indisponibles.")
	}
	return requireAdmin(ctx)
}

func (s *Server) registerNotifications() {
	huma.Register(s.API, huma.Operation{
		OperationID: "listWebhooks", Method: http.MethodGet, Path: "/api/notifications", Tags: []string{tagAuto},
		Summary: "Webhooks de notification", Metadata: sessionOnly,
	}, func(ctx context.Context, _ *struct{}) (*struct {
		Body struct {
			Webhooks []WebhookDTO `json:"webhooks"`
			Events   []EventInfo  `json:"events"`
		}
	}, error) {
		if err := s.notifyAccess(ctx); err != nil {
			return nil, err
		}
		hs, err := s.store.Webhooks(ctx)
		if err != nil {
			return nil, err
		}
		out := &struct {
			Body struct {
				Webhooks []WebhookDTO `json:"webhooks"`
				Events   []EventInfo  `json:"events"`
			}
		}{}
		out.Body.Webhooks, out.Body.Events = []WebhookDTO{}, []EventInfo{}
		for _, h := range hs {
			out.Body.Webhooks = append(out.Body.Webhooks, hookDTO(h))
		}
		for _, c := range events.Catalog {
			out.Body.Events = append(out.Body.Events, EventInfo{Kind: string(c.Kind), Label: c.Label})
		}
		return out, nil
	})

	save := func(ctx context.Context, id string, b hookBody) (*struct{ Body WebhookDTO }, error) {
		if err := s.notifyAccess(ctx); err != nil {
			return nil, err
		}
		h := &store.Webhook{Kind: "discord", Enabled: true, Events: []string{string(events.ServerCrashed), string(events.BackupFailed), string(events.AutomationFailed)}, Servers: []string{}}
		if id != "" {
			old, err := s.store.Webhook(ctx, id)
			if errors.Is(err, store.ErrNotFound) {
				return nil, huma.Error404NotFound("Webhook introuvable.")
			} else if err != nil {
				return nil, err
			}
			h = old
		}
		if b.Name != nil {
			h.Name = strings.TrimSpace(*b.Name)
		}
		if h.Name == "" {
			return nil, huma.Error422UnprocessableEntity("Le nom est obligatoire.")
		}
		if b.Kind != nil {
			h.Kind = *b.Kind
		}
		if b.Events != nil {
			for _, e := range b.Events {
				if !events.Known(e) {
					return nil, huma.Error422UnprocessableEntity("Événement inconnu : " + e + ".")
				}
			}
			h.Events = slices.Compact(slices.Sorted(slices.Values(b.Events)))
		}
		if b.Servers != nil {
			h.Servers = b.Servers
		}
		if b.Enabled != nil {
			h.Enabled = *b.Enabled
		}
		raw := ""
		if b.URL != nil {
			raw = strings.TrimSpace(*b.URL)
		}
		if raw == "" && id == "" {
			return nil, huma.Error422UnprocessableEntity("L'URL est obligatoire.")
		}
		var nonce, ct []byte
		if raw != "" {
			host, err := s.notify.CheckURL(raw)
			if err != nil {
				return nil, huma.Error422UnprocessableEntity(capitalize(err.Error()) + ".")
			}
			h.Host = host
			if h.ID == "" {
				h.ID = store.NewID()
			}
			nonce, ct = s.notify.Seal(h.ID, raw)
		}
		isNew := id == ""
		if isNew {
			// l'id sert de donnée associée au chiffrement : il est fixé avant l'insertion
			if err := s.store.InsertWebhook(ctx, h, nonce, ct); errors.Is(err, store.ErrConflict) {
				return nil, huma.Error409Conflict("Trop de webhooks.")
			} else if err != nil {
				return nil, err
			}
			s.audit(ctx, "webhook.create", h.Name+" ("+h.Host+")")
		} else {
			if err := s.store.SaveWebhook(ctx, h, nonce, ct); err != nil {
				return nil, err
			}
			s.audit(ctx, "webhook.update", h.Name)
		}
		return &struct{ Body WebhookDTO }{Body: hookDTO(*h)}, nil
	}

	huma.Register(s.API, huma.Operation{
		OperationID: "createWebhook", Method: http.MethodPost, Path: "/api/notifications", Tags: []string{tagAuto},
		Summary: "Ajouter un webhook", Metadata: sessionOnly, DefaultStatus: http.StatusCreated,
	}, func(ctx context.Context, in *struct{ Body hookBody }) (*struct{ Body WebhookDTO }, error) {
		return save(ctx, "", in.Body)
	})

	huma.Register(s.API, huma.Operation{
		OperationID: "updateWebhook", Method: http.MethodPatch, Path: "/api/notifications/{hook}", Tags: []string{tagAuto},
		Summary: "Modifier un webhook", Metadata: sessionOnly,
	}, func(ctx context.Context, in *struct {
		HookPath
		Body hookBody
	}) (*struct{ Body WebhookDTO }, error) {
		return save(ctx, in.Hook, in.Body)
	})

	huma.Register(s.API, huma.Operation{
		OperationID: "deleteWebhook", Method: http.MethodDelete, Path: "/api/notifications/{hook}", Tags: []string{tagAuto},
		Summary: "Supprimer un webhook", Metadata: sessionOnly, DefaultStatus: http.StatusNoContent,
	}, func(ctx context.Context, in *HookPath) (*struct{}, error) {
		if err := s.notifyAccess(ctx); err != nil {
			return nil, err
		}
		h, err := s.store.Webhook(ctx, in.Hook)
		if errors.Is(err, store.ErrNotFound) {
			return nil, huma.Error404NotFound("Webhook introuvable.")
		} else if err != nil {
			return nil, err
		}
		if err := s.store.DeleteWebhook(ctx, h.ID); err != nil {
			return nil, err
		}
		s.audit(ctx, "webhook.delete", h.Name)
		return nil, nil
	})

	huma.Register(s.API, huma.Operation{
		OperationID: "testWebhook", Method: http.MethodPost, Path: "/api/notifications/{hook}/test", Tags: []string{tagAuto},
		Summary: "Envoyer un message d'essai", Metadata: sessionOnly, Errors: []int{http.StatusBadGateway},
	}, func(ctx context.Context, in *HookPath) (*struct{ Body WebhookDTO }, error) {
		if err := s.notifyAccess(ctx); err != nil {
			return nil, err
		}
		h, err := s.store.Webhook(ctx, in.Hook)
		if errors.Is(err, store.ErrNotFound) {
			return nil, huma.Error404NotFound("Webhook introuvable.")
		} else if err != nil {
			return nil, err
		}
		if err := s.notify.Test(ctx, *h, principal(ctx).User.Username); err != nil {
			return nil, huma.Error502BadGateway("Échec de l'envoi : " + err.Error())
		}
		h, _ = s.store.Webhook(ctx, in.Hook)
		return &struct{ Body WebhookDTO }{Body: hookDTO(*h)}, nil
	})
}
