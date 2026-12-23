package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"regexp"
	"strconv"
	"strings"

	"golang.org/x/text/unicode/norm"
)

type Server struct {
	ID         string
	Slug       string
	Name       string
	Kind       string // vanilla, paper, fabric, modpack
	MCVersion  string
	RAMMB      int
	Port       int
	CoverBiome string
	CoverTech  string
	CreatedAt  int64
	// DesiredRunning : l'utilisateur veut que le serveur tourne (relancé au démarrage de Craftarr).
	DesiredRunning bool
	Pack           Pack
	Settings       map[string]string // réglages de jeu définis (clé de server.properties → valeur)
	ProfileName    string            // nom de l'installation active (profils), vide s'il n'y en a pas
	Extras         Extras
}

// Extras : réglages propres à Craftarr (sans équivalent dans server.properties).
type Extras struct {
	Subdomain    string `json:"subdomain,omitempty"`    // nom d'hôte servi par le routeur (vide : aucun)
	SleepMode    string `json:"sleepMode,omitempty"`    // '', pause (processus figé), stop (serveur arrêté)
	SleepMinutes int    `json:"sleepMinutes,omitempty"` // sans joueur
	MapPort      int    `json:"mapPort,omitempty"`      // carte en ligne BlueMap (8100/tcp), 0 = désactivée
	BedrockPort  int    `json:"bedrockPort,omitempty"`  // Geyser (TCP et UDP, même numéro dedans et dehors), 0 = désactivé
	BedrockHosts string `json:"bedrockHosts,omitempty"` // adresses annoncées aux joueurs Bedrock, séparées par des virgules
	Floodgate    bool   `json:"floodgate,omitempty"`    // les joueurs Bedrock entrent sans compte Java
	VoicePort    int    `json:"voicePort,omitempty"`    // Simple Voice Chat (24454/udp), 0 = désactivé
	AutoUpdate   bool   `json:"autoUpdate,omitempty"`   // modpack mis à jour tout seul quand personne ne joue
	// RemovedMods : fichiers du modpack que l'utilisateur a retirés ; une mise à jour ne les remet pas.
	RemovedMods []string `json:"removedMods,omitempty"`
	// Missing : fichiers du modpack que l'utilisateur doit déposer pour que l'installation aboutisse.
	Missing *MissingFiles `json:"missing,omitempty"`
}

type MissingFiles struct {
	Version string        `json:"version" doc:"Version du modpack concernée"`
	Files   []MissingFile `json:"files" nullable:"false"`
}

type MissingFile struct {
	Name string `json:"name"`
	File string `json:"file"`
	URL  string `json:"url" doc:"Page de téléchargement sur CurseForge (vide : inconnue)"`
	SHA1 string `json:"sha1"`
}

// Ports : ports de la machine occupés par les modules.
func (e Extras) Ports() []int {
	var out []int
	for _, p := range []int{e.MapPort, e.BedrockPort, e.VoicePort} {
		if p != 0 {
			out = append(out, p)
		}
	}
	return out
}

// Pack : modpack installé (vide pour un serveur sans modpack). Loader sert aussi aux serveurs Fabric.
type Pack struct {
	Source        string // modrinth, curseforge
	ProjectID     string
	VersionID     string
	Name          string
	VersionName   string
	Loader        string // fabric, forge, neoforge, quilt
	LoaderVersion string
}

const serverCols = `id, slug, name, kind, coalesce(mc_version, ''), ram_mb, coalesce(port, 0), cover_biome, cover_tech, created_at, desired_running,
	coalesce(source, ''), coalesce(pack_id, ''), coalesce(pack_version_id, ''), coalesce(pack_name, ''), coalesce(pack_version_name, ''),
	coalesce(loader, ''), coalesce(loader_version, ''), settings, profile_name, extras`

func scanServer(row interface{ Scan(...any) error }) (*Server, error) {
	var s Server
	var desired int64
	var settings, extras string
	if err := row.Scan(&s.ID, &s.Slug, &s.Name, &s.Kind, &s.MCVersion, &s.RAMMB, &s.Port, &s.CoverBiome, &s.CoverTech, &s.CreatedAt, &desired,
		&s.Pack.Source, &s.Pack.ProjectID, &s.Pack.VersionID, &s.Pack.Name, &s.Pack.VersionName, &s.Pack.Loader, &s.Pack.LoaderVersion, &settings, &s.ProfileName, &extras); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	s.DesiredRunning = desired != 0
	s.Settings = map[string]string{}
	json.Unmarshal([]byte(settings), &s.Settings)
	json.Unmarshal([]byte(extras), &s.Extras)
	return &s, nil
}

