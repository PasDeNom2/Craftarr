package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
)

// ---- automatisations ----

// Step : une étape d'une suite (say, wait, command, power, backup).
type Step struct {
	Type    string `json:"type"`
	Message string `json:"message,omitempty"` // say
	Seconds int    `json:"seconds,omitempty"` // wait
	Command string `json:"command,omitempty"` // command
	Action  string `json:"action,omitempty"`  // power : start, stop, restart
}

type Automation struct {
	ID           string
	ServerID     string
	Name         string
	Action       string // restart, stop, start, backup, command, steps
	Command      string
	Steps        []Step // action = steps
	Trigger      string // daily, interval, empty, cron, event
	At           string // HH:MM
	Days         int    // lundi = bit 0
	EveryMinutes int
	Cron         string
	Event        string
	Players      string // any, online, empty : condition vérifiée au moment d'exécuter
	WarnMinutes  int
	Enabled      bool
	CreatedBy    string
	CreatedAt    int64
	UpdatedAt    int64
	LastRunAt    int64
	LastOK       bool
	LastDetail   string
}

const autoCols = `a.id, a.server_id, a.name, a.action, a.command, a.steps, a.trigger, a.at, a.days, a.every_minutes, a.cron, a.event, a.players, a.warn_minutes,
	a.enabled, coalesce(a.created_by, ''), a.created_at, a.updated_at, coalesce(a.last_run_at, 0), coalesce(a.last_ok, 0), a.last_detail`

func scanAuto(row interface{ Scan(...any) error }) (*Automation, error) {
	var a Automation
	var en, ok int64
	var steps string
	err := row.Scan(&a.ID, &a.ServerID, &a.Name, &a.Action, &a.Command, &steps, &a.Trigger, &a.At, &a.Days, &a.EveryMinutes, &a.Cron, &a.Event,
		&a.Players, &a.WarnMinutes, &en, &a.CreatedBy, &a.CreatedAt, &a.UpdatedAt, &a.LastRunAt, &ok, &a.LastDetail)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	a.Enabled, a.LastOK = en != 0, ok != 0
	a.Steps = []Step{}
	json.Unmarshal([]byte(steps), &a.Steps)
	return &a, err
}

func (s *Store) autos(ctx context.Context, where string, args ...any) ([]Automation, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT `+autoCols+` FROM automations a
		JOIN servers sv ON sv.id = a.server_id AND sv.deleted_at IS NULL `+where+` ORDER BY a.created_at`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Automation{}
	for rows.Next() {
		a, err := scanAuto(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *a)
	}
	return out, rows.Err()
}

// Automations : celles d'un serveur ; AllAutomations : toutes celles des serveurs existants.
func (s *Store) Automations(ctx context.Context, serverID string) ([]Automation, error) {
	return s.autos(ctx, `WHERE a.server_id = ?`, serverID)
}

func (s *Store) AllAutomations(ctx context.Context) ([]Automation, error) { return s.autos(ctx, ``) }

func (s *Store) Automation(ctx context.Context, serverID, id string) (*Automation, error) {
	return scanAuto(s.DB.QueryRowContext(ctx, `SELECT `+autoCols+` FROM automations a WHERE a.server_id = ? AND a.id = ?`, serverID, id))
}

// MaxAutomations : automatisations par serveur.
const MaxAutomations = 20

func (s *Store) CreateAutomation(ctx context.Context, a *Automation) error {
	return s.Tx(ctx, func(tx *sql.Tx) error {
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM automations WHERE server_id = ?`, a.ServerID).Scan(&n); err != nil {
			return err
		}
		if n >= MaxAutomations {
			return ErrConflict
		}
		a.ID, a.CreatedAt = NewID(), Now()
		a.UpdatedAt = a.CreatedAt
		_, err := tx.ExecContext(ctx, `INSERT INTO automations (id, server_id, name, action, command, steps, trigger, at, days, every_minutes,
			cron, event, players, warn_minutes, enabled, created_by, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			a.ID, a.ServerID, a.Name, a.Action, a.Command, stepsJSON(a.Steps), a.Trigger, a.At, a.Days, a.EveryMinutes, a.Cron, a.Event,
			players(a.Players), a.WarnMinutes, boolInt(a.Enabled), nullStr(a.CreatedBy), a.CreatedAt, a.UpdatedAt)
		return err
	})
}

// UpdateAutomation remplace la définition (le planning repart de maintenant).
func (s *Store) UpdateAutomation(ctx context.Context, a *Automation) error {
	a.UpdatedAt = Now()
	res, err := s.DB.ExecContext(ctx, `UPDATE automations SET name = ?, action = ?, command = ?, steps = ?, trigger = ?, at = ?, days = ?,
		every_minutes = ?, cron = ?, event = ?, players = ?, warn_minutes = ?, enabled = ?, updated_at = ? WHERE id = ? AND server_id = ?`,
		a.Name, a.Action, a.Command, stepsJSON(a.Steps), a.Trigger, a.At, a.Days, a.EveryMinutes, a.Cron, a.Event, players(a.Players),
		a.WarnMinutes, boolInt(a.Enabled), a.UpdatedAt, a.ID, a.ServerID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) DeleteAutomation(ctx context.Context, serverID, id string) error {
	res, err := s.DB.ExecContext(ctx, `DELETE FROM automations WHERE id = ? AND server_id = ?`, id, serverID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) SetAutomationRun(ctx context.Context, id string, at int64, ok bool, detail string) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE automations SET last_run_at = ?, last_ok = ?, last_detail = ? WHERE id = ?`,
		at, boolInt(ok), truncate(detail, 500), id)
	return err
}

