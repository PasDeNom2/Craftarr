package api

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/danielgtaylor/huma/v2"

	"github.com/craftarr/craftarr/v2/internal/auth"
	"github.com/craftarr/craftarr/v2/internal/router"
	"github.com/craftarr/craftarr/v2/internal/servers"
	"github.com/craftarr/craftarr/v2/internal/store"
)

type SettingsView struct {
	Fields    []servers.Setting `json:"schema"` // pas « Schema » : Huma ajoute déjà un champ $schema
	Values    map[string]string `json:"values" doc:"Réglages définis dans Craftarr (appliqués à chaque démarrage)"`
	Effective map[string]string `json:"effective" doc:"Valeurs actuelles de server.properties"`
}

type UpdateServerInput struct {
	ServerID
	Body struct {
		Name         *string           `json:"name,omitempty" minLength:"1" maxLength:"48"`
		RAMMB        *int              `json:"ramMb,omitempty" minimum:"1024" maximum:"65536" multipleOf:"256"`
		Port         *int              `json:"port,omitempty" minimum:"1024" maximum:"65535" doc:"Port publié sur la machine (administrateur)"`
		Biome        *string           `json:"biome,omitempty" enum:"plains,jungle,desert,nether,ocean,snow,end"`
		Tech         *string           `json:"tech,omitempty" enum:"halftone,dither,scanline,hatch,riso"`
		Subdomain    *string           `json:"subdomain,omitempty" maxLength:"63" doc:"Vide : nom court du serveur"`
		SleepMode    *string           `json:"sleepMode,omitempty" enum:",pause,stop" doc:"Sans joueurs : figer Java (réveil immédiat) ou arrêter le serveur"`
		SleepMinutes *int              `json:"sleepMinutes,omitempty" minimum:"1" maximum:"1440"`
		AutoUpdate   *bool             `json:"autoUpdate,omitempty" doc:"Mettre à jour le modpack tout seul quand personne ne joue"`
		Settings     map[string]string `json:"settings,omitempty" doc:"Réglages à changer ; une valeur vide rend la main à server.properties"`
	}
}

// readProperties lit server.properties (clés connues de Craftarr seulement).
func readProperties(dir string) map[string]string {
	out := map[string]string{}
	b, err := os.ReadFile(filepath.Join(dir, "server.properties"))
	if err != nil {
		return out
	}
	for _, l := range strings.Split(string(b), "\n") {
		l = strings.TrimSpace(l)
		if l == "" || l[0] == '#' {
			continue
		}
		k, v, ok := strings.Cut(l, "=")
		if !ok {
			continue
		}
		k = strings.TrimSpace(k)
		if slices.ContainsFunc(servers.Settings, func(s servers.Setting) bool { return s.Key == k }) {
			out[k] = unescapeProp(strings.TrimSpace(v))
		}
	}
	return out
}