// UpdateServer enregistre ce qui se modifie après la création : nom, mémoire, port, pochette, réglages.
func (st *Store) UpdateServer(ctx context.Context, s *Server) error {
	settings, err := json.Marshal(s.Settings)
	if err != nil {
		return err
	}
	if s.Settings == nil {
		settings = []byte("{}")
	}
	extras, err := json.Marshal(s.Extras)
	if err != nil {
		return err
	}
	return st.Tx(ctx, func(tx *sql.Tx) error {
		used, err := usedPorts(ctx, tx, s.ID)
		if err != nil {
			return err
		}
		for _, p := range append([]int{s.Port}, s.Extras.Ports()...) {
			if p != 0 && used[p] {
				return ErrPortTaken
			}
			used[p] = true
		}
		_, err = tx.ExecContext(ctx, `UPDATE servers SET name = ?, ram_mb = ?, port = ?, cover_biome = ?, cover_tech = ?, settings = ?, extras = ? WHERE id = ? AND deleted_at IS NULL`,
			s.Name, s.RAMMB, nullInt(int64(s.Port)), s.CoverBiome, s.CoverTech, string(settings), string(extras), s.ID)
		if isUnique(err) {
			return ErrPortTaken
		}
		return err
	})
}

// usedPorts : ports de la machine pris par les serveurs (jeu et modules), sauf celui d'identifiant except.
func usedPorts(ctx context.Context, tx *sql.Tx, except string) (map[int]bool, error) {
	rows, err := tx.QueryContext(ctx, `SELECT coalesce(port, 0), extras FROM servers WHERE deleted_at IS NULL AND id != ?`, except)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	used := map[int]bool{}
	for rows.Next() {
		var port int
		var extras string
		if err := rows.Scan(&port, &extras); err != nil {
			return nil, err
		}
		var e Extras
		json.Unmarshal([]byte(extras), &e)
		for _, p := range append(e.Ports(), port) {
			if p != 0 {
				used[p] = true
			}
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	var r RouterConfig
	if err := kvJSON(ctx, tx, RouterKey, &r); err != nil {
		return nil, err
	}
	if r.Enabled {
		used[r.Port] = true
	}
	return used, nil
}

// FreePort : premier port libre à partir de from (ports de jeu et de modules confondus).
func (st *Store) FreePort(ctx context.Context, from int) (int, error) {
	var used map[int]bool
	err := st.Tx(ctx, func(tx *sql.Tx) (err error) {
		used, err = usedPorts(ctx, tx, "")
		return err
	})
	for used[from] {
		from++
	}
	return from, err
}

func (st *Store) SetDesiredRunning(ctx context.Context, id string, on bool) error {
	_, err := st.DB.ExecContext(ctx, `UPDATE servers SET desired_running = ? WHERE id = ?`, boolInt(on), id)
	return err
}

func (st *Store) ListServers(ctx context.Context) ([]*Server, error) {
	rows, err := st.DB.QueryContext(ctx, `SELECT `+serverCols+` FROM servers WHERE deleted_at IS NULL ORDER BY created_at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Server
	for rows.Next() {
		s, err := scanServer(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

func (st *Store) ServerByID(ctx context.Context, id string) (*Server, error) {
	return scanServer(st.DB.QueryRowContext(ctx, `SELECT `+serverCols+` FROM servers WHERE id = ? AND deleted_at IS NULL`, id))
}

// ErrPortTaken : le port demandé est déjà utilisé par un autre serveur.
var ErrPortTaken = errors.New("port déjà utilisé")

// CreateServer insère le serveur. Port 0 = premier port libre à partir de 25565. Le slug est
// dérivé du nom et rendu unique.
func (st *Store) CreateServer(ctx context.Context, s *Server) error {
	return st.Tx(ctx, func(tx *sql.Tx) error {
		if s.ID == "" {
			s.ID = NewID()
		}
		s.CreatedAt = Now()
		base := Slugify(s.Name)
		s.Slug = base
		for i := 2; ; i++ {
			var n int
			if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM servers WHERE slug = ?`, s.Slug).Scan(&n); err != nil {
				return err
			}
			if n == 0 {
				break
			}
			s.Slug = base + "-" + strconv.Itoa(i)
		}
		used, err := usedPorts(ctx, tx, "")
		if err != nil {
			return err
		}
		if s.Port == 0 {
			for s.Port = 25565; used[s.Port]; {
				s.Port++
			}
		} else if used[s.Port] {
			return ErrPortTaken
		}
		if s.CoverBiome == "" {
			s.CoverBiome = "plains"
		}
		if s.CoverTech == "" {
			s.CoverTech = "halftone"
		}
		p := s.Pack
		extras, err := json.Marshal(s.Extras)
		if err != nil {
			return err
		}
		settings := []byte("{}")
		if len(s.Settings) > 0 {
			if settings, err = json.Marshal(s.Settings); err != nil {
				return err
			}
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO servers (id, slug, name, kind, mc_version, ram_mb, port, cover_biome, cover_tech, created_at,
			source, pack_id, pack_version_id, pack_name, pack_version_name, loader, loader_version, settings, extras)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			s.ID, s.Slug, s.Name, s.Kind, nullStr(s.MCVersion), s.RAMMB, s.Port, s.CoverBiome, s.CoverTech, s.CreatedAt,
			nullStr(p.Source), nullStr(p.ProjectID), nullStr(p.VersionID), nullStr(p.Name), nullStr(p.VersionName), nullStr(p.Loader), nullStr(p.LoaderVersion), string(settings), string(extras))
		if isUnique(err) {
			return ErrPortTaken
		}
		return err
	})
}

