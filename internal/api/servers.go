package api

import (
	"context"
	"errors"
	"hash/fnv"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/danielgtaylor/huma/v2"

	"github.com/craftarr/craftarr/v2/internal/auth"
	"github.com/craftarr/craftarr/v2/internal/install"
	"github.com/craftarr/craftarr/v2/internal/router"
	"github.com/craftarr/craftarr/v2/internal/servers"
	"github.com/craftarr/craftarr/v2/internal/store"
)

// ServerDTO : serveur et son état courant.
type ServerDTO struct {
	ID        string         `json:"id"`
	Slug      string         `json:"slug"`
	Name      string         `json:"name"`
	Kind      string         `json:"kind" enum:"vanilla,paper,fabric,purpur,forge,neoforge,modpack"`
	MCVersion string         `json:"mcVersion" doc:"Version de Minecraft ; vide = dernière version publiée"`
	RAMMB     int            `json:"ramMb"`
	Port      int            `json:"port"`
	Biome     string         `json:"biome"`
	Tech      string         `json:"tech"`
	CreatedAt int64          `json:"createdAt"`
	Status    servers.Status `json:"status"`
	Pack      *PackDTO       `json:"pack,omitempty" doc:"Modpack installé"`
	Address   string         `json:"address,omitempty" doc:"Adresse par sous-domaine, si le routeur est actif"`
	Loader    string         `json:"loader" doc:"Loader des mods (fabric, forge, neoforge, quilt, paper) ; vide = pas de mods"`
	Extras    ExtrasDTO      `json:"extras" doc:"Réglages propres à Craftarr"`
	Perms     []string       `json:"perms" doc:"Droits de l'utilisateur sur ce serveur, en plus de la lecture"`
}

// ExtrasDTO : modules, veille et mises à jour.
type ExtrasDTO struct {
	Subdomain    string              `json:"subdomain"`
	SleepMode    string              `json:"sleepMode" enum:",pause,stop"`
	SleepMinutes int                 `json:"sleepMinutes"`
	MapPort      int                 `json:"mapPort" doc:"Carte en ligne ; 0 = désactivée"`
	BedrockPort  int                 `json:"bedrockPort" doc:"Joueurs Bedrock (TCP et UDP) ; 0 = désactivé"`
	BedrockHosts string              `json:"bedrockHosts" doc:"Adresses annoncées aux joueurs Bedrock"`
	Floodgate    bool                `json:"floodgate"`
	VoicePort    int                 `json:"voicePort" doc:"Discussion vocale (UDP) ; 0 = désactivée"`
	AutoUpdate   bool                `json:"autoUpdate"`
	RemovedMods  []string            `json:"removedMods" doc:"Mods du modpack que l'utilisateur a retirés"`
	Missing      *store.MissingFiles `json:"missing,omitempty" doc:"Fichiers à déposer pour terminer l'installation du modpack"`
}

func extrasDTO(e store.Extras) ExtrasDTO {
	d := ExtrasDTO(e)
	if d.RemovedMods == nil {
		d.RemovedMods = []string{}
	}
	return d
}

type PackDTO struct {
	Source        string `json:"source"`
	ProjectID     string `json:"projectId"`
	VersionID     string `json:"versionId"`
	Name          string `json:"name"`
	VersionName   string `json:"versionName"`
	Loader        string `json:"loader"`
	LoaderVersion string `json:"loaderVersion"`
}

// perms : droits de l'utilisateur sur un serveur (tous pour un administrateur) ; ok = false sans accès.
func (s *Server) perms(ctx context.Context, id string) (auth.Perm, bool, error) {
	p := principal(ctx)
	if !p.keyAllows(id) {
		return 0, false, nil
	}
	if p.User.Role == "admin" {
		return auth.PermAll, true, nil
	}
	v, ok, err := s.store.ServerPerms(ctx, p.User.ID, id)
	return auth.Perm(v), ok, err
}

