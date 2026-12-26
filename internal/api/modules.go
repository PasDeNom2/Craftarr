package api

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"image/png"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/microcosm-cc/bluemonday"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/renderer/html"

	"github.com/craftarr/craftarr/v2/internal/auth"
	"github.com/craftarr/craftarr/v2/internal/content"
	"github.com/craftarr/craftarr/v2/internal/diag"
	"github.com/craftarr/craftarr/v2/internal/install"
	"github.com/craftarr/craftarr/v2/internal/players"
	"github.com/craftarr/craftarr/v2/internal/router"
	"github.com/craftarr/craftarr/v2/internal/servers"
	"github.com/craftarr/craftarr/v2/internal/store"
)

const (
	tagDiag    = "Diagnostic"
	tagModules = "Modules"
)

func diagErr(err error) error {
	switch {
	case errors.Is(err, diag.ErrNotFound):
		return huma.Error404NotFound("Fichier introuvable.")
	case errors.Is(err, diag.ErrEmpty):
		return huma.Error422UnprocessableEntity("Ce fichier est vide.")
	}
	return huma.Error502BadGateway(err.Error())
}

// ReportName : fichier choisi dans la liste des rapports.
type ReportName struct {
	ServerID
	Name string `query:"name" required:"true" maxLength:"300"`
}