// SetInstall enregistre l'installation active (type, version de Minecraft, modpack, nom du profil), après un
// changement de profil.
func (st *Store) SetInstall(ctx context.Context, s *Server) error {
	p := s.Pack
	_, err := st.DB.ExecContext(ctx, `UPDATE servers SET kind = ?, mc_version = ?, source = ?, pack_id = ?, pack_version_id = ?, pack_name = ?,
		pack_version_name = ?, loader = ?, loader_version = ?, profile_name = ? WHERE id = ?`,
		s.Kind, nullStr(s.MCVersion), nullStr(p.Source), nullStr(p.ProjectID), nullStr(p.VersionID), nullStr(p.Name), nullStr(p.VersionName),
		nullStr(p.Loader), nullStr(p.LoaderVersion), s.ProfileName, s.ID)
	return err
}

func (st *Store) SetProfileName(ctx context.Context, id, name string) error {
	_, err := st.DB.ExecContext(ctx, `UPDATE servers SET profile_name = ? WHERE id = ?`, name, id)
	return err
}

// DeleteServer : suppression logique. Le port et le slug sont libérés ; l'historique reste.
func (st *Store) DeleteServer(ctx context.Context, id string) error {
	res, err := st.DB.ExecContext(ctx, `UPDATE servers SET deleted_at = ?, port = NULL, slug = slug || '~' || id
		WHERE id = ? AND deleted_at IS NULL`, Now(), id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// CanAccessServer : un administrateur voit tout ; les autres comptes ont besoin d'un droit sur le serveur.
func (st *Store) CanAccessServer(ctx context.Context, u *User, serverID string) (bool, error) {
	if u.Role == "admin" {
		return true, nil
	}
	var n int
	err := st.DB.QueryRowContext(ctx, `SELECT count(*) FROM server_grants WHERE user_id = ? AND server_id = ?`, u.ID, serverID).Scan(&n)
	return n > 0, err
}

var nonSlug = regexp.MustCompile(`[^a-z0-9]+`)

// Slugify : « Ma Survie Été » → « ma-survie-ete ».
func Slugify(name string) string {
	var b strings.Builder
	for _, r := range norm.NFD.String(strings.ToLower(name)) {
		if r < 0x300 || r > 0x36f { // retire les diacritiques
			b.WriteRune(r)
		}
	}
	s := strings.Trim(nonSlug.ReplaceAllString(b.String(), "-"), "-")
	if len(s) > 40 {
		s = strings.TrimRight(s[:40], "-")
	}
	if s == "" {
		s = "serveur"
	}
	return s
}

func nullStr(s string) any {
	if s == "" {
		return nil
	}
	return s
}