func (s *Server) dto(ctx context.Context, sv *store.Server) ServerDTO {
	st, err := s.mgr.Status(sv.ID)
	if err != nil {
		st = servers.Status{ID: sv.ID, State: servers.Error, Detail: "État inconnu."}
	}
	pm, _, _ := s.perms(ctx, sv.ID)
	d := ServerDTO{Perms: pm.Names(), ID: sv.ID, Slug: sv.Slug, Name: sv.Name, Kind: sv.Kind, MCVersion: sv.MCVersion, RAMMB: sv.RAMMB,
		Port: sv.Port, Biome: sv.CoverBiome, Tech: sv.CoverTech, CreatedAt: sv.CreatedAt, Status: st, Loader: install.Loader(sv), Extras: extrasDTO(sv.Extras)}
	if c, err := s.store.Router(ctx); err == nil {
		d.Address = router.Address(c, sv)
	}
	if p := sv.Pack; p.ProjectID != "" {
		d.Pack = &PackDTO{Source: p.Source, ProjectID: p.ProjectID, VersionID: p.VersionID, Name: p.Name, VersionName: p.VersionName,
			Loader: p.Loader, LoaderVersion: p.LoaderVersion}
	}
	return d
}

type serverPath struct {
	ID string `path:"id" minLength:"32" maxLength:"32" pattern:"^[0-9a-f]+$"`
}

type serverOutput struct{ Body ServerDTO }

type statusOutput struct{ Body servers.Status }

type createServerInput struct {
	Body struct {
		Name      string            `json:"name" minLength:"1" maxLength:"48" doc:"Nom affiché"`
		Kind      string            `json:"kind" enum:"vanilla,paper,purpur,fabric,forge,neoforge"`
		MCVersion string            `json:"mcVersion,omitempty" maxLength:"32" pattern:"^([0-9]+\\.[0-9]+(\\.[0-9]+)?)?$" doc:"Vide = dernière version"`
		RAMMB     int               `json:"ramMb" minimum:"1024" maximum:"65536" multipleOf:"256"`
		Port      int               `json:"port,omitempty" minimum:"0" maximum:"65535" doc:"0 = premier port libre à partir de 25565"`
		Start     bool              `json:"start,omitempty" doc:"Démarrer dès que le serveur est prêt"`
		Biome     string            `json:"biome,omitempty" enum:"plains,jungle,desert,nether,ocean,snow,end" doc:"Pochette : paysage (vide = tiré du nom)"`
		Tech      string            `json:"tech,omitempty" enum:"halftone,dither,scanline,hatch,riso" doc:"Pochette : technique d'impression (vide = tirée du nom)"`
		Settings  map[string]string `json:"settings,omitempty" doc:"Réglages de jeu de départ (graine, liste blanche…)"`
	}
}

type commandInput struct {
	ID   string `path:"id" minLength:"32" maxLength:"32" pattern:"^[0-9a-f]+$"`
	Body struct {
		Command string `json:"command" minLength:"1" maxLength:"1446"`
	}
}

type commandOutput struct {
	Body struct {
		Output string `json:"output"`
	}
}

const tagServers = "Serveurs"

var (
	coverBiomes = []string{"plains", "jungle", "desert", "nether", "ocean", "snow", "end"}
	coverTechs  = []string{"halftone", "dither", "scanline", "hatch", "riso"}
)

// errNoDocker : le gestionnaire n'est pas branché (commande openapi, tests de l'authentification).
var errNoDocker = huma.Error503ServiceUnavailable("Gestion des serveurs indisponible.")

// versionErr : version de Minecraft absente chez ce loader (422), ou liste injoignable (502).
func versionErr(err error) error {
	if errors.Is(err, servers.ErrNoLoaderVersion) {
		return huma.Error422UnprocessableEntity("Ce type de serveur n'existe pas pour cette version de Minecraft.")
	}
	return huma.Error502BadGateway(err.Error())
}

// access vérifie la session et le droit sur le serveur ; un serveur invisible répond 404 (pas 403),
// pour ne pas révéler son existence.
func (s *Server) access(ctx context.Context, id string, need auth.Perm) (*store.Server, error) {
	if s.mgr == nil {
		return nil, errNoDocker
	}
	have, ok, err := s.perms(ctx, id)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, huma.Error404NotFound("Serveur introuvable.")
	}
	if need == auth.PermAdmin && !principal(ctx).admin() {
		return nil, huma.Error403Forbidden("Réservé aux administrateurs.")
	}
	if need != auth.PermAdmin && !have.Has(need) {
		return nil, huma.Error403Forbidden("Vous n'avez pas ce droit sur ce serveur (" + strings.Join((need&^have).Names(), ", ") + ").")
	}
	sv, err := s.store.ServerByID(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return nil, huma.Error404NotFound("Serveur introuvable.")
	}
	return sv, err
}

