package install

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/craftarr/craftarr/v2/internal/content"
	"github.com/craftarr/craftarr/v2/internal/servers"
	"github.com/craftarr/craftarr/v2/internal/store"
	"github.com/craftarr/craftarr/v2/internal/tasks"
)

// Modules : mods que Craftarr installe et règle lui-même, avec leur port publié.
const (
	AddonMap     = "map"     // carte en ligne (BlueMap)
	AddonBedrock = "bedrock" // joueurs Bedrock (Geyser, Floodgate)
	AddonVoice   = "voice"   // discussion vocale (Simple Voice Chat)
	AddonSpark   = "spark"   // analyse des performances
)

type addon struct {
	slug    string
	file    *regexp.Regexp
	loaders []string
	port    int // premier port essayé
}

var addons = map[string]addon{
	AddonMap:     {"bluemap", regexp.MustCompile(`(?i)^bluemap[-_.+].*\.jar$`), []string{"fabric", "quilt", "forge", "neoforge", "paper", "purpur"}, 8100},
	AddonBedrock: {"geyser", regexp.MustCompile(`(?i)^geyser[-_.+].*\.jar$`), []string{"fabric", "neoforge", "paper", "purpur"}, 19132},
	AddonVoice:   {"simple-voice-chat", regexp.MustCompile(`(?i)^voicechat[-_.+].*\.jar$`), []string{"fabric", "quilt", "forge", "neoforge", "paper", "purpur"}, 24454},
	AddonSpark:   {"spark", regexp.MustCompile(`(?i)^spark[-_.+].*\.jar$`), []string{"fabric", "quilt", "forge", "neoforge", "paper", "purpur"}, 0},
}

var viaJar = regexp.MustCompile(`(?i)^viaversion[-_.+].*\.jar$`)

var floodgateJar = regexp.MustCompile(`(?i)^floodgate[-_.+].*\.jar$`)

var ErrAddon = errors.New("module indisponible")

// Addon : état d'un module.
type Addon struct {
	Key       string `json:"key" enum:"map,bedrock,voice,spark"`
	Supported bool   `json:"supported"`
	Reason    string `json:"reason,omitempty" doc:"Pourquoi le module n'est pas proposé"`
	Installed bool   `json:"installed" doc:"Le mod est présent"`
	Builtin   bool   `json:"builtin" doc:"Fourni par le serveur lui-même"`
	Enabled   bool   `json:"enabled"`
	Port      int    `json:"port" doc:"Port publié ; 0 = aucun"`
	Floodgate bool   `json:"floodgate" doc:"Bedrock : connexion sans compte Java"`
	Hosts     string `json:"hosts" doc:"Bedrock : adresses de la machine annoncées aux joueurs, séparées par des virgules ; vide = adresse publique détectée"`
}

// sparkBuiltin : Paper et Purpur embarquent spark depuis Minecraft 1.21.
func sparkBuiltin(srv *store.Server) bool {
	if l := Loader(srv); l != "paper" && l != "purpur" {
		return false
	}
	p := strings.SplitN(srv.MCVersion, ".", 3)
	if len(p) < 2 { // dernière version
		return true
	}
	major, _ := strconv.Atoi(p[0])
	minor, _ := strconv.Atoi(p[1])
	return major > 1 || minor >= 21
}

func findJar(dir, loader string, re *regexp.Regexp) string {
	des, _ := os.ReadDir(filepath.Join(dir, content.ModDir(loader)))
	for _, de := range des {
		if de.Type().IsRegular() && re.MatchString(de.Name()) {
			return de.Name()
		}
	}
	return ""
}

// Addons : modules disponibles pour un serveur.
func (s *Service) Addons(srvID string) ([]Addon, error) {
	srv, err := s.mgr.Server(srvID)
	if err != nil {
		return nil, err
	}
	loader, dir := Loader(&srv), s.mgr.ServerDir(srvID)
	out := []Addon{}
	for _, k := range []string{AddonMap, AddonBedrock, AddonVoice, AddonSpark} {
		ad := addons[k]
		a := Addon{Key: k, Supported: slices.Contains(ad.loaders, loader)}
		switch {
		case loader == "":
			a.Reason = "Un serveur Vanilla n'accepte ni mods ni plugins."
		case !a.Supported:
			a.Reason = "Ce module n'existe pas pour " + loader + "."
		default:
			a.Installed = findJar(dir, loader, ad.file) != ""
		}
		switch k {
		case AddonMap:
			a.Port = srv.Extras.MapPort
		case AddonBedrock:
			a.Port, a.Floodgate, a.Hosts = srv.Extras.BedrockPort, srv.Extras.Floodgate, srv.Extras.BedrockHosts
		case AddonVoice:
			a.Port = srv.Extras.VoicePort
		case AddonSpark:
			a.Builtin = sparkBuiltin(&srv)
			a.Enabled = a.Installed || a.Builtin
		}
		a.Enabled = a.Enabled || a.Port != 0
		out = append(out, a)
	}
	return out, nil
}

