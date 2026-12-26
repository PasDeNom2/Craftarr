package api

import (
	"bytes"
	"context"
	"encoding/csv"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/craftarr/craftarr/v2/internal/store"
)

// ---- journal d'activité ----

type ActivityEntry struct {
	ID     int64  `json:"id"`
	At     int64  `json:"at"`
	Actor  string `json:"actor"`
	Action string `json:"action"`
	Target string `json:"target"`
	IP     string `json:"ip"`
	Detail string `json:"detail"`
}

// ActivityFilter : filtres communs à la liste et à l'export.
type ActivityFilter struct {
	Actor  string   `query:"actor" maxLength:"64" doc:"Auteur exact"`
	Action []string `query:"action" maxItems:"20" doc:"Préfixes d'action séparés par des virgules, ex. server.,auth.login"`
	Target string   `query:"target" maxLength:"128" doc:"Cible exacte (identifiant court d'un serveur…)"`
	Q      string   `query:"q" maxLength:"100" doc:"Recherche dans l'auteur, l'action, la cible et le détail"`
	From   int64    `query:"from" minimum:"0" doc:"Depuis (ms, inclus)"`
	To     int64    `query:"to" minimum:"0" doc:"Jusqu'à (ms, exclu)"`
}

func (s *Server) activityQuery(ctx context.Context, f ActivityFilter) store.AuditQuery {
	q := store.AuditQuery{Actor: strings.TrimSpace(f.Actor), Target: strings.TrimSpace(f.Target), Text: strings.TrimSpace(f.Q), From: f.From, To: f.To}
	for _, a := range f.Action {
		if a = strings.TrimSpace(a); a != "" {
			q.Action = append(q.Action, a)
		}
	}
	// hors administrateurs : seulement ses propres actions
	if p := principal(ctx); !p.admin() {
		q.UserID = p.User.ID
	}
	return q
}

// projectRef : modpack ou mod désigné par son identifiant dans son catalogue, comme l'écrivaient les versions précédentes.
var projectRef = regexp.MustCompile(`\(((?:modrinth|curseforge|src_[0-9a-f]{12}):[A-Za-z0-9_-]+)(?:@[A-Za-z0-9_-]+)?\)$`)

// readable remplace ces identifiants par des noms, tant que Craftarr les connaît : « survie (modrinth:AANobbMI) » devient
// « survie (Sodium) ». De même pour l'identifiant d'une sauvegarde, remplacé par sa date.
func (s *Server) readable(ctx context.Context, rows []store.AuditRow) {
	names := sync.OnceValue(func() map[string]string { m, _ := s.store.ProjectNames(ctx); return m })
	dates := sync.OnceValue(func() map[string]int64 { m, _ := s.store.BackupDates(ctx); return m })
	for i := range rows {
		t := &rows[i].Target
		if m := projectRef.FindStringSubmatch(*t); m != nil {
			if n := names()[m[1]]; n != "" {
				*t = strings.TrimSuffix(*t, m[0]) + "(" + n + ")"
			}
		} else if slug, id, _ := strings.Cut(*t, " "); len(id) == 32 && strings.HasPrefix(rows[i].Action, "backup.") {
			if at := dates()[id]; at != 0 {
				*t = backupTarget(slug, at)
			}
		}
	}
}

func backupTarget(slug string, at int64) string {
	return slug + " (" + time.UnixMilli(at).Format("2006-01-02 15:04") + ")"
}

// backupRef : une sauvegarde dans le journal, désignée par son serveur et sa date.
func (s *Server) backupRef(ctx context.Context, sv *store.Server, id string) string {
	b, err := s.store.BackupByID(ctx, sv.ID, id)
	if err != nil {
		return sv.Slug + " " + id
	}
	return backupTarget(sv.Slug, b.CreatedAt)
}

func activityEntry(r store.AuditRow) ActivityEntry {
	return ActivityEntry{ID: r.ID, At: r.At, Actor: r.Actor, Action: r.Action, Target: r.Target, IP: r.IP, Detail: r.DetailText()}
}

// csvCell neutralise les formules (=, +, -, @) qu'un tableur exécuterait.
func csvCell(v string) string {
	if v != "" && strings.ContainsRune("=+-@\t\r", rune(v[0])) {
		return "'" + v
	}
	return v
}