func (s *Server) registerDiag() {
	huma.Register(s.API, huma.Operation{
		OperationID: "serverMetrics", Method: http.MethodGet, Path: "/api/servers/{id}/metrics", Tags: []string{tagDiag},
		Summary:     "Mesures dans le temps",
		Description: "Une valeur par minute jusqu'à 48 h, par heure au-delà (30 jours). Une valeur absente est inconnue, pas nulle.",
	}, func(ctx context.Context, in *struct {
		ServerID
		Range string `query:"range" enum:"1h,6h,24h,7d,30d" default:"24h"`
	}) (*struct {
		Body struct {
			Step   int64          `json:"step" doc:"Écart entre deux mesures (ms)"`
			From   int64          `json:"from"`
			To     int64          `json:"to"`
			Points []store.Metric `json:"points"`
		}
	}, error) {
		sv, err := s.access(ctx, in.ID, auth.PermView)
		if err != nil {
			return nil, err
		}
		span := map[string]time.Duration{"1h": time.Hour, "6h": 6 * time.Hour, "24h": 24 * time.Hour, "7d": 7 * 24 * time.Hour, "30d": 30 * 24 * time.Hour}[in.Range]
		hourly := span > 24*time.Hour
		now := time.Now()
		pts, err := s.store.Metrics(ctx, sv.ID, now.Add(-span).UnixMilli(), hourly)
		if err != nil {
			return nil, err
		}
		out := &struct {
			Body struct {
				Step   int64          `json:"step" doc:"Écart entre deux mesures (ms)"`
				From   int64          `json:"from"`
				To     int64          `json:"to"`
				Points []store.Metric `json:"points"`
			}
		}{}
		out.Body.Step, out.Body.From, out.Body.To, out.Body.Points = 60_000, now.Add(-span).UnixMilli(), now.UnixMilli(), pts
		if hourly {
			out.Body.Step = 3_600_000
		}
		if pts == nil {
			out.Body.Points = []store.Metric{}
		}
		return out, nil
	})

	huma.Register(s.API, huma.Operation{
		OperationID: "listReports", Method: http.MethodGet, Path: "/api/servers/{id}/reports", Tags: []string{tagDiag},
		Summary: "Rapports de plantage et journaux",
	}, func(ctx context.Context, in *ServerID) (*struct {
		Body struct {
			Reports []diag.Report `json:"reports"`
		}
	}, error) {
		sv, err := s.access(ctx, in.ID, auth.PermView)
		if err != nil {
			return nil, err
		}
		l, err := diag.List(s.mgr.ServerDir(sv.ID))
		if err != nil {
			return nil, err
		}
		out := &struct {
			Body struct {
				Reports []diag.Report `json:"reports"`
			}
		}{}
		out.Body.Reports = l
		return out, nil
	})

	huma.Register(s.API, huma.Operation{
		OperationID: "readReport", Method: http.MethodGet, Path: "/api/servers/{id}/reports/content", Tags: []string{tagDiag},
		Summary: "Lire un rapport ou un journal (2 Mio au plus), avec le résumé d'un plantage",
	}, func(ctx context.Context, in *ReportName) (*struct{ Body diag.Content }, error) {
		sv, err := s.access(ctx, in.ID, auth.PermView)
		if err != nil {
			return nil, err
		}
		c, err := diag.Read(s.mgr.ServerDir(sv.ID), in.Name)
		if err != nil {
			return nil, diagErr(err)
		}
		for i := range c.Issues {
			c.Issues[i].Mods = s.inst.Identify(sv.ID, c.Issues[i].Mods)
		}
		return &struct{ Body diag.Content }{*c}, nil
	})

	huma.Register(s.API, huma.Operation{
		OperationID: "shareReport", Method: http.MethodPost, Path: "/api/servers/{id}/reports/share", Tags: []string{tagDiag},
		Summary:     "Publier un rapport ou un journal sur mclo.gs",
		Description: "Le fichier est envoyé à un service externe : toute personne qui a le lien peut le lire.",
	}, func(ctx context.Context, in *ReportName) (*struct{ Body diag.Shared }, error) {
		sv, err := s.access(ctx, in.ID, auth.PermConsole)
		if err != nil {
			return nil, err
		}
		r, err := diag.Share(ctx, s.mgr.ServerDir(sv.ID), in.Name)
		if err != nil {
			return nil, diagErr(err)
		}
		s.audit(ctx, "log.share", sv.Slug+" "+in.Name)
		return &struct{ Body diag.Shared }{*r}, nil
	})

	huma.Register(s.API, huma.Operation{
		OperationID: "runProfiler", Method: http.MethodPost, Path: "/api/servers/{id}/profiler", Tags: []string{tagDiag},
		Summary:       "Analyser les performances avec spark",
		Description:   "Le rapport est hébergé par spark.lucko.me ; son adresse est dans le résultat de la tâche (url).",
		DefaultStatus: http.StatusAccepted,
	}, func(ctx context.Context, in *struct {
		ServerID
		Body struct {
			Kind string `json:"kind" enum:"profiler,heap"`
		}
	}) (*taskOutput, error) {
		if err := s.needContent(); err != nil {
			return nil, err
		}
		sv, err := s.access(ctx, in.ID, auth.PermConsole)
		if err != nil {
			return nil, err
		}
		p := principal(ctx)
		ti, err := s.inst.Profile(sv.ID, in.Body.Kind, actor(p), p.User.ID)
		if err != nil {
			return nil, contentErr(err)
		}
		s.audit(ctx, "profiler.run", sv.Slug)
		return &taskOutput{ti}, nil
	})

	huma.Register(s.API, huma.Operation{
		OperationID: "playerProfile", Method: http.MethodGet, Path: "/api/servers/{id}/players/{name}/profile", Tags: []string{tagPlayers},
		Summary:     "Fiche d'un joueur : statistiques, progrès, inventaire",
		Description: "Lue dans le monde : à jour de la dernière sauvegarde du monde.",
	}, func(ctx context.Context, in *struct {
		ServerID
		Name string `path:"name" maxLength:"17"`
	}) (*struct{ Body players.Profile }, error) {
		if s.players == nil {
			return nil, errNoDocker
		}
		sv, err := s.access(ctx, in.ID, auth.PermView)
		if err != nil {
			return nil, err
		}
		p, err := s.players.Profile(ctx, sv.ID, in.Name)
		if err != nil {
			return nil, playersErr(err)
		}
		return &struct{ Body players.Profile }{*p}, nil
	})
}

// ---- modules, icône ----

const maxIcon = 64 << 10

