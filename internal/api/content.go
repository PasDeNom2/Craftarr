package api

import (
	"context"
	"errors"
	"hash/fnv"
	"net/http"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/craftarr/craftarr/v2/internal/auth"
	"github.com/craftarr/craftarr/v2/internal/content"
	"github.com/craftarr/craftarr/v2/internal/install"
	"github.com/craftarr/craftarr/v2/internal/servers"
	"github.com/craftarr/craftarr/v2/internal/store"
	"github.com/craftarr/craftarr/v2/internal/tasks"
)

const tagContent = "Contenu"

var errNoContent = huma.Error503ServiceUnavailable("Gestion du contenu indisponible.")

// contentErr traduit les erreurs de contenu en réponses HTTP lisibles.
func contentErr(err error) error {
	var me *content.ErrManual
	var he *content.HTTPError
	switch {
	case err == nil:
		return nil
	case errors.Is(err, content.ErrNoKey):
		return huma.Error412PreconditionFailed(err.Error())
	case errors.As(err, &me):
		return huma.Error422UnprocessableEntity(me.Error())
	case errors.Is(err, install.ErrNoPack), errors.Is(err, install.ErrNoPlan), errors.Is(err, install.ErrNoLoader), errors.Is(err, install.ErrNoModList):
		return huma.Error409Conflict(err.Error())
	case errors.Is(err, install.ErrBadSource), errors.Is(err, install.ErrBadFile), errors.Is(err, install.ErrNotExpected):
		return huma.Error422UnprocessableEntity(err.Error())
	case errors.As(err, &he) && he.Status == http.StatusNotFound:
		return huma.Error404NotFound("Projet ou version introuvable.")
	}
	return actionErr(err)
}

type taskOutput struct{ Body tasks.Info }

// ServerID : paramètre de chemin, intégrable (Huma ignore les champs intégrés de type non exporté).
type ServerID struct {
	ID string `path:"id" minLength:"32" maxLength:"32" pattern:"^[0-9a-f]+$"`
}

type SourceQuery struct {
	Source string `query:"source" pattern:"^(modrinth|curseforge|src_[0-9a-f]{12})$" default:"modrinth" doc:"modrinth, curseforge ou un catalogue personnalisé"`
}

type PackInput struct {
	Source  string `json:"source" pattern:"^(modrinth|curseforge|src_[0-9a-f]{12})$"`
	Project string `json:"project" minLength:"1" maxLength:"64" pattern:"^[A-Za-z0-9_-]+$"`
	Version string `json:"version" minLength:"1" maxLength:"64" pattern:"^[A-Za-z0-9_-]+$"`
}

type ContentSettings struct {
	CurseForge struct {
		Configured bool   `json:"configured"`
		From       string `json:"from" enum:"settings,env," doc:"Origine de la clé : réglages (chiffrée en base) ou variable d'environnement"`
	} `json:"curseforge"`
	Cache struct {
		Files int   `json:"files"`
		Size  int64 `json:"size"`
		Saved int64 `json:"saved" doc:"Octets économisés : fichiers partagés par plusieurs serveurs"`
	} `json:"cache"`
}

func (s *Server) needContent() error {
	if s.inst == nil || s.tasks == nil {
		return errNoContent
	}
	return nil
}