// AddonSpec : activation demandée. Port 0 : choisi par Craftarr.
type AddonSpec struct {
	Enabled   bool
	Port      int
	Floodgate bool
	Hosts     string // adresses annoncées aux joueurs Bedrock
}

// ValidHosts : noms ou adresses IP, avec port facultatif, séparés par des virgules (8 au plus).
func ValidHosts(s string) bool {
	return s == "" || len(s) <= 300 && hostList.MatchString(s)
}

var hostList = regexp.MustCompile(`^[A-Za-z0-9.:\[\]-]+(\s*,\s*[A-Za-z0-9.:\[\]-]+){0,7}$`)

// SetAddon installe et règle un module, ou le retire. Le serveur est arrêté le temps du changement.
func (s *Service) SetAddon(srvID, key string, spec AddonSpec, by string) (tasks.Info, error) {
	srv, err := s.mgr.Server(srvID)
	if err != nil {
		return tasks.Info{}, err
	}
	ad, ok := addons[key]
	loader := Loader(&srv)
	if !ok || !slices.Contains(ad.loaders, loader) {
		return tasks.Info{}, ErrAddon
	}
	if key == AddonSpark && sparkBuiltin(&srv) {
		return tasks.Info{}, fmt.Errorf("%w : ce serveur l'embarque déjà", ErrAddon)
	}
	title := "Activation d'un module"
	if !spec.Enabled {
		title = "Retrait d'un module"
	}
	return s.run.Submit(srvID, "module.update", title, by, func(ctx context.Context, t *tasks.T) error {
		dir := s.mgr.ServerDir(srvID)
		tg := &content.Target{}
		if spec.Enabled {
			t.Phase("Recherche de la version compatible")
			need := map[string]*regexp.Regexp{ad.slug: ad.file}
			if key == AddonBedrock && spec.Floodgate {
				need["floodgate"] = floodgateJar
			}
			if key == AddonBedrock && content.ModDir(loader) == "plugins" {
				// Geyser parle la dernière version du jeu : ViaVersion fait le lien avec un serveur plus ancien
				need["viaversion"] = viaJar
			}
			for slug, re := range need {
				if findJar(dir, loader, re) != "" {
					continue
				}
				if slug == "floodgate" && content.ModDir(loader) == "plugins" {
					f, err := s.cas.FloodgatePlugin(ctx)
					if err != nil {
						return err
					}
					tg.Files = append(tg.Files, f)
					continue
				}
				files, err := s.Modrinth.ResolveMod(ctx, slug, "", srv.MCVersion, loader)
				if err != nil {
					return err
				}
				tg.Files = append(tg.Files, files...)
			}
			t.Phase("Téléchargement")
			if err := s.cas.Prefetch(ctx, tg, t.Progress); err != nil {
				return err
			}
		}
		port := spec.Port
		if port == 0 && ad.port != 0 && spec.Enabled {
			for _, p := range []struct {
				k string
				v int
			}{{AddonMap, srv.Extras.MapPort}, {AddonBedrock, srv.Extras.BedrockPort}, {AddonVoice, srv.Extras.VoicePort}} {
				if p.k == key {
					port = p.v
				}
			}
			if port == 0 {
				var err error
				if port, err = s.mgr.FreePort(ctx, ad.port); err != nil {
					return err
				}
			}
		}
		// le port est réservé avant tout changement : un port déjà pris laisse tout intact
		setPort := func(e *store.Extras, p int) {
			switch key {
			case AddonMap:
				e.MapPort = p
			case AddonBedrock:
				e.BedrockPort, e.Floodgate = p, spec.Floodgate && spec.Enabled
				if spec.Enabled {
					e.BedrockHosts = spec.Hosts
				}
			case AddonVoice:
				e.VoicePort = p
			}
		}
		before := srv.Extras
		t.Phase("Arrêt du serveur")
		wasUp, release, err := s.mgr.Hold(ctx, srvID, title)
		if err != nil {
			return err
		}
		defer func() { release(wasUp) }()
		if _, err := s.mgr.Update(ctx, srvID, func(sv *store.Server) error { setPort(&sv.Extras, port); return nil }); err != nil {
			return err
		}
		t.Phase("Application des changements")
		apply := func() error {
			if spec.Enabled {
				if _, err := s.place(ctx, srvID, tg, ""); err != nil {
					return err
				}
				return configureAddon(dir, loader, key, port, spec)
			}
			gone := []*regexp.Regexp{ad.file}
			if key == AddonBedrock {
				gone = append(gone, floodgateJar)
			}
			for _, re := range gone {
				if f := findJar(dir, loader, re); f != "" {
					if err := s.RemoveMod(ctx, srvID, f); err != nil {
						return err
					}
				}
			}
			return nil
		}
		if err := apply(); err != nil {
			if spec.Enabled {
				s.mgr.Update(context.WithoutCancel(ctx), srvID, func(sv *store.Server) error {
					sv.Extras.MapPort, sv.Extras.BedrockPort, sv.Extras.BedrockHosts = before.MapPort, before.BedrockPort, before.BedrockHosts
					sv.Extras.Floodgate, sv.Extras.VoicePort = before.Floodgate, before.VoicePort
					return nil
				})
			}
			return err
		}
		return nil
	})
}

