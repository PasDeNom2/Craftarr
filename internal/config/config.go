// Package config lit la configuration de Craftarr depuis l'environnement.
// Toutes les variables sont préfixées CRAFTARR_, avec quelques alias repris de la v1
// (DATA_PATH, HOST_DATA_PATH, DOCKER_HOST, TZ) pour faciliter la migration.
package config

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"
)

var nameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,40}$`)

type CookieSecure int

const (
	CookieSecureAuto CookieSecure = iota // Secure si la requête arrive en HTTPS (ou via un proxy de confiance)
	CookieSecureAlways
	CookieSecureNever
)

type Config struct {
	Addr          string        // adresse d'écoute HTTP, ex. ":8080"
	DataDir       string        // racine des données dans le conteneur (/data)
	HostDataDir   string        // même dossier vu depuis l'hôte Docker (bind mounts des serveurs MC)
	DockerHost    string        // ex. tcp://docker-proxy:2375 ; vide = défaut du SDK
	LogFormat     string        // "text" ou "json"
	LogLevel      string        // debug, info, warn, error
	TrustProxy    bool          // faire confiance à X-Forwarded-For / X-Forwarded-Proto
	CookieSecure  CookieSecure  // politique du drapeau Secure sur le cookie de session
	SessionTTL    time.Duration // durée de vie glissante d'une session
	Dev           bool          // mode développement (CORS local, pas de SPA embarquée obligatoire)
	Name          string        // nom de l'installation : préfixe des conteneurs et réseau par défaut
	Network       string        // réseau Docker des serveurs Minecraft (partagé avec Craftarr pour RCON)
	ImagePin      string        // version figée de l'image itzg/minecraft-server (vide = dernière)
	Lang          string        // langue des annonces dans le jeu et sur Discord : fr (défaut) ou en
	TZ            string        // fuseau horaire transmis aux serveurs
	CurseForgeKey string        // clé d'API CurseForge (un réglage enregistré dans l'interface est prioritaire)
	ResticBin     string        // binaire restic (défaut : restic dans le PATH, /restic dans l'image)
	V1Dir         string        // données de l'ancienne version, montées en lecture seule (reprise proposée au premier lancement)
	autoWAL       bool
	NoWAL         bool // journal SQLite classique (dossier d'un hôte Windows monté dans Docker)
}

func env(keys ...string) string {
	for _, k := range keys {
		if v, ok := os.LookupEnv(k); ok && strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func boolEnv(def bool, keys ...string) (bool, error) {
	v := env(keys...)
	switch strings.ToLower(v) {
	case "":
		return def, nil
	case "1", "true", "yes", "on":
		return true, nil
	case "0", "false", "no", "off":
		return false, nil
	}
	return def, fmt.Errorf("%s : valeur booléenne invalide %q", keys[0], v)
}

// Load lit l'environnement et valide la configuration.
func Load() (*Config, error) {
	c := &Config{
		Addr:          env("CRAFTARR_ADDR"),
		DataDir:       env("CRAFTARR_DATA", "DATA_PATH"),
		DockerHost:    env("DOCKER_HOST"),
		LogFormat:     strings.ToLower(env("CRAFTARR_LOG_FORMAT")),
		LogLevel:      strings.ToLower(env("CRAFTARR_LOG_LEVEL")),
		SessionTTL:    30 * 24 * time.Hour,
		Network:       env("CRAFTARR_NETWORK", "MC_NETWORK"),
		ImagePin:      env("CRAFTARR_MC_IMAGE_VERSION", "MINECRAFT_IMAGE_VERSION"),
		Lang:          env("CRAFTARR_LANG"),
		TZ:            env("TZ"),
		CurseForgeKey: env("CRAFTARR_CURSEFORGE_API_KEY", "CURSEFORGE_API_KEY"),
		ResticBin:     env("CRAFTARR_RESTIC"),
		V1Dir:         env("CRAFTARR_V1_DATA"),
	}
	if c.V1Dir == "" {
		c.V1Dir = "/v1"
	}
	if c.Name = env("CRAFTARR_NAME"); c.Name == "" {
		c.Name = "craftarr"
	}
	if !nameRe.MatchString(c.Name) {
		return nil, fmt.Errorf("CRAFTARR_NAME : %q (lettres minuscules, chiffres et tirets)", c.Name)
	}
	if c.Network == "" {
		c.Network = c.Name
	}
	if c.Addr == "" {
		c.Addr = ":8080"
	}
	if c.DataDir == "" {
		c.DataDir = "/data"
	}
	abs, err := filepath.Abs(c.DataDir)
	if err != nil {
		return nil, fmt.Errorf("CRAFTARR_DATA : %w", err)
	}
	c.DataDir = abs
	c.HostDataDir = env("CRAFTARR_HOST_DATA", "HOST_DATA_PATH")
	if c.HostDataDir == "" {
		c.HostDataDir = c.DataDir
	}
	if c.LogFormat == "" {
		c.LogFormat = "text"
	}
	if c.LogFormat != "text" && c.LogFormat != "json" {
		return nil, fmt.Errorf("CRAFTARR_LOG_FORMAT : %q (attendu text ou json)", c.LogFormat)
	}
	if c.LogLevel == "" {
		c.LogLevel = "info"
	}
	if c.TrustProxy, err = boolEnv(false, "CRAFTARR_TRUST_PROXY"); err != nil {
		return nil, err
	}
	if c.Dev, err = boolEnv(false, "CRAFTARR_DEV"); err != nil {
		return nil, err
	}
	switch strings.ToLower(env("CRAFTARR_COOKIE_SECURE")) {
	case "", "auto":
		c.CookieSecure = CookieSecureAuto
	case "1", "true", "always":
		c.CookieSecure = CookieSecureAlways
	case "0", "false", "never":
		c.CookieSecure = CookieSecureNever
	default:
		return nil, fmt.Errorf("CRAFTARR_COOKIE_SECURE : attendu auto, always ou never")
	}
	// Le WAL de SQLite ne survit pas aux dossiers Windows montés dans un conteneur Linux (Docker Desktop) :
	// détecté par le chemin hôte, forçable avec CRAFTARR_SQLITE_WAL=on|off.
	switch strings.ToLower(env("CRAFTARR_SQLITE_WAL")) {
	case "", "auto":
		c.autoWAL = true
		c.NoWAL = runtime.GOOS == "linux" && windowsPath(c.HostDataDir)
	case "1", "true", "on":
		c.NoWAL = false
	case "0", "false", "off":
		c.NoWAL = true
	default:
		return nil, fmt.Errorf("CRAFTARR_SQLITE_WAL : attendu auto, on ou off")
	}
	if v := env("CRAFTARR_SESSION_TTL"); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil || d < time.Hour {
			return nil, fmt.Errorf("CRAFTARR_SESSION_TTL : durée invalide %q (minimum 1h)", v)
		}
		c.SessionTTL = d
	}
	return c, nil
}

// SetHostData retient le chemin hôte des données lu dans les montages de notre conteneur : il l'emporte sur la variable.
func (c *Config) SetHostData(p string) {
	if p == "" {
		return
	}
	c.HostDataDir = p
	if c.autoWAL {
		c.NoWAL = runtime.GOOS == "linux" && windowsPath(p)
	}
}

// windowsPath : « C:\… », « C:/… » ou la forme interne de Docker Desktop (chemin d'un hôte Windows).
func windowsPath(p string) bool {
	return strings.HasPrefix(p, "/run/desktop/mnt/host/") || strings.HasPrefix(p, "/host_mnt/") ||
		len(p) > 2 && p[1] == ':' && (p[2] == '\\' || p[2] == '/')
}

// DBPath est le chemin de la base SQLite.
func (c *Config) DBPath() string { return filepath.Join(c.DataDir, "craftarr.db") }