// actionErr traduit les erreurs du gestionnaire en réponses HTTP.
func actionErr(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, servers.ErrBusy):
		return huma.Error409Conflict(err.Error())
	case errors.Is(err, servers.ErrNotRunning), errors.Is(err, servers.ErrNoPack):
		return huma.Error409Conflict(err.Error())
	case errors.Is(err, servers.ErrPortBusy):
		return huma.Error409Conflict("Démarrage impossible : " + err.Error())
	case errors.Is(err, servers.ErrNotFound):
		return huma.Error404NotFound("Serveur introuvable.")
	}
	return huma.Error502BadGateway(err.Error())
}

func (s *Server) audit(ctx context.Context, action, target string) {
	p := principal(ctx)
	ip := ""
	if r := httpReq(ctx); r != nil {
		ip = s.clientIP(r)
	}
	s.store.Audit(ctx, store.AuditEntry{UserID: p.User.ID, Actor: actor(p), Action: action, Target: target, IP: ip})
}

// actor : auteur affiché dans le journal (« alix », ou « alix · clé ci » pour une clé d'API).
func actor(p *Principal) string {
	if p.Key != nil {
		return p.User.Username + " · clé " + p.Key.Name
	}
	return p.User.Username
}

var errPortBusy = huma.Error409Conflict("Ce port est déjà utilisé par un autre programme de la machine : choisissez-en un autre.")

// create enregistre un serveur. Port 0 : le premier que personne n'utilise sur la machine.
func (s *Server) create(ctx context.Context, sv *store.Server) (err error) {
	if err := s.checkPorts(ctx, sv); err != nil {
		return err
	}
	s.creating.Lock() // deux créations simultanées ne choisissent pas le même port
	defer s.creating.Unlock()
	if sv.Port == 0 {
		if sv.Port, err = s.mgr.FreePort(ctx, 25565); err != nil {
			return err
		}
	} else if s.mgr.PortBusy(ctx, sv.Port) {
		return errPortBusy
	}
	if err = s.store.CreateServer(ctx, sv); errors.Is(err, store.ErrPortTaken) {
		return huma.Error409Conflict("Ce port est déjà utilisé par un autre serveur.")
	}
	return err
}

// checkPorts refuse un port de jeu ou de module réservé par Craftarr (routeur).
func (s *Server) checkPorts(ctx context.Context, sv *store.Server) error {
	for _, p := range append(sv.Extras.Ports(), sv.Port) {
		if p != 0 && p < 1024 {
			return huma.Error422UnprocessableEntity("Port : 1024 minimum (ou 0 pour le choisir automatiquement).")
		}
	}
	return nil
}