func stepsJSON(s []Step) string {
	if len(s) == 0 {
		return "[]"
	}
	b, _ := json.Marshal(s)
	return string(b)
}

func players(p string) string {
	if p == "" {
		return "any"
	}
	return p
}

// AutomationRun : une exécution (ou un passage ignoré) dans l'historique.
type AutomationRun struct {
	At         int64
	DurationMS int64
	Status     string // ok, failed, skipped
	Reason     string
	Detail     string
}

// MaxRuns : exécutions gardées par automatisation.
const MaxRuns = 50

func (s *Store) AddAutomationRun(ctx context.Context, autoID string, r AutomationRun) error {
	return s.Tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `INSERT INTO automation_runs (automation_id, at, duration_ms, status, reason, detail) VALUES (?, ?, ?, ?, ?, ?)`,
			autoID, r.At, r.DurationMS, r.Status, truncate(r.Reason, 100), truncate(r.Detail, 2000)); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `DELETE FROM automation_runs WHERE automation_id = ? AND id NOT IN
			(SELECT id FROM automation_runs WHERE automation_id = ? ORDER BY at DESC, id DESC LIMIT ?)`, autoID, autoID, MaxRuns)
		return err
	})
}

func (s *Store) AutomationRuns(ctx context.Context, autoID string) ([]AutomationRun, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT at, duration_ms, status, reason, detail FROM automation_runs
		WHERE automation_id = ? ORDER BY at DESC, id DESC`, autoID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AutomationRun{}
	for rows.Next() {
		var r AutomationRun
		if err := rows.Scan(&r.At, &r.DurationMS, &r.Status, &r.Reason, &r.Detail); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// ---- webhooks ----

type Webhook struct {
	ID         string
	Name       string
	Kind       string // discord, json
	Host       string
	Events     []string
	Servers    []string // vide = tous
	Enabled    bool
	CreatedAt  int64
	LastAt     int64
	LastOK     bool
	LastDetail string
}

const hookCols = `id, name, kind, host, events, servers, enabled, created_at, coalesce(last_at, 0), coalesce(last_ok, 0), last_detail`

func scanHook(row interface{ Scan(...any) error }) (*Webhook, error) {
	var h Webhook
	var ev, sv string
	var en, ok int64
	err := row.Scan(&h.ID, &h.Name, &h.Kind, &h.Host, &ev, &sv, &en, &h.CreatedAt, &h.LastAt, &ok, &h.LastDetail)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	h.Enabled, h.LastOK = en != 0, ok != 0
	h.Events, h.Servers = []string{}, []string{}
	json.Unmarshal([]byte(ev), &h.Events)
	json.Unmarshal([]byte(sv), &h.Servers)
	return &h, nil
}

func (s *Store) Webhooks(ctx context.Context) ([]Webhook, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT `+hookCols+` FROM webhooks ORDER BY created_at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Webhook{}
	for rows.Next() {
		h, err := scanHook(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *h)
	}
	return out, rows.Err()
}

func (s *Store) Webhook(ctx context.Context, id string) (*Webhook, error) {
	return scanHook(s.DB.QueryRowContext(ctx, `SELECT `+hookCols+` FROM webhooks WHERE id = ?`, id))
}

// MaxWebhooks : webhooks par instance.
const MaxWebhooks = 20

// InsertWebhook crée un webhook dont l'ID est déjà fixé (il lie le chiffré de l'URL).
func (s *Store) InsertWebhook(ctx context.Context, h *Webhook, nonce, ct []byte) error {
	return s.saveWebhook(ctx, h, nonce, ct, true)
}

// SaveWebhook met à jour un webhook ; l'URL chiffrée (si fournie) est écrite dans la même transaction.
func (s *Store) SaveWebhook(ctx context.Context, h *Webhook, nonce, ct []byte) error {
	return s.saveWebhook(ctx, h, nonce, ct, false)
}

func (s *Store) saveWebhook(ctx context.Context, h *Webhook, nonce, ct []byte, create bool) error {
	ev, _ := json.Marshal(h.Events)
	sv, _ := json.Marshal(h.Servers)
	return s.Tx(ctx, func(tx *sql.Tx) error {
		if create {
			var n int
			if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM webhooks`).Scan(&n); err != nil {
				return err
			}
			if n >= MaxWebhooks {
				return ErrConflict
			}
			if h.ID == "" {
				h.ID = NewID()
			}
			h.CreatedAt = Now()
			if _, err := tx.ExecContext(ctx, `INSERT INTO webhooks (id, name, kind, host, events, servers, enabled, created_at)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, h.ID, h.Name, h.Kind, h.Host, string(ev), string(sv), boolInt(h.Enabled), h.CreatedAt); err != nil {
				return err
			}
		} else {
			res, err := tx.ExecContext(ctx, `UPDATE webhooks SET name = ?, kind = ?, host = ?, events = ?, servers = ?, enabled = ? WHERE id = ?`,
				h.Name, h.Kind, h.Host, string(ev), string(sv), boolInt(h.Enabled), h.ID)
			if err != nil {
				return err
			}
			if n, _ := res.RowsAffected(); n == 0 {
				return ErrNotFound
			}
		}
		if ct == nil {
			return nil
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO secrets (owner, name, nonce, ciphertext, updated_at) VALUES ('webhook', ?, ?, ?, ?)
			ON CONFLICT (owner, name) DO UPDATE SET nonce = excluded.nonce, ciphertext = excluded.ciphertext, updated_at = excluded.updated_at`,
			h.ID, nonce, ct, Now())
		return err
	})
}

func (s *Store) DeleteWebhook(ctx context.Context, id string) error {
	return s.Tx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `DELETE FROM webhooks WHERE id = ?`, id)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrNotFound
		}
		_, err = tx.ExecContext(ctx, `DELETE FROM secrets WHERE owner = 'webhook' AND name = ?`, id)
		return err
	})
}

func (s *Store) SetWebhookResult(ctx context.Context, id string, at int64, ok bool, detail string) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE webhooks SET last_at = ?, last_ok = ?, last_detail = ? WHERE id = ?`, at, boolInt(ok), truncate(detail, 300), id)
	return err
}