func (s *Server) registerActivity() {
	huma.Register(s.API, huma.Operation{
		OperationID: "activity", Method: http.MethodGet, Path: "/api/activity", Tags: []string{tagAccess},
		Summary:     "Journal d'activité",
		Description: "Le plus récent d'abord, par pages (before = id de la dernière entrée reçue). Un compte non administrateur ne voit que ses propres actions.",
	}, func(ctx context.Context, in *struct {
		ActivityFilter
		Before int64 `query:"before" minimum:"0"`
		Limit  int   `query:"limit" minimum:"1" maximum:"500" default:"100"`
	}) (*struct {
		Body struct {
			Entries  []ActivityEntry `json:"entries"`
			Next     int64           `json:"next,omitempty" doc:"Valeur de before pour la page suivante ; absent à la fin"`
			Actors   []string        `json:"actors" doc:"Auteurs présents dans le journal"`
			Families []string        `json:"families" doc:"Familles d'actions présentes (auth, server, backup…)"`
		}
	}, error) {
		q := s.activityQuery(ctx, in.ActivityFilter)
		q.Before, q.Limit = in.Before, in.Limit+1
		rows, err := s.store.AuditLog(ctx, q)
		if err != nil {
			return nil, err
		}
		s.readable(ctx, rows)
		out := &struct {
			Body struct {
				Entries  []ActivityEntry `json:"entries"`
				Next     int64           `json:"next,omitempty" doc:"Valeur de before pour la page suivante ; absent à la fin"`
				Actors   []string        `json:"actors" doc:"Auteurs présents dans le journal"`
				Families []string        `json:"families" doc:"Familles d'actions présentes (auth, server, backup…)"`
			}
		}{}
		out.Body.Entries = []ActivityEntry{}
		for i, r := range rows {
			if i == in.Limit {
				out.Body.Next = rows[i-1].ID
				break
			}
			out.Body.Entries = append(out.Body.Entries, activityEntry(r))
		}
		if in.Before == 0 {
			out.Body.Actors, out.Body.Families, err = s.store.AuditFacets(ctx, q.UserID)
			if err != nil {
				return nil, err
			}
		} else {
			out.Body.Actors, out.Body.Families = []string{}, []string{}
		}
		return out, nil
	})

	huma.Register(s.API, huma.Operation{
		OperationID: "activityCSV", Method: http.MethodGet, Path: "/api/activity.csv", Tags: []string{tagAccess},
		Summary:     "Exporter le journal (CSV)",
		Description: "Mêmes filtres que la liste, 10 000 entrées au plus. Séparateur point-virgule, UTF-8 avec BOM (ouverture directe dans un tableur).",
		Responses:   map[string]*huma.Response{"200": {Description: "Fichier CSV", Content: map[string]*huma.MediaType{"text/csv": {}}}},
	}, func(ctx context.Context, in *struct{ ActivityFilter }) (*struct {
		ContentType string `header:"Content-Type"`
		Disposition string `header:"Content-Disposition"`
		Body        []byte
	}, error) {
		q := s.activityQuery(ctx, in.ActivityFilter)
		q.Limit = 10_000
		rows, err := s.store.AuditLog(ctx, q)
		if err != nil {
			return nil, err
		}
		s.readable(ctx, rows)
		var buf bytes.Buffer
		buf.WriteString("\xEF\xBB\xBF") // BOM UTF-8
		w := csv.NewWriter(&buf)
		w.Comma = ';'
		w.Write([]string{"date", "auteur", "action", "cible", "adresse IP", "détail"})
		for _, r := range rows {
			w.Write([]string{time.UnixMilli(r.At).Format("2006-01-02 15:04:05"), csvCell(r.Actor), csvCell(r.Action),
				csvCell(r.Target), r.IP, csvCell(r.DetailText())})
		}
		w.Flush()
		s.audit(ctx, "activity.export", "")
		return &struct {
			ContentType string `header:"Content-Type"`
			Disposition string `header:"Content-Disposition"`
			Body        []byte
		}{ContentType: "text/csv; charset=utf-8", Disposition: `attachment; filename="craftarr-activite-` + time.Now().Format("2006-01-02") + `.csv"`, Body: buf.Bytes()}, nil
	})
}