// configureAddon écrit ce que le module doit savoir, sans toucher au reste de sa configuration.
func configureAddon(dir, loader, key string, port int, spec AddonSpec) error {
	plugin := content.ModDir(loader) == "plugins"
	edit := func(rel string, fn func(string) string) error {
		p := filepath.Join(dir, filepath.FromSlash(rel))
		b, err := os.ReadFile(p)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return err
		}
		return os.WriteFile(p, []byte(fn(string(b))), 0o644)
	}
	switch key {
	case AddonMap:
		base := "config/bluemap/"
		if plugin {
			base = "plugins/BlueMap/"
		}
		// BlueMap télécharge les textures du jeu chez Mojang : l'activer dans Craftarr vaut accord
		if err := edit(base+"core.conf", func(s string) string { return setLine(s, "accept-download", ": ", "true") }); err != nil {
			return err
		}
		return edit(base+"webserver.conf", func(s string) string { return setLine(s, "port", ": ", "8100") })
	case AddonBedrock:
		rel := map[string]string{"fabric": "config/Geyser-Fabric/config.yml", "neoforge": "config/Geyser-NeoForge/config.yml"}[loader]
		if plugin {
			rel = "plugins/Geyser-Spigot/config.yml"
		}
		auth := "online"
		if spec.Floodgate {
			auth = "floodgate"
		}
		return edit(rel, func(s string) string {
			section := "remote"
			if regexp.MustCompile(`(?m)^java:`).MatchString(s) { // nom de la section dans les versions récentes
				section = "java"
			}
			return setHosts(setYAML(setYAML(s, "bedrock", "port", strconv.Itoa(port)), section, "auth-type", auth), spec.Hosts)
		})
	case AddonVoice:
		rel := "config/voicechat/voicechat-server.properties"
		if plugin {
			rel = "plugins/voicechat/voicechat-server.properties"
		}
		// le client reçoit ce port du serveur : il doit être le même dedans et dehors
		return edit(rel, func(s string) string { return setLine(s, "port", "=", strconv.Itoa(port)) })
	}
	return nil
}

var advertise = regexp.MustCompile(`(?m)^([ \t]+)advertise-addresses:.*(\n[ \t]*- .*)*$`)

// setHosts règle les adresses que Geyser annonce aux joueurs Bedrock (bedrock.signaling.advertise-addresses).
func setHosts(s, hosts string) string {
	list := []string{}
	for h := range strings.SplitSeq(hosts, ",") {
		if h = strings.TrimSpace(h); h != "" {
			list = append(list, strconv.Quote(h))
		}
	}
	line := "advertise-addresses: [" + strings.Join(list, ", ") + "]"
	if advertise.MatchString(s) {
		return advertise.ReplaceAllString(s, "${1}"+line)
	}
	if len(list) == 0 {
		return s
	}
	return regexp.MustCompile(`(?m)^bedrock:.*$`).ReplaceAllString(s, "bedrock:\n  signaling:\n    "+line)
}

