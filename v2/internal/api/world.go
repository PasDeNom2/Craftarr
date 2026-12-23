package api

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/craftarr/craftarr/v2/internal/auth"
	"github.com/craftarr/craftarr/v2/internal/content"
	"github.com/craftarr/craftarr/v2/internal/install"
	"github.com/craftarr/craftarr/v2/internal/store"
	"github.com/craftarr/craftarr/v2/internal/world"
)

const tagWorld = "Monde"

// maxWorldUpload : taille maximale d'une archive de monde envoyée.
const maxWorldUpload = 16 << 30

func worldErr(err error) error {
	switch {
	case errors.Is(err, world.ErrNoWorld), errors.Is(err, content.ErrUnsafeArchive), errors.Is(err, world.ErrBadName),
		errors.Is(err, world.ErrPregenUnsupported), errors.Is(err, world.ErrBadPregen):
		return huma.Error422UnprocessableEntity(err.Error())
	case errors.Is(err, world.ErrNotFound), errors.Is(err, world.ErrNoWorldOn):
		return huma.Error404NotFound(err.Error())
	case errors.Is(err, world.ErrBusy):
		return huma.Error409Conflict(err.Error())
	}
	return actionErr(err)
}

func (s *Server) worldAccess(ctx context.Context, id string, need auth.Perm) (*store.Server, error) {
	if s.world == nil {
		return nil, huma.Error503ServiceUnavailable("Gestion du monde indisponible.")
	}
	return s.access(ctx, id, need)
}

type ProfilePath struct {
	ServerID
	Profile string `path:"profile" maxLength:"32" pattern:"^([0-9a-f]{32}|active)$" doc:"Identifiant du profil, ou « active » pour l'installation active"`
}

type PregenDTO struct {
	Enabled      bool     `json:"enabled"`
	Radius       int      `json:"radius" minimum:"100" maximum:"50000" doc:"Rayon en blocs autour du point d'apparition (0,0 pour le Nether et l'End)"`
	Worlds       []string `json:"worlds" minItems:"1" maxItems:"3" doc:"Dimensions : minecraft:overworld, minecraft:the_nether, minecraft:the_end"`
	PausePlayers bool     `json:"pausePlayers" doc:"Mettre en pause dès qu'un joueur est connecté"`
}

type PregenState struct {
	PregenDTO
	Supported  bool    `json:"supported" doc:"Chunky existe pour ce serveur (mod ou plugin)"`
	Status     string  `json:"status" enum:",installing,needs_restart,waiting,running,paused,done,error,unsupported"`
	Progress   float64 `json:"progress" doc:"0 à 100, toutes dimensions confondues"`
	WorldIndex int     `json:"worldIndex"`
	Chunks     int64   `json:"chunks,omitempty" doc:"Tronçons générés dans la dimension en cours"`
	Total      int64   `json:"total,omitempty" doc:"Tronçons à générer dans cette dimension"`
	Rate       float64 `json:"rate,omitempty" doc:"Tronçons par seconde"`
	ETA        string  `json:"eta,omitempty"`
	Message    string  `json:"message,omitempty"`
	UpdatedAt  int64   `json:"updatedAt,omitempty"`
}

func pregenState(p store.Pregen, srv *store.Server, l world.PregenLive) PregenState {
	return PregenState{
		Chunks: l.Chunks, Total: l.Total, Rate: l.Rate,
		PregenDTO: PregenDTO{Enabled: p.Enabled, Radius: p.Radius, Worlds: strings.Split(p.Worlds, ","), PausePlayers: p.PausePlayers},
		Supported: world.PregenSupported(srv), Status: p.Status, Progress: p.Progress, WorldIndex: p.WorldIndex, ETA: p.ETA,
		Message: p.Message, UpdatedAt: p.UpdatedAt,
	}
}