func (s *Server) registerModules() {
	huma.Register(s.API, huma.Operation{
		OperationID: "listAddons", Method: http.MethodGet, Path: "/api/servers/{id}/addons", Tags: []string{tagModules},
		Summary: "Modules : carte en ligne, Bedrock, discussion vocale, spark",
	}, func(ctx context.Context, in *ServerID) (*struct {
		Body struct {
			Addons []install.Addon `json:"addons"`
		}
	}, error) {
		if err := s.needContent(); err != nil {
			return nil, err
		}
		sv, err := s.access(ctx, in.ID, auth.PermView)
		if err != nil {
			return nil, err
		}
		l, err := s.inst.Addons(sv.ID)
		if err != nil {
			return nil, actionErr(err)
		}
		out := &struct {
			Body struct {
				Addons []install.Addon `json:"addons"`
			}
		}{}
		out.Body.Addons = l
		return out, nil
	})

	huma.Register(s.API, huma.Operation{
		OperationID: "setAddon", Method: http.MethodPut, Path: "/api/servers/{id}/addons/{key}", Tags: []string{tagModules},
		Summary:       "Activer ou retirer un module",
		Description:   "Installe le mod, écrit sa configuration et publie son port. Le serveur est arrêté le temps du changement, puis relancé.",
		DefaultStatus: http.StatusAccepted,
	}, func(ctx context.Context, in *struct {
		ServerID
		Key  string `path:"key" enum:"map,bedrock,voice,spark"`
		Body struct {
			Enabled   bool   `json:"enabled"`
			Port      int    `json:"port,omitempty" minimum:"0" maximum:"65535" doc:"0 = premier port libre"`
			Floodgate bool   `json:"floodgate,omitempty" doc:"Bedrock : accepter les joueurs sans compte Java"`
			Hosts     string `json:"hosts,omitempty" maxLength:"300" doc:"Bedrock : adresses de la machine annoncées aux joueurs, séparées par des virgules"`
		}
	}) (*taskOutput, error) {
		if err := s.needContent(); err != nil {
			return nil, err
		}
		sv, err := s.access(ctx, in.ID, auth.PermContent)
		if err != nil {
			return nil, err
		}
		b := in.Body
		if b.Port != 0 && b.Port < 1024 {
			return nil, huma.Error422UnprocessableEntity("Port : 1024 minimum (ou 0 pour le choisir automatiquement).")
		}
		if !install.ValidHosts(b.Hosts) {
			return nil, huma.Error422UnprocessableEntity("Adresses : noms ou adresses IP, séparés par des virgules.")
		}
		if b.Port != 0 && !principal(ctx).admin() {
			return nil, huma.Error403Forbidden("Seul un administrateur peut choisir le port.")
		}
		if b.Enabled && b.Port != 0 && !slices.Contains(sv.Extras.Ports(), b.Port) && s.mgr.PortBusy(ctx, b.Port) {
			return nil, errPortBusy
		}
		ti, err := s.inst.SetAddon(sv.ID, in.Key, install.AddonSpec{Enabled: b.Enabled, Port: b.Port, Floodgate: b.Floodgate, Hosts: b.Hosts}, principal(ctx).User.ID)
		if errors.Is(err, install.ErrAddon) {
			return nil, huma.Error409Conflict("Ce module n'est pas disponible pour ce serveur.")
		}
		if err != nil {
			return nil, contentErr(err)
		}
		s.audit(ctx, "module.update", sv.Slug+" "+in.Key)
		return &taskOutput{ti}, nil
	})

	icon := func(id string) string { return filepath.Join(s.mgr.ServerDir(id), "server-icon.png") }
	huma.Register(s.API, huma.Operation{
		OperationID: "getIcon", Method: http.MethodGet, Path: "/api/servers/{id}/icon", Tags: []string{tagServers},
		Summary: "Icône montrée dans la liste des serveurs de Minecraft (PNG 64 × 64)",
	}, func(ctx context.Context, in *ServerID) (*iconOutput, error) {
		sv, err := s.access(ctx, in.ID, auth.PermView)
		if err != nil {
			return nil, err
		}
		fi, err := os.Lstat(icon(sv.ID))
		if err != nil || !fi.Mode().IsRegular() || fi.Size() > 1<<20 {
			return &iconOutput{Status: http.StatusNoContent, CacheControl: "no-cache"}, nil
		}
		b, err := os.ReadFile(icon(sv.ID))
		if err != nil {
			return nil, err
		}
		if _, err := png.DecodeConfig(bytes.NewReader(b)); err != nil {
			return nil, huma.Error404NotFound("Icône illisible.")
		}
		return &iconOutput{http.StatusOK, "image/png", "private, no-cache", b}, nil
	})

	huma.Register(s.API, huma.Operation{
		OperationID: "setIcon", Method: http.MethodPut, Path: "/api/servers/{id}/icon", Tags: []string{tagServers},
		Summary: "Changer l'icône (PNG 64 × 64, en base64 ; vide : la retirer)", DefaultStatus: http.StatusNoContent,
	}, func(ctx context.Context, in *struct {
		ServerID
		Body struct {
			PNG []byte `json:"png" maxLength:"90000"`
		}
	}) (*struct{}, error) {
		sv, err := s.access(ctx, in.ID, auth.PermSettings)
		if err != nil {
			return nil, err
		}
		p, b := icon(sv.ID), in.Body.PNG
		if len(b) == 0 {
			if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
				return nil, err
			}
		} else {
			cfg, err := png.DecodeConfig(bytes.NewReader(b))
			if err != nil || cfg.Width != 64 || cfg.Height != 64 || len(b) > maxIcon {
				return nil, huma.Error422UnprocessableEntity("Il faut une image PNG de 64 × 64 pixels.")
			}
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				return nil, err
			}
			if err := os.WriteFile(p+".tmp", b, 0o644); err != nil {
				return nil, err
			}
			if err := os.Rename(p+".tmp", p); err != nil {
				return nil, err
			}
		}
		s.audit(ctx, "server.icon", sv.Slug)
		return nil, nil
	})
}

