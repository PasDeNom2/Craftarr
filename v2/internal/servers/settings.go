package servers

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/craftarr/craftarr/v2/internal/store"
)

// Setting : réglage de jeu exposé dans l'interface. Il est transmis à l'image itzg par une variable
// d'environnement, qui l'écrit dans server.properties à chaque démarrage : la valeur de Craftarr fait foi.
// Un réglage absent n'est pas transmis : server.properties garde sa valeur.
type Setting struct {
	Key     string   `json:"key"` // clé de server.properties
	Env     string   `json:"-"`
	Label   string   `json:"label"`
	Hint    string   `json:"hint,omitempty"`
	Section string   `json:"section" enum:"game,access,world,java"`
	Type    string   `json:"type" enum:"bool,int,enum,text"`
	Min     int      `json:"min,omitempty"`
	Max     int      `json:"max,omitempty"`
	Options []string `json:"options,omitempty"`
	Labels  []string `json:"optionLabels,omitempty"`
	Default string   `json:"default,omitempty" doc:"Valeur du jeu quand server.properties ne la précise pas"`
}

var Settings = []Setting{
	{Key: "motd", Env: "MOTD", Label: "Message du jour", Hint: "Affiché dans la liste des serveurs. Codes couleur avec § ou &.", Section: "game", Type: "text", Max: 120},
	{Key: "difficulty", Default: "easy", Env: "DIFFICULTY", Label: "Difficulté", Section: "game", Type: "enum",
		Options: []string{"peaceful", "easy", "normal", "hard"}, Labels: []string{"Paisible", "Facile", "Normale", "Difficile"}},
	{Key: "gamemode", Default: "survival", Env: "MODE", Label: "Mode de jeu", Section: "game", Type: "enum",
		Options: []string{"survival", "creative", "adventure", "spectator"}, Labels: []string{"Survie", "Créatif", "Aventure", "Spectateur"}},
	{Key: "hardcore", Default: "false", Env: "HARDCORE", Label: "Hardcore", Hint: "Une seule vie : les joueurs morts deviennent spectateurs.", Section: "game", Type: "bool"},
	{Key: "pvp", Default: "true", Env: "PVP", Label: "Combat entre joueurs", Section: "game", Type: "bool"},
	{Key: "max-players", Default: "20", Env: "MAX_PLAYERS", Label: "Joueurs max.", Section: "game", Type: "int", Min: 1, Max: 1000},
	{Key: "view-distance", Default: "10", Env: "VIEW_DISTANCE", Label: "Distance de vue", Hint: "En chunks. Fort impact sur la mémoire.", Section: "game", Type: "int", Min: 2, Max: 32},
	{Key: "simulation-distance", Default: "10", Env: "SIMULATION_DISTANCE", Label: "Distance de simulation", Hint: "En chunks. Fort impact sur le processeur.", Section: "game", Type: "int", Min: 2, Max: 32},
	{Key: "allow-flight", Default: "false", Env: "ALLOW_FLIGHT", Label: "Autoriser le vol", Hint: "Nécessaire pour certains mods (jetpacks…).", Section: "game", Type: "bool"},
	{Key: "white-list", Default: "false", Env: "ENABLE_WHITELIST", Label: "Liste blanche", Hint: "Seuls les joueurs autorisés peuvent rejoindre.", Section: "access", Type: "bool"},
	{Key: "enforce-whitelist", Default: "false", Env: "ENFORCE_WHITELIST", Label: "Appliquer aux connectés", Hint: "Expulse les joueurs retirés de la liste blanche.", Section: "access", Type: "bool"},
	{Key: "online-mode", Default: "true", Env: "ONLINE_MODE", Label: "Vérifier les comptes Mojang", Hint: "Désactivé, n'importe qui peut prendre n'importe quel pseudo.", Section: "access", Type: "bool"},
	{Key: "spawn-protection", Default: "16", Env: "SPAWN_PROTECTION", Label: "Protection du spawn", Hint: "Rayon (en blocs) où seuls les opérateurs construisent.", Section: "access", Type: "int", Min: 0, Max: 1000},
	{Key: "level-seed", Env: "SEED", Label: "Graine", Hint: "Utilisée seulement à la création du monde.", Section: "world", Type: "text", Max: 64},
	{Key: "allow-nether", Default: "true", Env: "ALLOW_NETHER", Label: "Nether", Section: "world", Type: "bool"},
	{Key: "spawn-monsters", Default: "true", Env: "SPAWN_MONSTERS", Label: "Monstres", Section: "world", Type: "bool"},
	{Key: "jvm-flags", Default: "false", Env: "USE_AIKAR_FLAGS", Label: "Options JVM optimisées (Aikar)", Hint: "Ramasse-miettes réglé pour Minecraft : moins de saccades.", Section: "java", Type: "bool"},
}

// motdCode : « &a » donne la couleur, mais « Mine & Craft » reste tel quel.
var motdCode = regexp.MustCompile(`&([0-9a-fk-orA-FK-OR])`)

func settingByKey(k string) *Setting {
	for i := range Settings {
		if Settings[i].Key == k {
			return &Settings[i]
		}
	}
	return nil
}

// ValidateSettings vérifie et normalise les réglages (valeurs en texte, comme dans server.properties).
func ValidateSettings(in map[string]string) (map[string]string, error) {
	out := map[string]string{}
	for k, v := range in {
		s := settingByKey(k)
		if s == nil {
			return nil, fmt.Errorf("réglage inconnu : %s", k)
		}
		v = strings.TrimSpace(v)
		switch s.Type {
		case "bool":
			if v != "true" && v != "false" {
				return nil, fmt.Errorf("%s : true ou false", s.Label)
			}
		case "int":
			n, err := strconv.Atoi(v)
			if err != nil || n < s.Min || n > s.Max {
				return nil, fmt.Errorf("%s : nombre entre %d et %d", s.Label, s.Min, s.Max)
			}
			v = strconv.Itoa(n)
		case "enum":
			if !slices.Contains(s.Options, v) {
				return nil, fmt.Errorf("%s : valeur invalide", s.Label)
			}
		case "text":
			if len([]rune(v)) > s.Max || strings.ContainsAny(v, "\r\n\x00") {
				return nil, fmt.Errorf("%s : %d caractères au plus, sur une ligne", s.Label, s.Max)
			}
		}
		out[k] = v
	}
	return out, nil
}

// settingsEnv : variables d'environnement des réglages définis (MOTD : nom du serveur par défaut).
func settingsEnv(s *store.Server) []string {
	var env []string
	if _, ok := s.Settings["motd"]; !ok {
		env = append(env, "MOTD="+s.Name)
	}
	for _, st := range Settings {
		if v, ok := s.Settings[st.Key]; ok {
			if st.Key == "motd" {
				v = motdCode.ReplaceAllString(v, "§$1")
			}
			env = append(env, st.Env+"="+v)
		}
	}
	return env
}

// configHash : empreinte de la configuration du conteneur ; si elle change, le conteneur est recréé
// au prochain démarrage.
func configHash(env []string, image string) string {
	h := sha256.New()
	h.Write([]byte(image))
	for _, e := range env {
		h.Write([]byte{0})
		h.Write([]byte(e))
	}
	return hex.EncodeToString(h.Sum(nil))[:16]
}