func (s *Server) registerServers() {
	huma.Register(s.API, huma.Operation{
		OperationID: "listServers", Method: http.MethodGet, Path: "/api/servers", Tags: []string{tagServers},
		Summary: "Serveurs visibles par l'utilisateur, avec leur état",
	}, func(ctx context.Context, _ *struct{}) (*struct {
		Body struct {
			Servers     []ServerDTO `json:"servers"`
			DockerError string      `json:"dockerError,omitempty" doc:"Présent si Docker est injoignable"`
		}
	}, error) {
		if s.mgr == nil {
			return nil, errNoDocker
		}
		list, err := s.store.ListServers(ctx)
		if err != nil {
			return nil, err
		}
		out := &struct {
			Body struct {
				Servers     []ServerDTO `json:"servers"`
				DockerError string      `json:"dockerError,omitempty" doc:"Présent si Docker est injoignable"`
			}
		}{}
		out.Body.Servers = []ServerDTO{}
		for _, sv := range list {
			if _, ok, err := s.perms(ctx, sv.ID); err != nil {
				return nil, err
			} else if ok {
				out.Body.Servers = append(out.Body.Servers, s.dto(ctx, sv))
			}
		}
		out.Body.DockerError = s.mgr.DockerError()
		return out, nil
	})

	huma.Register(s.API, huma.Operation{
		OperationID: "getServer", Method: http.MethodGet, Path: "/api/servers/{id}", Tags: []string{tagServers},
		Summary: "Un serveur et son état",
	}, func(ctx context.Context, in *serverPath) (*serverOutput, error) {
		sv, err := s.access(ctx, in.ID, auth.PermView)
		if err != nil {
			return nil, err
		}
		return &serverOutput{Body: s.dto(ctx, sv)}, nil
	})

	huma.Register(s.API, huma.Operation{
		OperationID: "createServer", Method: http.MethodPost, Path: "/api/servers", Tags: []string{tagServers},
		Summary: "Créer un serveur", DefaultStatus: http.StatusAccepted,
		Description: "Répond immédiatement ; la préparation (image Java, conteneur) se suit par l'état du serveur (WebSocket).",
	}, func(ctx context.Context, in *createServerInput) (*serverOutput, error) {
		if s.mgr == nil {
			return nil, errNoDocker
		}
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
		sv := &store.Server{Name: strings.TrimSpace(b.Name), Kind: b.Kind, MCVersion: b.MCVersion, RAMMB: b.RAMMB, Port: b.Port, CoverBiome: b.Biome, CoverTech: b.Tech}
		if sv.CoverBiome == "" || sv.CoverTech == "" { // pochette tirée du nom : deux serveurs se distinguent d'un coup d'œil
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
		if sv.Name == "" {
			return nil, huma.Error422UnprocessableEntity("Le nom est obligatoire.")
		}
		if !servers.SupportedKind(sv.Kind) {
			return nil, huma.Error422UnprocessableEntity("Type de serveur non pris en charge.")
		}
		var err error
		if s.versions != nil {
			if sv.MCVersion, err = s.versions.Resolve(ctx, sv.Kind, sv.MCVersion); err != nil {
				return nil, versionErr(err)
			}
		}
		if sv.Settings, err = servers.ValidateSettings(b.Settings); err != nil {
			return nil, huma.Error422UnprocessableEntity(err.Error())
		}
		if err := s.create(ctx, sv); err != nil {
			return nil, err
		}
		s.mgr.Add(sv, b.Start)
		s.router.Kick()
		s.audit(ctx, "server.create", sv.Slug)
		return &serverOutput{Body: s.dto(ctx, sv)}, nil
	})

	type action struct {
		id, path, summary string
		need              auth.Perm
		run               func(context.Context, string) error
	}
	for _, a := range []action{
		{"startServer", "start", "Démarrer", auth.PermControl, func(ctx context.Context, id string) error { return s.mgr.Start(ctx, id) }},
		{"stopServer", "stop", "Arrêter proprement (sauvegarde du monde)", auth.PermControl, func(ctx context.Context, id string) error { return s.mgr.Stop(ctx, id) }},
		{"killServer", "kill", "Forcer l'arrêt (le monde n'est pas sauvegardé)", auth.PermControl, func(ctx context.Context, id string) error { return s.mgr.Kill(ctx, id) }},
		{"restartServer", "restart", "Redémarrer", auth.PermControl, func(ctx context.Context, id string) error { return s.mgr.Restart(ctx, id) }},
	} {
		huma.Register(s.API, huma.Operation{
			OperationID: a.id, Method: http.MethodPost, Path: "/api/servers/{id}/" + a.path, Tags: []string{tagServers},
			Summary: a.summary, DefaultStatus: http.StatusAccepted,
		}, func(ctx context.Context, in *serverPath) (*statusOutput, error) {
			sv, err := s.access(ctx, in.ID, a.need)
			if err != nil {
				return nil, err
			}
			// le démarrage peut télécharger une image : il continue même si le client se déconnecte
			if err := a.run(context.WithoutCancel(ctx), in.ID); err != nil {
				return nil, actionErr(err)
			}
			s.audit(ctx, "server."+a.path, sv.Slug)
			st, _ := s.mgr.Status(in.ID)
			return &statusOutput{Body: st}, nil
		})
	}

	huma.Register(s.API, huma.Operation{
		OperationID: "deleteServer", Method: http.MethodDelete, Path: "/api/servers/{id}", Tags: []string{tagServers},
		Summary: "Supprimer un serveur", DefaultStatus: http.StatusAccepted,
		Description: "Arrête proprement le serveur et supprime son conteneur. Ses fichiers et ses sauvegardes restent sur le disque, sauf demande contraire.",
	}, func(ctx context.Context, in *struct {
		ServerID
		Files   bool `query:"files" doc:"Effacer aussi ses fichiers (monde compris), définitivement"`
		Backups bool `query:"backups" doc:"Effacer aussi ses sauvegardes, définitivement"`
	}) (*struct{}, error) {
		sv, err := s.access(ctx, in.ID, auth.PermAdmin)
		if err != nil {
			return nil, err
		}
		if err := s.mgr.Delete(ctx, in.ID, func(ctx context.Context) {
			if in.Files {
				if err := os.RemoveAll(filepath.Join(s.cfg.DataDir, "servers", sv.ID)); err != nil {
					s.log.Error("fichiers d'un serveur supprimé", "serveur", sv.Name, "err", err)
				}
			}
			if in.Backups && s.backups != nil {
				if err := s.backups.DeleteAll(ctx, sv.ID); err != nil {
					s.log.Error("sauvegardes d'un serveur supprimé", "serveur", sv.Name, "err", err)
				}
			}
		}); err != nil {
			return nil, actionErr(err)
		}
		what := sv.Slug
		if in.Files {
			what += " + fichiers"
		}
		if in.Backups {
			what += " + sauvegardes"
		}
		s.audit(ctx, "server.delete", what)
		return nil, nil
	})

	huma.Register(s.API, huma.Operation{
		OperationID: "serverCommand", Method: http.MethodPost, Path: "/api/servers/{id}/command", Tags: []string{tagServers},
		Summary: "Envoyer une commande à la console (RCON)",
	}, func(ctx context.Context, in *commandInput) (*commandOutput, error) {
		sv, err := s.access(ctx, in.ID, auth.PermConsole)
		if err != nil {
			return nil, err
		}
		p := principal(ctx)
		out, err := s.mgr.Command(in.ID, p.User.Username, in.Body.Command)
		if err != nil {
			return nil, actionErr(err)
		}
		s.store.Audit(ctx, store.AuditEntry{UserID: p.User.ID, Actor: actor(p), Action: "server.command", Target: sv.Slug, Detail: quote(in.Body.Command)})
		res := &commandOutput{}
		res.Body.Output = out
		return res, nil
	})

	huma.Register(s.API, huma.Operation{
		OperationID: "minecraftVersions", Method: http.MethodGet, Path: "/api/minecraft/versions", Tags: []string{tagServers},
		Summary: "Versions publiées de Minecraft (manifeste Mojang, mis en cache une heure)",
	}, func(ctx context.Context, in *struct {
		Loader string `query:"loader" enum:"forge,neoforge," doc:"Seulement les versions que ce loader prend en charge"`
	}) (*struct {
		Body struct {
			Versions []servers.Version `json:"versions"`
		}
	}, error) {
		if s.versions == nil {
			return nil, errNoDocker
		}
		list, err := s.versions.ForKind(ctx, in.Loader)
		if err != nil {
			return nil, huma.Error502BadGateway(err.Error())
		}
		out := &struct {
			Body struct {
				Versions []servers.Version `json:"versions"`
			}
		}{}
		out.Body.Versions = list
		return out, nil
	})

	huma.Register(s.API, huma.Operation{
		OperationID: "host", Method: http.MethodGet, Path: "/api/host", Tags: []string{tagServers},
		Summary: "La machine vue par Docker : version, cœurs, mémoire",
	}, func(ctx context.Context, _ *struct{}) (*struct{ Body servers.HostInfo }, error) {
		if s.mgr == nil {
			return nil, errNoDocker
		}
		h, err := s.mgr.Host(ctx)
		h.TZ = s.cfg.TZ
		if err != nil {
			return nil, huma.Error503ServiceUnavailable("Docker injoignable : " + err.Error())
		}
		return &struct{ Body servers.HostInfo }{Body: h}, nil
	})
}