// ---- routeur de sous-domaines ----

// RouterDTO : configuration du routeur et son état.
type RouterDTO struct {
	Enabled bool   `json:"enabled"`
	Domain  string `json:"domain"`
	Port    int    `json:"port"`
	State   string `json:"state" enum:"off,starting,running,error"`
	Error   string `json:"error,omitempty"`
}

func (s *Server) routerDTO(ctx context.Context) (*struct{ Body RouterDTO }, error) {
	c, err := s.store.Router(ctx)
	if err != nil {
		return nil, err
	}
	st, msg := s.router.State()
	return &struct{ Body RouterDTO }{RouterDTO{c.Enabled, c.Domain, c.Port, st, msg}}, nil
}

func (s *Server) registerRouter() {
	const p = "/api/router"
	huma.Register(s.API, huma.Operation{
		OperationID: "getRouter", Method: http.MethodGet, Path: p, Tags: []string{tagModules},
		Summary: "Routeur de sous-domaines",
	}, func(ctx context.Context, _ *struct{}) (*struct{ Body RouterDTO }, error) {
		if err := requireAdmin(ctx); err != nil {
			return nil, err
		}
		if s.router == nil {
			return nil, errNoDocker
		}
		return s.routerDTO(ctx)
	})

	huma.Register(s.API, huma.Operation{
		OperationID: "setRouter", Method: http.MethodPut, Path: p, Tags: []string{tagModules},
		Summary:     "Régler le routeur de sous-domaines",
		Description: "Un seul port public pour tous les serveurs, chacun à l'adresse <sous-domaine>.<domaine>. Les ports directs restent ouverts.",
	}, func(ctx context.Context, in *struct {
		Body struct {
			Enabled bool   `json:"enabled"`
			Domain  string `json:"domain" maxLength:"253"`
			Port    int    `json:"port" minimum:"1024" maximum:"65535"`
		}
	}) (*struct{ Body RouterDTO }, error) {
		if err := requireAdmin(ctx); err != nil {
			return nil, err
		}
		if s.router == nil {
			return nil, errNoDocker
		}
		c := store.RouterConfig{Enabled: in.Body.Enabled, Domain: strings.ToLower(strings.TrimSpace(in.Body.Domain)), Port: in.Body.Port}
		if (c.Enabled || c.Domain != "") && !router.ValidDomain(c.Domain) {
			return nil, huma.Error422UnprocessableEntity("Domaine invalide (exemple : mc.exemple.fr).")
		}
		if old, err := s.store.Router(ctx); err == nil && c.Enabled && (!old.Enabled || old.Port != c.Port) && s.mgr.PortBusy(ctx, c.Port) {
			return nil, errPortBusy
		}
		if err := s.store.SetRouter(ctx, c); errors.Is(err, store.ErrPortTaken) {
			return nil, huma.Error409Conflict("Ce port est déjà utilisé par un serveur : changez le port de ce serveur, ou choisissez-en un autre ici.")
		} else if err != nil {
			return nil, err
		}
		s.router.Kick()
		s.audit(ctx, "network.update", c.Domain)
		return s.routerDTO(ctx)
	})

	huma.Register(s.API, huma.Operation{
		OperationID: "routerWake", Method: http.MethodPost, Path: p + "/wake", Tags: []string{tagModules}, Hidden: true,
		Summary: "Réveil d'un serveur en veille (appelé par le routeur)", DefaultStatus: http.StatusNoContent, Metadata: map[string]any{metaPublic: true},
	}, func(ctx context.Context, in *struct {
		Token string `header:"X-Craftarr-Router"`
		Body  struct {
			Action  string   `json:"action"`
			Address string   `json:"serverAddress"`
			Backend string   `json:"backend"`
			_       struct{} `json:"-" additionalProperties:"true"`
		}
	}) (*struct{}, error) {
		if s.router == nil || subtle.ConstantTimeCompare([]byte(in.Token), []byte(s.router.Token())) != 1 {
			return nil, huma.Error403Forbidden("Refusé.")
		}
		if in.Body.Action != "up" {
			return nil, nil
		}
		if err := s.router.Wake(context.WithoutCancel(ctx), in.Body.Backend); err != nil {
			return nil, actionErr(err)
		}
		return nil, nil
	})
}