func (s *Server) registerWorld() {
	huma.Register(s.API, huma.Operation{
		OperationID: "importWorld", Method: http.MethodPost, Path: "/api/servers/{id}/world/import", Tags: []string{tagWorld},
		Summary: "Importer un monde (ZIP)",
		Description: "Le ZIP contient le dossier du monde ou son contenu (level.dat). Les dimensions séparées voisines (_nether, _the_end) " +
			"sont reprises. Une sauvegarde est faite avant ; le serveur est arrêté le temps de l'échange, puis relancé s'il tournait. 16 Gio au plus.",
		MaxBodyBytes: maxWorldUpload, BodyReadTimeout: 6 * time.Hour, DefaultStatus: http.StatusAccepted,
	}, func(ctx context.Context, in *struct {
		ServerID
		RawBody huma.MultipartFormFiles[struct {
			File huma.FormFile `form:"file" required:"true"`
		}]
	}) (*taskOutput, error) {
		sv, err := s.worldAccess(ctx, in.ID, auth.PermRestore)
		if err != nil {
			return nil, err
		}
		defer in.RawBody.Form.RemoveAll() // fichiers temporaires du formulaire
		f := in.RawBody.Data().File
		defer f.Close()
		dir := s.world.UploadDir()
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return nil, err
		}
		zipPath := filepath.Join(dir, store.NewID()+".zip")
		out, err := os.Create(zipPath)
		if err != nil {
			return nil, err
		}
		_, err = io.Copy(out, f)
		if cerr := out.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			os.Remove(zipPath)
			return nil, err
		}
		ti, err := s.world.ImportWorld(sv.ID, zipPath, principal(ctx).User.ID)
		if err != nil {
			return nil, worldErr(err)
		}
		s.audit(ctx, "world.import", sv.Slug)
		return &taskOutput{Body: ti}, nil
	})

	huma.Register(s.API, huma.Operation{
		OperationID: "downloadWorld", Method: http.MethodGet, Path: "/api/servers/{id}/world/download", Tags: []string{tagWorld},
		Summary:     "Télécharger le monde (ZIP)",
		Description: "Le monde principal et ses dimensions séparées. Un serveur en marche suspend ses écritures le temps d'une copie locale.",
	}, func(ctx context.Context, in *ServerID) (*huma.StreamResponse, error) {
		sv, err := s.worldAccess(ctx, in.ID, auth.PermFilesRead)
		if err != nil {
			return nil, err
		}
		if len(s.world.WorldDirs(sv.ID)) == 0 {
			return nil, huma.Error404NotFound(world.ErrNoWorldOn.Error())
		}
		s.audit(ctx, "world.download", sv.Slug)
		name := sv.Slug + "-monde-" + time.Now().Format("2006-01-02") + ".zip"
		return &huma.StreamResponse{Body: func(hc huma.Context) {
			hc.SetHeader("Content-Type", "application/zip")
			hc.SetHeader("Content-Disposition", `attachment; filename="`+name+`"`)
			hc.SetHeader("Cache-Control", "no-store")
			if err := s.world.DownloadWorld(hc.Context(), sv.ID, hc.BodyWriter()); err != nil {
				s.log.Warn("téléchargement du monde", "serveur", sv.ID, "err", err)
			}
		}}, nil
	})

	// ---- profils ----

	huma.Register(s.API, huma.Operation{
		OperationID: "listProfiles", Method: http.MethodGet, Path: "/api/servers/{id}/profiles", Tags: []string{tagWorld},
		Summary: "Profils d'installation", Description: "L'installation active d'abord (id « active »), puis les profils rangés.",
	}, func(ctx context.Context, in *ServerID) (*struct {
		Body struct {
			Profiles []world.ProfileView `json:"profiles"`
		}
	}, error) {
		sv, err := s.worldAccess(ctx, in.ID, auth.PermView)
		if err != nil {
			return nil, err
		}
		list, err := s.world.Profiles(ctx, sv.ID)
		if err != nil {
			return nil, worldErr(err)
		}
		out := &struct {
			Body struct {
				Profiles []world.ProfileView `json:"profiles"`
			}
		}{}
		out.Body.Profiles = list
		return out, nil
	})

	huma.Register(s.API, huma.Operation{
		OperationID: "createProfile", Method: http.MethodPost, Path: "/api/servers/{id}/profiles", Tags: []string{tagWorld},
		Summary: "Créer un profil",
		Description: "copy : range une copie de l'installation active (elle reste active). new : range l'installation active et en commence " +
			"une nouvelle, vide (monde neuf compris), d'un type donné ou avec un modpack.",
		DefaultStatus: http.StatusAccepted,
	}, func(ctx context.Context, in *struct {
		ServerID
		Body struct {
			Name      string `json:"name" minLength:"1" maxLength:"48"`
			Mode      string `json:"mode" enum:"copy,new"`
			Kind      string `json:"kind,omitempty" enum:"vanilla,paper,purpur,fabric,forge,neoforge,modpack"`
			MCVersion string `json:"mcVersion,omitempty" maxLength:"32" pattern:"^[0-9A-Za-z._-]*$"`
			Source    string `json:"source,omitempty" pattern:"^(modrinth|curseforge|src_[0-9a-f]{12})?$"`
			Project   string `json:"project,omitempty" maxLength:"64"`
			Version   string `json:"version,omitempty" maxLength:"64" doc:"Vide : dernière version"`
		}
	}) (*taskOutput, error) {
		sv, err := s.worldAccess(ctx, in.ID, auth.PermContent)
		if err != nil {
			return nil, err
		}
		b := in.Body
		by := principal(ctx).User.ID
		var ti taskOutput
		if b.Mode == "copy" {
			ti.Body, err = s.world.SaveProfile(sv.ID, b.Name, by)
		} else {
			if b.Kind == "" {
				return nil, huma.Error422UnprocessableEntity("Type d'installation manquant.")
			}
			if s.versions != nil {
				if b.MCVersion, err = s.versions.Resolve(ctx, b.Kind, b.MCVersion); err != nil {
					return nil, versionErr(err)
				}
			}
			ti.Body, err = s.world.NewProfile(sv.ID, b.Name, world.NewSpec{Kind: b.Kind, MCVersion: b.MCVersion, Source: b.Source,
				Project: b.Project, Version: b.Version}, by)
		}
		if err != nil {
			if errors.Is(err, install.ErrBadSource) {
				return nil, contentErr(err)
			}
			return nil, worldErr(err)
		}
		s.audit(ctx, "profile.create", sv.Slug+" "+b.Name)
		return &ti, nil
	})

	huma.Register(s.API, huma.Operation{
		OperationID: "activateProfile", Method: http.MethodPost, Path: "/api/servers/{id}/profiles/{profile}/activate", Tags: []string{tagWorld},
		Summary:       "Activer un profil",
		Description:   "L'installation active est rangée en profil. Le serveur est arrêté le temps de l'échange, puis relancé s'il tournait.",
		DefaultStatus: http.StatusAccepted,
	}, func(ctx context.Context, in *ProfilePath) (*taskOutput, error) {
		sv, err := s.worldAccess(ctx, in.ID, auth.PermContent)
		if err != nil {
			return nil, err
		}
		if in.Profile == world.ActiveID {
			return nil, huma.Error409Conflict("Ce profil est déjà actif.")
		}
		ti, err := s.world.SwitchProfile(sv.ID, in.Profile, principal(ctx).User.ID)
		if err != nil {
			return nil, worldErr(err)
		}
		s.audit(ctx, "profile.switch", sv.Slug)
		return &taskOutput{Body: ti}, nil
	})

	huma.Register(s.API, huma.Operation{
		OperationID: "renameProfile", Method: http.MethodPatch, Path: "/api/servers/{id}/profiles/{profile}", Tags: []string{tagWorld},
		Summary: "Renommer un profil", DefaultStatus: http.StatusNoContent,
	}, func(ctx context.Context, in *struct {
		ProfilePath
		Body struct {
			Name string `json:"name" minLength:"1" maxLength:"48"`
		}
	}) (*struct{}, error) {
		sv, err := s.worldAccess(ctx, in.ID, auth.PermContent)
		if err != nil {
			return nil, err
		}
		if err := s.world.RenameProfile(ctx, sv.ID, in.Profile, in.Body.Name); err != nil {
			return nil, worldErr(err)
		}
		return nil, nil
	})

	huma.Register(s.API, huma.Operation{
		OperationID: "deleteProfile", Method: http.MethodDelete, Path: "/api/servers/{id}/profiles/{profile}", Tags: []string{tagWorld},
		Summary: "Supprimer un profil rangé (définitif)", DefaultStatus: http.StatusNoContent,
	}, func(ctx context.Context, in *ProfilePath) (*struct{}, error) {
		sv, err := s.worldAccess(ctx, in.ID, auth.PermAdmin)
		if err != nil {
			return nil, err
		}
		if err := s.world.DeleteProfile(ctx, sv.ID, in.Profile); err != nil {
			if !errors.Is(err, world.ErrNotFound) && !errors.Is(err, world.ErrBusy) {
				return nil, huma.Error409Conflict(err.Error())
			}
			return nil, worldErr(err)
		}
		s.audit(ctx, "profile.delete", sv.Slug)
		return nil, nil
	})

	// ---- prégénération ----

	huma.Register(s.API, huma.Operation{
		OperationID: "getPregen", Method: http.MethodGet, Path: "/api/servers/{id}/pregen", Tags: []string{tagWorld},
		Summary: "Prégénération du monde (Chunky) : réglages et progression",
	}, func(ctx context.Context, in *ServerID) (*struct{ Body PregenState }, error) {
		sv, err := s.worldAccess(ctx, in.ID, auth.PermView)
		if err != nil {
			return nil, err
		}
		p, err := s.store.PregenOf(ctx, sv.ID)
		if err != nil {
			return nil, err
		}
		cur, err := s.mgr.Server(sv.ID)
		if err != nil {
			return nil, actionErr(err)
		}
		return &struct{ Body PregenState }{Body: pregenState(p, &cur, s.world.Live(sv.ID))}, nil
	})

	huma.Register(s.API, huma.Operation{
		OperationID: "setPregen", Method: http.MethodPut, Path: "/api/servers/{id}/pregen", Tags: []string{tagWorld},
		Summary: "Régler la prégénération",
		Description: "À l'activation, Chunky est installé depuis Modrinth (version compatible) ; un redémarrage le charge. Changer le rayon " +
			"ou les dimensions recommence la prégénération.",
	}, func(ctx context.Context, in *struct {
		ServerID
		Body PregenDTO
	}) (*struct{ Body PregenState }, error) {
		sv, err := s.worldAccess(ctx, in.ID, auth.PermSettings)
		if err != nil {
			return nil, err
		}
		worlds, err := world.NormalizeWorlds(in.Body.Worlds)
		if err != nil {
			return nil, worldErr(err)
		}
		p, err := s.world.SetPregen(ctx, sv.ID, in.Body.Enabled, in.Body.Radius, worlds, in.Body.PausePlayers)
		if err != nil {
			return nil, worldErr(err)
		}
		s.audit(ctx, "pregen.update", sv.Slug)
		cur, _ := s.mgr.Server(sv.ID)
		return &struct{ Body PregenState }{Body: pregenState(p, &cur, s.world.Live(sv.ID))}, nil
	})
}