// setLine remplace « clé<sep>valeur » dans un fichier plat (properties, HOCON), ou l'ajoute à la fin.
func setLine(s, key, sep, value string) string {
	re := regexp.MustCompile(`(?m)^([ \t]*)` + regexp.QuoteMeta(key) + `[ \t]*[:=].*$`)
	line := key + sep + value
	if re.MatchString(s) {
		return re.ReplaceAllString(s, "${1}"+line)
	}
	if s != "" && !strings.HasSuffix(s, "\n") {
		s += "\n"
	}
	return s + line + "\n"
}

// setYAML remplace section.clé en gardant les commentaires et l'ordre ; section ou clé absentes : ajoutées.
func setYAML(s, section, key, value string) string {
	lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
	if strings.TrimSpace(s) == "" {
		lines = nil
	}
	head := regexp.MustCompile(`^` + regexp.QuoteMeta(section) + `:\s*(\{\s*\}\s*)?(#.*)?\r?$`)
	entry := regexp.MustCompile(`^(\s+)([\w-]+)\s*:([^#]*)(\s#.*)?$`)
	start := slices.IndexFunc(lines, head.MatchString)
	if start < 0 {
		return strings.Join(append(lines, section+":", "  "+key+": "+value), "\n") + "\n"
	}
	lines[start] = regexp.MustCompile(`\{\s*\}\s*`).ReplaceAllString(lines[start], "")
	indent := ""
	for i := start + 1; i < len(lines); i++ {
		l := strings.TrimRight(lines[i], "\r")
		if t := strings.TrimSpace(l); t == "" || t[0] == '#' {
			continue
		}
		if l[0] != ' ' && l[0] != '\t' {
			break
		}
		m := entry.FindStringSubmatch(l)
		if m == nil {
			continue
		}
		if indent == "" {
			indent = m[1]
		}
		if m[1] == indent && m[2] == key {
			lines[i] = indent + key + ": " + value + m[4]
			return strings.Join(lines, "\n") + "\n"
		}
	}
	if indent == "" {
		indent = "  "
	}
	return strings.Join(slices.Insert(lines, start+1, indent+key+": "+value), "\n") + "\n"
}

// ---- analyse des performances ----

var (
	sparkURL     = regexp.MustCompile(`https://spark\.lucko\.me/[A-Za-z0-9]+`)
	sparkUnknown = regexp.MustCompile(`(?i)unknown (or incomplete )?command`)
	sparkTimeout = 150 * time.Second
)

// Profile lance spark et rend l'adresse de son rapport (hébergé par spark.lucko.me). kind : profiler ou heap.
func (s *Service) Profile(srvID, kind, actor, by string) (tasks.Info, error) {
	st, err := s.mgr.Status(srvID)
	if err != nil {
		return tasks.Info{}, err
	}
	if st.State != servers.Running || st.Asleep {
		return tasks.Info{}, servers.ErrNotRunning
	}
	return s.run.Submit(srvID, "profiler.run", "Analyse des performances", by, func(ctx context.Context, t *tasks.T) error {
		cmd, phase := "spark heapsummary", "Analyse de la mémoire"
		if kind == "profiler" {
			cmd, phase = "spark profiler start --timeout 60", "Mesure pendant une minute"
		}
		t.Phase(phase)
		found, stop, err := s.mgr.WaitLine(srvID, sparkURL)
		if err != nil {
			return err
		}
		defer stop()
		out, err := s.mgr.Command(srvID, actor, cmd)
		if err != nil {
			return err
		}
		if sparkUnknown.MatchString(out) {
			return errors.New("spark n'est pas chargé : installez-le puis redémarrez le serveur")
		}
		link := sparkURL.FindString(out)
		if link == "" {
			ctx, cancel := context.WithTimeout(ctx, sparkTimeout)
			defer cancel()
			select {
			case link = <-found:
			case <-ctx.Done():
				if errors.Is(ctx.Err(), context.Canceled) {
					s.mgr.Command(srvID, actor, "spark profiler cancel")
					return ctx.Err()
				}
				return errors.New("spark n'a rendu aucun rapport : voyez la console")
			}
		}
		t.SetResult(map[string]any{"url": link})
		return nil
	})
}

// ConfigureBedrock écrit la configuration de Geyser d'un serveur importé.
func ConfigureBedrock(dir string, srv *store.Server) error {
	e := srv.Extras
	return configureAddon(dir, Loader(srv), AddonBedrock, e.BedrockPort, AddonSpec{Enabled: true, Floodgate: e.Floodgate, Hosts: e.BedrockHosts})
}