// ---- fiche d'un projet, catalogues personnalisés ----

// ProjectDTO : fiche d'un modpack ou d'un mod ; HTML est nettoyé (ni script, ni style, ni image).
type ProjectDTO struct {
	content.Hit
	HTML    string `json:"html"`
	URL     string `json:"url"`
	Updated int64  `json:"updated"`
}

var (
	markdown = goldmark.New(goldmark.WithExtensions(extension.GFM), goldmark.WithRendererOptions(html.WithUnsafe()))
	cleaner  = func() *bluemonday.Policy {
		p := bluemonday.NewPolicy()
		p.AllowElements("h1", "h2", "h3", "h4", "h5", "h6", "p", "br", "hr", "ul", "ol", "li", "strong", "b", "em", "i", "u", "s", "del", "code", "pre",
			"blockquote", "table", "thead", "tbody", "tr", "td", "th", "details", "summary", "sup", "sub")
		p.AllowAttrs("href").OnElements("a")
		p.AllowURLSchemes("https", "http")
		p.RequireNoReferrerOnLinks(true)
		p.RequireNoFollowOnLinks(true)
		p.AddTargetBlankToFullyQualifiedLinks(true)
		return p
	}()
)

func cleanHTML(source, body string) string {
	if source == "modrinth" {
		var b bytes.Buffer
		if markdown.Convert([]byte(body), &b) == nil {
			body = b.String()
		}
	}
	return cleaner.Sanitize(body)
}

// SourceDTO : catalogue de modpacks ajouté par l'administrateur.
type SourceDTO struct {
	ID      string               `json:"id"`
	Name    string               `json:"name"`
	Enabled bool                 `json:"enabled"`
	HasKey  bool                 `json:"hasKey"`
	Config  content.CustomConfig `json:"config"`
}