func (s *Server) registerContent() {
	huma.Register(s.API, huma.Operation{
		OperationID: "contentSearch", Method: http.MethodGet, Path: "/api/content/search", Tags: []string{tagContent},
		Summary: "Rechercher des modpacks, mods ou plugins",
	}, func(ctx context.Context, in *struct {
		SourceQuery
		Q      string `query:"q" maxLength:"300" doc:"Nom, ou lien vers la page du projet"`
		Type   string `query:"type" enum:"modpack,mod,plugin" default:"modpack"`
		MC     string `query:"mc" maxLength:"32"`
		Loader string `query:"loader" enum:"fabric,forge,neoforge,quilt,paper,purpur,"`
		Offset int    `query:"offset" minimum:"0" maximum:"10000"`
	}) (*struct {
		Body struct {
			Hits  []content.Hit `json:"hits"`
			Total int           `json:"total"`
		}
	}, error) {
		if err := s.needContent(); err != nil {
			return nil, err
		}
		hits, total, err := s.inst.Search(ctx, in.Source, content.Query{Text: in.Q, Type: in.Type, MC: in.MC, Loader: in.Loader, Offset: in.Offset})
		if err != nil {
			return nil, contentErr(err)
		}
		out := &struct {
			Body struct {
				Hits  []content.Hit `json:"hits"`
				Total int           `json:"total"`
			}
		}{}
		out.Body.Hits, out.Body.Total = hits, total
		if out.Body.Hits == nil {
			out.Body.Hits = []content.Hit{}
		}
		return out, nil
	})

	iconOut := func(b []byte, typ string, err error) (*iconOutput, error) {
		if errors.Is(err, content.ErrNoIcon) || errors.Is(err, install.ErrBadFile) { // absence retenue une heure par le navigateur
			return &iconOutput{Status: http.StatusNoContent, CacheControl: "private, max-age=3600"}, nil
		}
		if err != nil {
			return &iconOutput{Status: http.StatusNoContent, CacheControl: "no-store"}, nil
		}
		return &iconOutput{http.StatusOK, typ, "private, max-age=86400", b}, nil
	}
	huma.Register(s.API, huma.Operation{
		OperationID: "contentIcon", Method: http.MethodGet, Path: "/api/content/icon", Tags: []string{tagContent},
		Summary: "Icône d'un projet du catalogue (204 : aucune)",
	}, func(ctx context.Context, in *struct {
		SourceQuery
		Project string `query:"project" required:"true" minLength:"1" maxLength:"64" pattern:"^[A-Za-z0-9_-]+$"`
	}) (*iconOutput, error) {
		if err := s.needContent(); err != nil {
			return nil, err
		}
		return iconOut(s.inst.Icons.Get(ctx, in.Source, in.Project))
	})

	huma.Register(s.API, huma.Operation{
		OperationID: "modIcon", Method: http.MethodGet, Path: "/api/servers/{id}/mods/{file}/icon", Tags: []string{tagContent},
		Summary: "Icône contenue dans le jar d'un mod installé (204 : aucune)",
	}, func(ctx context.Context, in *struct {
		ServerID
		File string `path:"file" maxLength:"255"`
	}) (*iconOutput, error) {
		if err := s.needContent(); err != nil {
			return nil, err
		}
		sv, err := s.access(ctx, in.ID, auth.PermView)
		if err != nil {
			return nil, err
		}
		return iconOut(s.inst.ModIcon(sv.ID, in.File))
	})

	huma.Register(s.API, huma.Operation{
		OperationID: "contentPackMods", Method: http.MethodGet, Path: "/api/content/mods", Tags: []string{tagContent},
		Summary: "Mods contenus dans une version de modpack, avant de l'installer",
	}, func(ctx context.Context, in *struct {
		SourceQuery
		Project string `query:"project" required:"true" minLength:"1" maxLength:"64" pattern:"^[A-Za-z0-9_-]+$"`
		Version string `query:"version" required:"true" minLength:"1" maxLength:"64" pattern:"^[A-Za-z0-9_-]+$"`
	}) (*struct {
		Body struct {
			Mods []content.PackMod `json:"mods"`
		}
	}, error) {
		if err := s.needContent(); err != nil {
			return nil, err
		}
		mods, err := s.inst.PackMods(ctx, in.Source, in.Project, in.Version)
		if err != nil {
			return nil, contentErr(err)
		}
		out := &struct {
			Body struct {
				Mods []content.PackMod `json:"mods"`
			}
		}{}
		out.Body.Mods = mods
		return out, nil
	})

	huma.Register(s.API, huma.Operation{
		OperationID: "contentVersions", Method: http.MethodGet, Path: "/api/content/versions", Tags: []string{tagContent},
		Summary: "Versions d'un projet (les plus récentes d'abord)",
	}, func(ctx context.Context, in *struct {
		SourceQuery
		Project string `query:"project" required:"true" minLength:"1" maxLength:"64" pattern:"^[A-Za-z0-9_-]+$"`
		Type    string `query:"type" enum:"modpack,mod,plugin" default:"modpack"`
		MC      string `query:"mc" maxLength:"32"`
		Loader  string `query:"loader" enum:"fabric,forge,neoforge,quilt,paper,purpur,"`
	}) (*struct {
		Body struct {
			Versions []content.ProjectVersion `json:"versions"`
		}
	}, error) {
		if err := s.needContent(); err != nil {
			return nil, err
		}
		vs, err := s.inst.Versions(ctx, in.Source, in.Project, in.Type, in.MC, in.Loader)
		if err != nil {
			return nil, contentErr(err)
		}
		out := &struct {
			Body struct {
				Versions []content.ProjectVersion `json:"versions"`
			}
		}{}
		out.Body.Versions = vs
		if vs == nil {
			out.Body.Versions = []content.ProjectVersion{}
		}
		return out, nil
	})

	huma.Register(s.API, huma.Operation{
		OperationID: "contentSettings", Method: http.MethodGet, Path: "/api/content/settings", Tags: []string{tagContent},
		Summary: "Sources de contenu et cache",
	}, func(ctx context.Context, _ *struct{}) (*struct{ Body ContentSettings }, error) {
		if err := s.needContent(); err != nil {
			return nil, err
		}
		var b ContentSettings
		b.CurseForge.Configured, b.CurseForge.From = s.inst.CFKeyState(ctx)
		var err error
		b.Cache.Files, b.Cache.Size, b.Cache.Saved, err = s.inst.CacheStats(ctx)
		if err != nil {
			return nil, err
		}
		return &struct{ Body ContentSettings }{Body: b}, nil
	})

	huma.Register(s.API, huma.Operation{
		OperationID: "setCurseForgeKey", Method: http.MethodPut, Path: "/api/content/settings/curseforge", Tags: []string{tagContent},
		Summary: "Enregistrer la clé d'API CurseForge", Description: "Chiffrée en base, jamais renvoyée par l'API. Vide = supprimer.",
	}, func(ctx context.Context, in *struct {
		Body struct {
			Key string `json:"key" maxLength:"200"`
		}
	}) (*struct{}, error) {
		if err := s.needContent(); err != nil {
			return nil, err
		}
		if err := requireAdmin(ctx); err != nil {
			return nil, err
		}
		if err := s.inst.SetCFKey(ctx, in.Body.Key); err != nil {
			return nil, err
		}
		s.audit(ctx, "settings.curseforge_key", map[bool]string{true: "supprimée", false: "enregistrée"}[strings.TrimSpace(in.Body.Key) == ""])
		return nil, nil
	})

	huma.Register(s.API, huma.Operation{
		OperationID: "createModpackServer", Method: http.MethodPost, Path: "/api/servers/modpack", Tags: []string{tagContent},
		Summary: "Créer un serveur à partir d'un modpack", DefaultStatus: http.StatusAccepted,
		Description: "Crée le serveur puis lance la tâche d'installation (téléchargement, pose des fichiers, démarrage si demandé).",
	}, func(ctx context.Context, in *struct {
		Body struct {
			PackInput
			PackName   string            `json:"packName" maxLength:"100"`
			Name       string            `json:"name" minLength:"1" maxLength:"48"`
			RAMMB      int               `json:"ramMb" minimum:"1024" maximum:"65536" multipleOf:"256"`
			Port       int               `json:"port,omitempty" minimum:"0" maximum:"65535"`
			Start      bool              `json:"start,omitempty"`
			Biome      string            `json:"biome,omitempty" enum:"plains,jungle,desert,nether,ocean,snow,end"`
			Tech       string            `json:"tech,omitempty" enum:"halftone,dither,scanline,hatch,riso"`
			AutoUpdate bool              `json:"autoUpdate,omitempty" doc:"Mettre à jour le modpack tout seul quand personne ne joue"`
			Settings   map[string]string `json:"settings,omitempty" doc:"Réglages de jeu de départ (graine, liste blanche…)"`
		}
	}) (*struct {
		Body struct {
			Server ServerDTO  `json:"server"`
			Task   tasks.Info `json:"task"`
		}
	}, error) {
		if err := s.needContent(); err != nil {
			return nil, err
		}
		if s.mgr == nil {
			return nil, errNoDocker
		}
		p := principal(ctx)
		if err := requireAdmin(ctx); err != nil {
			return nil, err
		}
		b := in.Body
		if b.Port != 0 && b.Port < 1024 {
			return nil, huma.Error422UnprocessableEntity("Port : 1024 minimum (ou 0 pour le choisir automatiquement).")
		}
		if e := s.mgr.DockerError(); e != "" {
			return nil, huma.Error503ServiceUnavailable(e)
		}
		sv := &store.Server{Name: strings.TrimSpace(b.Name), Kind: "modpack", RAMMB: b.RAMMB, Port: b.Port, CoverBiome: b.Biome, CoverTech: b.Tech,
			Pack: store.Pack{Source: b.Source, ProjectID: b.Project, Name: b.PackName}}
		if sv.Name == "" {
			return nil, huma.Error422UnprocessableEntity("Le nom est obligatoire.")
		}
		if sv.CoverBiome == "" || sv.CoverTech == "" {
			h := fnv.New32a()
			h.Write([]byte(sv.Name))
			n := h.Sum32()
			if sv.CoverBiome == "" {
				sv.CoverBiome = coverBiomes[n%uint32(len(coverBiomes))]
			}
			if sv.CoverTech == "" {
				sv.CoverTech = coverTechs[(n/7)%uint32(len(coverTechs))]
			}
		}
		sv.Extras.AutoUpdate = b.AutoUpdate
		var err error
		if sv.Settings, err = servers.ValidateSettings(b.Settings); err != nil {
			return nil, huma.Error422UnprocessableEntity(err.Error())
		}
		if err := s.checkPorts(ctx, sv); err != nil {
			return nil, err
		}
		if err := s.store.CreateServer(ctx, sv); errors.Is(err, store.ErrPortTaken) {
			return nil, huma.Error409Conflict("Ce port est déjà utilisé par un autre serveur.")
		} else if err != nil {
			return nil, err
		}
		s.mgr.Register(sv)
		ti, err := s.inst.InstallPack(sv.ID, b.Source, b.Project, b.Version, p.User.ID, b.Start)
		if err != nil {
			s.mgr.Abandon(sv.ID, "Installation impossible : "+err.Error())
			return nil, contentErr(err)
		}
		s.audit(ctx, "server.create", sv.Slug+" ("+b.Source+":"+b.Project+")")
		out := &struct {
			Body struct {
				Server ServerDTO  `json:"server"`
				Task   tasks.Info `json:"task"`
			}
		}{}
		out.Body.Server, out.Body.Task = s.dto(ctx, sv), ti
		return out, nil
	})

	huma.Register(s.API, huma.Operation{
		OperationID: "installPack", Method: http.MethodPost, Path: "/api/servers/{id}/pack/install", Tags: []string{tagContent},
		Summary: "Installer (ou remplacer) le modpack d'un serveur", DefaultStatus: http.StatusAccepted,
	}, func(ctx context.Context, in *struct {
		ServerID
		Body PackInput
	}) (*taskOutput, error) {
		sv, err := s.contentAccess(ctx, in.ID, auth.PermContent)
		if err != nil {
			return nil, err
		}
		ti, err := s.inst.InstallPack(sv.ID, in.Body.Source, in.Body.Project, in.Body.Version, principal(ctx).User.ID, false)
		if err != nil {
			return nil, contentErr(err)
		}
		s.audit(ctx, "pack.install", sv.Slug+" ("+in.Body.Source+":"+in.Body.Project+"@"+in.Body.Version+")")
		return &taskOutput{Body: ti}, nil
	})

	huma.Register(s.API, huma.Operation{
		OperationID: "getPack", Method: http.MethodGet, Path: "/api/servers/{id}/pack", Tags: []string{tagContent},
		Summary: "Modpack du serveur : versions publiées et mise à jour préparée",
	}, func(ctx context.Context, in *serverPath) (*struct {
		Body struct {
			Versions      []content.ProjectVersion `json:"versions"`
			VersionsError string                   `json:"versionsError,omitempty"`
			Prepared      *install.PlanView        `json:"prepared,omitempty"`
		}
	}, error) {
		sv, err := s.contentAccess(ctx, in.ID, auth.PermView)
		if err != nil {
			return nil, err
		}
		out := &struct {
			Body struct {
				Versions      []content.ProjectVersion `json:"versions"`
				VersionsError string                   `json:"versionsError,omitempty"`
				Prepared      *install.PlanView        `json:"prepared,omitempty"`
			}
		}{}
		out.Body.Versions = []content.ProjectVersion{}
		if sv.Pack.ProjectID == "" {
			return nil, huma.Error409Conflict(install.ErrNoPack.Error())
		}
		if vs, err := s.inst.Versions(ctx, sv.Pack.Source, sv.Pack.ProjectID, "modpack", "", sv.Pack.Loader); err != nil {
			out.Body.VersionsError = install.Describe(err)
		} else {
			out.Body.Versions = vs
		}
		out.Body.Prepared = s.inst.Prepared(sv.ID)
		return out, nil
	})

	huma.Register(s.API, huma.Operation{
		OperationID: "preparePackUpdate", Method: http.MethodPost, Path: "/api/servers/{id}/pack/prepare", Tags: []string{tagContent},
		Summary: "Préparer une mise à jour du modpack", DefaultStatus: http.StatusAccepted,
		Description: "Télécharge la version visée dans le cache et calcule le plan, sans arrêter le serveur. Le plan est le résultat de la tâche.",
	}, func(ctx context.Context, in *struct {
		ServerID
		Body struct {
			Version string `json:"version" minLength:"1" maxLength:"64" pattern:"^[A-Za-z0-9_-]+$"`
		}
	}) (*taskOutput, error) {
		sv, err := s.contentAccess(ctx, in.ID, auth.PermContent)
		if err != nil {
			return nil, err
		}
		ti, err := s.inst.PrepareUpdate(sv.ID, in.Body.Version, principal(ctx).User.ID)
		if err != nil {
			return nil, contentErr(err)
		}
		return &taskOutput{Body: ti}, nil
	})

	huma.Register(s.API, huma.Operation{
		OperationID: "applyPackUpdate", Method: http.MethodPost, Path: "/api/servers/{id}/pack/apply", Tags: []string{tagContent},
		Summary: "Appliquer la mise à jour préparée", DefaultStatus: http.StatusAccepted,
		Description: "Arrête le serveur, applique le plan (retour arrière complet en cas d'échec), le relance s'il tournait.",
	}, func(ctx context.Context, in *serverPath) (*taskOutput, error) {
		sv, err := s.contentAccess(ctx, in.ID, auth.PermContent)
		if err != nil {
			return nil, err
		}
		ti, err := s.inst.ApplyUpdate(sv.ID, principal(ctx).User.ID)
		if err != nil {
			return nil, contentErr(err)
		}
		s.audit(ctx, "pack.update", sv.Slug)
		return &taskOutput{Body: ti}, nil
	})

	huma.Register(s.API, huma.Operation{
		OperationID: "repairPack", Method: http.MethodPost, Path: "/api/servers/{id}/pack/repair", Tags: []string{tagContent},
		Summary: "Réparer l'installation du modpack", DefaultStatus: http.StatusAccepted,
		Description: "Remet les fichiers manquants, abîmés ou retirés de la version installée. Le monde, les mods ajoutés et les configurations modifiées restent en place.",
	}, func(ctx context.Context, in *serverPath) (*taskOutput, error) {
		sv, err := s.contentAccess(ctx, in.ID, auth.PermContent)
		if err != nil {
			return nil, err
		}
		ti, err := s.inst.Repair(sv.ID, principal(ctx).User.ID)
		if err != nil {
			return nil, contentErr(err)
		}
		s.audit(ctx, "pack.repair", sv.Slug)
		return &taskOutput{Body: ti}, nil
	})

	huma.Register(s.API, huma.Operation{
		OperationID: "discardPackUpdate", Method: http.MethodDelete, Path: "/api/servers/{id}/pack/prepared", Tags: []string{tagContent},
		Summary: "Abandonner la mise à jour préparée",
	}, func(ctx context.Context, in *serverPath) (*struct{}, error) {
		sv, err := s.contentAccess(ctx, in.ID, auth.PermContent)
		if err != nil {
			return nil, err
		}
		s.inst.DiscardPlan(sv.ID)
		return nil, nil
	})

	huma.Register(s.API, huma.Operation{
		OperationID: "listMods", Method: http.MethodGet, Path: "/api/servers/{id}/mods", Tags: []string{tagContent},
		Summary: "Mods (ou plugins) présents sur le serveur",
	}, func(ctx context.Context, in *serverPath) (*struct {
		Body struct {
			Dir    string        `json:"dir"`
			Loader string        `json:"loader"`
			Mods   []install.Mod `json:"mods"`
		}
	}, error) {
		sv, err := s.contentAccess(ctx, in.ID, auth.PermView)
		if err != nil {
			return nil, err
		}
		dir, mods, err := s.inst.Mods(ctx, sv.ID)
		if err != nil {
			return nil, err
		}
		out := &struct {
			Body struct {
				Dir    string        `json:"dir"`
				Loader string        `json:"loader"`
				Mods   []install.Mod `json:"mods"`
			}
		}{}
		out.Body.Dir, out.Body.Loader, out.Body.Mods = dir, install.Loader(sv), mods
		return out, nil
	})

	huma.Register(s.API, huma.Operation{
		OperationID: "addMod", Method: http.MethodPost, Path: "/api/servers/{id}/mods", Tags: []string{tagContent},
		Summary: "Ajouter un mod (et ses dépendances requises)", DefaultStatus: http.StatusAccepted,
		Description: "Version vide = dernière version compatible. Effectif au prochain démarrage.",
	}, func(ctx context.Context, in *struct {
		ServerID
		Body struct {
			Source  string `json:"source" pattern:"^(modrinth|curseforge|src_[0-9a-f]{12})$"`
			Project string `json:"project" minLength:"1" maxLength:"64" pattern:"^[A-Za-z0-9_-]+$"`
			Version string `json:"version,omitempty" maxLength:"64" pattern:"^[A-Za-z0-9_-]*$"`
		}
	}) (*taskOutput, error) {
		sv, err := s.contentAccess(ctx, in.ID, auth.PermContent)
		if err != nil {
			return nil, err
		}
		ti, err := s.inst.AddMod(sv.ID, in.Body.Source, in.Body.Project, in.Body.Version, principal(ctx).User.ID)
		if err != nil {
			return nil, contentErr(err)
		}
		s.audit(ctx, "mod.add", sv.Slug+" ("+in.Body.Source+":"+in.Body.Project+")")
		return &taskOutput{Body: ti}, nil
	})

	huma.Register(s.API, huma.Operation{
		OperationID: "modUpdates", Method: http.MethodGet, Path: "/api/servers/{id}/mods/updates", Tags: []string{tagContent},
		Summary: "Mises à jour disponibles des mods ajoutés (hors modpack)",
	}, func(ctx context.Context, in *serverPath) (*struct {
		Body struct {
			Updates []install.ModUpdate `json:"updates"`
		}
	}, error) {
		sv, err := s.contentAccess(ctx, in.ID, auth.PermView)
		if err != nil {
			return nil, err
		}
		out := &struct {
			Body struct {
				Updates []install.ModUpdate `json:"updates"`
			}
		}{}
		if out.Body.Updates, err = s.inst.ModUpdates(ctx, sv.ID); err != nil {
			return nil, contentErr(err)
		}
		return out, nil
	})

	huma.Register(s.API, huma.Operation{
		OperationID: "updateMods", Method: http.MethodPost, Path: "/api/servers/{id}/mods/update", Tags: []string{tagContent},
		Summary: "Mettre à jour des mods", DefaultStatus: http.StatusAccepted, Description: "Liste vide = tous. Effectif au prochain démarrage.",
	}, func(ctx context.Context, in *struct {
		ServerID
		Body struct {
			Files []string `json:"files" maxItems:"500"`
		}
	}) (*taskOutput, error) {
		sv, err := s.contentAccess(ctx, in.ID, auth.PermContent)
		if err != nil {
			return nil, err
		}
		ti, err := s.inst.UpdateMods(sv.ID, in.Body.Files, principal(ctx).User.ID)
		if err != nil {
			return nil, contentErr(err)
		}
		s.audit(ctx, "mod.update", sv.Slug)
		return &taskOutput{Body: ti}, nil
	})

	huma.Register(s.API, huma.Operation{
		OperationID: "checkMods", Method: http.MethodGet, Path: "/api/servers/{id}/mods/check", Tags: []string{tagContent},
		Summary: "Dépendances manquantes des mods",
	}, func(ctx context.Context, in *serverPath) (*struct{ Body *install.ModCheck }, error) {
		sv, err := s.contentAccess(ctx, in.ID, auth.PermView)
		if err != nil {
			return nil, err
		}
		c, err := s.inst.CheckMods(ctx, sv.ID)
		if err != nil {
			return nil, contentErr(err)
		}
		return &struct{ Body *install.ModCheck }{Body: c}, nil
	})

	huma.Register(s.API, huma.Operation{
		OperationID: "uploadMod", Method: http.MethodPost, Path: "/api/servers/{id}/mods/upload", Tags: []string{tagContent},
		Summary: "Déposer un mod (fichier JAR)", MaxBodyBytes: maxUpload, BodyReadTimeout: time.Hour, DefaultStatus: http.StatusNoContent,
	}, func(ctx context.Context, in *struct {
		ServerID
		RawBody huma.MultipartFormFiles[struct {
			File huma.FormFile `form:"file" required:"true"`
		}]
	}) (*struct{}, error) {
		sv, err := s.contentAccess(ctx, in.ID, auth.PermContent)
		if err != nil {
			return nil, err
		}
		defer in.RawBody.Form.RemoveAll()
		f := in.RawBody.Data().File
		defer f.Close()
		if err := s.inst.UploadMod(ctx, sv.ID, f.Filename, f); err != nil {
			return nil, contentErr(err)
		}
		s.audit(ctx, "mod.upload", sv.Slug+" ("+f.Filename+")")
		return nil, nil
	})

	huma.Register(s.API, huma.Operation{
		OperationID: "depositPackFile", Method: http.MethodPost, Path: "/api/servers/{id}/pack/files", Tags: []string{tagContent},
		Summary:      "Déposer un fichier manquant du modpack",
		Description:  "Pour les fichiers que leur auteur interdit de télécharger automatiquement : le fichier est reconnu à son empreinte.",
		MaxBodyBytes: maxUpload, BodyReadTimeout: time.Hour,
	}, func(ctx context.Context, in *struct {
		ServerID
		RawBody huma.MultipartFormFiles[struct {
			File huma.FormFile `form:"file" required:"true"`
		}]
	}) (*struct{ Body ServerDTO }, error) {
		sv, err := s.contentAccess(ctx, in.ID, auth.PermContent)
		if err != nil {
			return nil, err
		}
		defer in.RawBody.Form.RemoveAll()
		f := in.RawBody.Data().File
		defer f.Close()
		cur, err := s.inst.Deposit(ctx, sv.ID, f)
		if err != nil {
			return nil, contentErr(err)
		}
		s.audit(ctx, "pack.deposit", sv.Slug+" ("+f.Filename+")")
		return &struct{ Body ServerDTO }{Body: s.dto(ctx, &cur)}, nil
	})

	type ModPath struct {
		ServerID
		File string `path:"file" minLength:"5" maxLength:"255"`
	}

	huma.Register(s.API, huma.Operation{
		OperationID: "setModEnabled", Method: http.MethodPut, Path: "/api/servers/{id}/mods/{file}/enabled", Tags: []string{tagContent},
		Summary: "Activer ou désactiver un mod", Description: "Renomme le fichier en .jar.disabled (ou l'inverse). Effectif au prochain démarrage.",
	}, func(ctx context.Context, in *struct {
		ModPath
		Body struct {
			Enabled bool `json:"enabled"`
		}
	}) (*struct{}, error) {
		sv, err := s.contentAccess(ctx, in.ID, auth.PermContent)
		if err != nil {
			return nil, err
		}
		if err := s.inst.SetEnabled(ctx, sv.ID, in.File, in.Body.Enabled); err != nil {
			return nil, contentErr(err)
		}
		s.audit(ctx, map[bool]string{true: "mod.enable", false: "mod.disable"}[in.Body.Enabled], sv.Slug+" ("+in.File+")")
		return nil, nil
	})

	huma.Register(s.API, huma.Operation{
		OperationID: "removeMod", Method: http.MethodDelete, Path: "/api/servers/{id}/mods/{file}", Tags: []string{tagContent},
		Summary: "Retirer un mod du serveur",
	}, func(ctx context.Context, in *ModPath) (*struct{}, error) {
		sv, err := s.contentAccess(ctx, in.ID, auth.PermContent)
		if err != nil {
			return nil, err
		}
		if err := s.inst.RemoveMod(ctx, sv.ID, in.File); err != nil {
			return nil, contentErr(err)
		}
		s.audit(ctx, "mod.remove", sv.Slug+" ("+in.File+")")
		return nil, nil
	})

	huma.Register(s.API, huma.Operation{
		OperationID: "serverTasks", Method: http.MethodGet, Path: "/api/servers/{id}/tasks", Tags: []string{tagContent},
		Summary: "Tâches récentes du serveur",
	}, func(ctx context.Context, in *serverPath) (*struct {
		Body struct {
			Tasks []tasks.Info `json:"tasks"`
		}
	}, error) {
		sv, err := s.contentAccess(ctx, in.ID, auth.PermView)
		if err != nil {
			return nil, err
		}
		list, err := s.tasks.Recent(ctx, sv.ID, 20)
		if err != nil {
			return nil, err
		}
		out := &struct {
			Body struct {
				Tasks []tasks.Info `json:"tasks"`
			}
		}{}
		out.Body.Tasks = list
		return out, nil
	})

	huma.Register(s.API, huma.Operation{
		OperationID: "cancelTask", Method: http.MethodPost, Path: "/api/tasks/{task}/cancel", Tags: []string{tagContent},
		Summary: "Annuler une tâche", DefaultStatus: http.StatusAccepted,
	}, func(ctx context.Context, in *struct {
		Task string `path:"task" minLength:"32" maxLength:"32" pattern:"^[0-9a-f]+$"`
	}) (*struct{}, error) {
		if err := s.needContent(); err != nil {
			return nil, err
		}
		ti, err := s.tasks.Get(ctx, in.Task)
		if err != nil {
			return nil, huma.Error404NotFound("Tâche introuvable.")
		}
		if _, err := s.contentAccess(ctx, ti.ServerID, auth.PermContent); err != nil {
			return nil, err
		}
		if err := s.tasks.Cancel(in.Task); err != nil {
			return nil, huma.Error409Conflict("Cette tâche est déjà terminée.")
		}
		return nil, nil
	})
}

func (s *Server) contentAccess(ctx context.Context, id string, need auth.Perm) (*store.Server, error) {
	if err := s.needContent(); err != nil {
		return nil, err
	}
	return s.access(ctx, id, need)
}
