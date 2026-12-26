package content

import (
	"context"
	"strings"
)

// Query : recherche dans un catalogue. Type : modpack, mod ou plugin.
type Query struct {
	Text   string
	Type   string
	MC     string
	Loader string
	Offset int
}

// Hit : un projet trouvé.
type Hit struct {
	Source    string   `json:"source"`
	ID        string   `json:"id"`
	Slug      string   `json:"slug"`
	Title     string   `json:"title"`
	Author    string   `json:"author"`
	Summary   string   `json:"summary"`
	Downloads int64    `json:"downloads"`
	MC        []string `json:"mc"`
	Loaders   []string `json:"loaders"`
	Icon      string   `json:"-"` // adresse chez le catalogue : servie par Icons, jamais donnée au navigateur
}

// Version : une version publiée d'un projet.
type ProjectVersion struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Number   string   `json:"number"`
	MC       []string `json:"mc"`
	Loaders  []string `json:"loaders"`
	Date     int64    `json:"date"`
	Channel  string   `json:"channel"` // release, beta, alpha
	FileSize int64    `json:"fileSize"`
}

// Project : fiche d'un projet ; Body est du Markdown (Modrinth) ou du HTML (CurseForge), non nettoyé.
type Project struct {
	Hit
	Body       string `json:"body"`
	URL        string `json:"url"`
	Updated    int64  `json:"updated"`
	ClientOnly bool   `json:"-"` // inutile sur un serveur, d'après son auteur
}

// Source : un catalogue de contenu.
type Source interface {
	Name() string
	Search(ctx context.Context, q Query) ([]Hit, int, error)
	Versions(ctx context.Context, project, typ, mc, loader string) ([]ProjectVersion, error)
	Project(ctx context.Context, id string) (*Project, error)
	// ResolvePack lit le manifeste de la version (l'archive du pack passe par le cache) et décrit l'installation.
	ResolvePack(ctx context.Context, c *CAS, project, version string) (*Target, error)
	// ResolveMod renvoie le fichier du mod (dernière version compatible si version est vide) et ses dépendances requises.
	ResolveMod(ctx context.Context, project, version, mc, loader string) ([]TargetFile, error)
}

// ModDir : dossier des mods selon le loader (plugins pour Paper).
func ModDir(loader string) string {
	if loader == "paper" || loader == "purpur" || loader == "spigot" || loader == "bukkit" {
		return "plugins"
	}
	return "mods"
}

// isConfig : fichiers d'un pack que l'utilisateur est susceptible de modifier (conservés s'ils l'ont été).
func isConfig(rel string) bool {
	l := strings.ToLower(rel)
	if strings.HasSuffix(l, ".jar") || strings.HasSuffix(l, ".zip") {
		return false
	}
	return true
}