// SourceInput : catalogue à enregistrer.
type SourceInput struct {
	Name    string               `json:"name" minLength:"1" maxLength:"48"`
	Enabled bool                 `json:"enabled"`
	Key     *string              `json:"key,omitempty" maxLength:"500" doc:"Absente : inchangée ; vide : retirée"`
	Config  content.CustomConfig `json:"config"`
}

// SourcePath : catalogue visé.
type SourcePath struct {
	Source string `path:"source" pattern:"^src_[0-9a-f]{12}$"`
}

func (s *Server) saveSource(ctx context.Context, id string, created int64, b SourceInput) (*SourceDTO, error) {
	b.Name, b.Config.BaseURL = strings.TrimSpace(b.Name), strings.TrimSpace(b.Config.BaseURL)
	if b.Name == "" {
		return nil, huma.Error422UnprocessableEntity("Le nom est obligatoire.")
	}
	if !strings.HasPrefix(b.Config.BaseURL, "https://") && !strings.HasPrefix(b.Config.BaseURL, "http://") {
		return nil, huma.Error422UnprocessableEntity("L'adresse doit commencer par https:// ou http://.")
	}
	b.Config.Defaults()
	j, _ := json.Marshal(b.Config)
	if err := s.inst.SaveSource(ctx, store.Source{ID: id, Name: b.Name, Config: string(j), Enabled: b.Enabled, CreatedAt: created}, b.Key); err != nil {
		return nil, err
	}
	return &SourceDTO{id, b.Name, b.Enabled, s.inst.SourceHasKey(ctx, id), b.Config}, nil
}