// unescapeProp : server.properties est un fichier Java .properties (\uXXXX, \:, \=…).
func unescapeProp(v string) string {
	if !strings.Contains(v, `\`) {
		return v
	}
	var b strings.Builder
	rs := []rune(v)
	for i := 0; i < len(rs); i++ {
		if rs[i] != '\\' || i+1 >= len(rs) {
			b.WriteRune(rs[i])
			continue
		}
		i++
		switch rs[i] {
		case 'u':
			if i+4 < len(rs) {
				var n rune
				ok := true
				for _, c := range rs[i+1 : i+5] {
					n <<= 4
					switch {
					case c >= '0' && c <= '9':
						n |= c - '0'
					case c >= 'a' && c <= 'f':
						n |= c - 'a' + 10
					case c >= 'A' && c <= 'F':
						n |= c - 'A' + 10
					default:
						ok = false
					}
				}
				if ok {
					b.WriteRune(n)
					i += 4
					continue
				}
			}
			b.WriteRune('u')
		case 'n':
			b.WriteRune('\n')
		case 't':
			b.WriteRune('\t')
		default:
			b.WriteRune(rs[i])
		}
	}
	return b.String()
}

func (s *Server) registerSettings() {
	huma.Register(s.API, huma.Operation{
		OperationID: "getSettings", Method: http.MethodGet, Path: "/api/servers/{id}/settings", Tags: []string{tagServers},
		Summary: "Réglages de jeu : schéma, valeurs définies et valeurs actuelles",
	}, func(ctx context.Context, in *ServerID) (*struct{ Body SettingsView }, error) {
		sv, err := s.access(ctx, in.ID, auth.PermView)
		if err != nil {
			return nil, err
		}
		v := SettingsView{Fields: servers.Settings, Values: sv.Settings, Effective: readProperties(s.mgr.ServerDir(sv.ID))}
		if v.Values == nil {
			v.Values = map[string]string{}
		}
		return &struct{ Body SettingsView }{Body: v}, nil
	})

	huma.Register(s.API, huma.Operation{
		OperationID: "updateServer", Method: http.MethodPatch, Path: "/api/servers/{id}", Tags: []string{tagServers},
		Summary:     "Modifier un serveur",
		Description: "Nom, mémoire, pochette et réglages de jeu. Les changements qui touchent le conteneur s'appliquent au prochain démarrage (status.restartNeeded).",
	}, func(ctx context.Context, in *UpdateServerInput) (*serverOutput, error) {
		sv, err := s.access(ctx, in.ID, auth.PermSettings)
		if err != nil {
			return nil, err
		}
		b := in.Body
		// la mémoire engage les ressources de l'hôte : réservée aux administrateurs
		if b.RAMMB != nil && *b.RAMMB != sv.RAMMB && !principal(ctx).admin() {
			return nil, huma.Error403Forbidden("Seul un administrateur peut changer la mémoire allouée.")
		}
		if b.Port != nil && *b.Port != sv.Port && !principal(ctx).admin() {
			return nil, huma.Error403Forbidden("Seul un administrateur peut changer le port.")
		}
		if b.Port != nil && *b.Port != sv.Port && s.mgr.PortBusy(ctx, *b.Port) {
			return nil, errPortBusy
		}
		set, unset := map[string]string{}, []string{}
		for k, v := range b.Settings {
			if strings.TrimSpace(v) == "" {
				unset = append(unset, k)
			} else {
				set[k] = v
			}
		}
		valid, err := servers.ValidateSettings(set)
		if err != nil {
			return nil, huma.Error422UnprocessableEntity(err.Error())
		}
		for _, k := range unset {
			if _, err := servers.ValidateSettings(map[string]string{k: "x"}); err != nil && strings.HasPrefix(err.Error(), "réglage inconnu") {
				return nil, huma.Error422UnprocessableEntity(err.Error())
			}
		}
		_, err = s.mgr.Update(ctx, sv.ID, func(n *store.Server) error {
			if b.Name != nil {
				name := strings.TrimSpace(*b.Name)
				if name == "" {
					return huma.Error422UnprocessableEntity("Le nom est obligatoire.")
				}
				n.Name = name
			}
			if b.RAMMB != nil {
				n.RAMMB = *b.RAMMB
			}
			if b.Port != nil && *b.Port != n.Port {
				n.Port = *b.Port
				if err := s.checkPorts(ctx, n); err != nil {
					return err
				}
			}
			if b.Subdomain != nil && *b.Subdomain != n.Extras.Subdomain {
				if *b.Subdomain != "" && !router.ValidHost(*b.Subdomain) {
					return huma.Error422UnprocessableEntity("Sous-domaine : lettres minuscules, chiffres et tirets (63 au plus).")
				}
				n.Extras.Subdomain = *b.Subdomain
				list, err := s.store.ListServers(ctx)
				if err != nil {
					return err
				}
				for _, o := range list {
					if o.ID != n.ID && router.Host(o) == router.Host(n) {
						return huma.Error409Conflict("Ce sous-domaine est déjà celui de " + o.Name + ".")
					}
				}
			}
			if b.SleepMode != nil {
				n.Extras.SleepMode = *b.SleepMode
			}
			if b.SleepMinutes != nil {
				n.Extras.SleepMinutes = *b.SleepMinutes
			}
			if b.AutoUpdate != nil {
				n.Extras.AutoUpdate = *b.AutoUpdate
			}
			if b.Biome != nil {
				n.CoverBiome = *b.Biome
			}
			if b.Tech != nil {
				n.CoverTech = *b.Tech
			}
			if n.Settings == nil {
				n.Settings = map[string]string{}
			}
			for k, v := range valid {
				n.Settings[k] = v
			}
			for _, k := range unset {
				delete(n.Settings, k)
			}
			return nil
		})
		if err != nil {
			if he, ok := err.(huma.StatusError); ok {
				return nil, he
			}
			if errors.Is(err, store.ErrPortTaken) {
				return nil, huma.Error409Conflict("Ce port est déjà utilisé par un autre serveur, un module ou le routeur.")
			}
			return nil, actionErr(err)
		}
		next, err := s.store.ServerByID(ctx, sv.ID)
		if err != nil {
			return nil, err
		}
		s.router.Kick()
		s.audit(ctx, "server.update", next.Slug)
		return &serverOutput{Body: s.dto(ctx, next)}, nil
	})
}