func (s *Server) registerSources() {
	const p = "/api/content/sources"
	huma.Register(s.API, huma.Operation{
		OperationID: "contentProject", Method: http.MethodGet, Path: "/api/content/project", Tags: []string{tagContent},
		Summary: "Fiche d'un projet du catalogue",
	}, func(ctx context.Context, in *struct {
		SourceQuery
		Project string `query:"project" required:"true" minLength:"1" maxLength:"64" pattern:"^[A-Za-z0-9_-]+$"`
	}) (*struct{ Body ProjectDTO }, error) {
		if err := s.needContent(); err != nil {
			return nil, err
		}
		src, err := s.inst.Source(in.Source)
		if err != nil {
			return nil, contentErr(err)
		}
		pr, err := src.Project(ctx, in.Project)
		if err != nil {
			return nil, contentErr(err)
		}
		return &struct{ Body ProjectDTO }{ProjectDTO{pr.Hit, cleanHTML(in.Source, pr.Body), pr.URL, pr.Updated}}, nil
	})

	huma.Register(s.API, huma.Operation{
		OperationID: "listSources", Method: http.MethodGet, Path: p, Tags: []string{tagContent},
		Summary: "Catalogues personnalisés (l'adresse et la correspondance des champs sont réservées aux administrateurs)",
	}, func(ctx context.Context, _ *struct{}) (*struct {
		Body struct {
			Sources []SourceDTO `json:"sources"`
		}
	}, error) {
		if err := s.needContent(); err != nil {
			return nil, err
		}
		list, err := s.store.Sources(ctx)
		if err != nil {
			return nil, err
		}
		out := &struct {
			Body struct {
				Sources []SourceDTO `json:"sources"`
			}
		}{}
		out.Body.Sources = []SourceDTO{}
		admin := principal(ctx).admin()
		for _, x := range list {
			d := SourceDTO{ID: x.ID, Name: x.Name, Enabled: x.Enabled}
			if admin {
				json.Unmarshal([]byte(x.Config), &d.Config)
				d.HasKey = s.inst.SourceHasKey(ctx, x.ID)
			} else if !x.Enabled {
				continue
			}
			out.Body.Sources = append(out.Body.Sources, d)
		}
		return out, nil
	})

	huma.Register(s.API, huma.Operation{
		OperationID: "createSource", Method: http.MethodPost, Path: p, Tags: []string{tagContent}, DefaultStatus: http.StatusCreated,
		Summary: "Ajouter un catalogue",
	}, func(ctx context.Context, in *struct{ Body SourceInput }) (*struct{ Body SourceDTO }, error) {
		if err := requireAdmin(ctx); err != nil {
			return nil, err
		}
		if err := s.needContent(); err != nil {
			return nil, err
		}
		b := make([]byte, 6)
		rand.Read(b)
		d, err := s.saveSource(ctx, "src_"+hex.EncodeToString(b), store.Now(), in.Body)
		if err != nil {
			return nil, err
		}
		s.audit(ctx, "source.create", d.Name)
		return &struct{ Body SourceDTO }{*d}, nil
	})

	huma.Register(s.API, huma.Operation{
		OperationID: "updateSource", Method: http.MethodPut, Path: p + "/{source}", Tags: []string{tagContent},
		Summary: "Modifier un catalogue",
	}, func(ctx context.Context, in *struct {
		SourcePath
		Body SourceInput
	}) (*struct{ Body SourceDTO }, error) {
		old, err := s.sourceOf(ctx, in.Source)
		if err != nil {
			return nil, err
		}
		d, err := s.saveSource(ctx, old.ID, old.CreatedAt, in.Body)
		if err != nil {
			return nil, err
		}
		s.audit(ctx, "source.update", d.Name)
		return &struct{ Body SourceDTO }{*d}, nil
	})

	huma.Register(s.API, huma.Operation{
		OperationID: "deleteSource", Method: http.MethodDelete, Path: p + "/{source}", Tags: []string{tagContent}, DefaultStatus: http.StatusNoContent,
		Summary: "Supprimer un catalogue (les serveurs déjà installés ne changent pas)",
	}, func(ctx context.Context, in *SourcePath) (*struct{}, error) {
		old, err := s.sourceOf(ctx, in.Source)
		if err != nil {
			return nil, err
		}
		if err := s.inst.DeleteSource(ctx, old.ID); err != nil {
			return nil, err
		}
		s.audit(ctx, "source.delete", old.Name)
		return nil, nil
	})

	huma.Register(s.API, huma.Operation{
		OperationID: "testSource", Method: http.MethodPost, Path: p + "/{source}/test", Tags: []string{tagContent},
		Summary: "Interroger un catalogue",
	}, func(ctx context.Context, in *SourcePath) (*struct {
		Body struct {
			Count int           `json:"count"`
			Hits  []content.Hit `json:"hits" doc:"Les trois premiers"`
		}
	}, error) {
		old, err := s.sourceOf(ctx, in.Source)
		if err != nil {
			return nil, err
		}
		hits, err := s.inst.TestSource(ctx, old.ID)
		if err != nil {
			return nil, huma.Error502BadGateway(err.Error())
		}
		out := &struct {
			Body struct {
				Count int           `json:"count"`
				Hits  []content.Hit `json:"hits" doc:"Les trois premiers"`
			}
		}{}
		out.Body.Count, out.Body.Hits = len(hits), hits[:min(3, len(hits))]
		return out, nil
	})
}

func (s *Server) sourceOf(ctx context.Context, id string) (*store.Source, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	if err := s.needContent(); err != nil {
		return nil, err
	}
	list, err := s.store.Sources(ctx)
	if err != nil {
		return nil, err
	}
	for i := range list {
		if list[i].ID == id {
			return &list[i], nil
		}
	}
	return nil, huma.Error404NotFound("Catalogue introuvable.")
}

// nbtLocked : un fichier du monde ne se modifie que serveur arrêté, sinon Minecraft l'écrase.
func (s *Server) nbtLocked(id string) error {
	st, err := s.mgr.Status(id)
	if err != nil {
		return actionErr(err)
	}
	if st.State != servers.Stopped && st.State != servers.Crashed && st.State != servers.Error {
		return huma.Error409Conflict("Arrêtez le serveur avant de modifier ce fichier : Minecraft écraserait le changement.")
	}
	return nil
}

// iconOutput : icône PNG, ou 204 si le serveur n'en a pas.
type iconOutput struct {
	Status       int
	ContentType  string `header:"Content-Type"`
	CacheControl string `header:"Cache-Control"`
	Body         []byte
}
