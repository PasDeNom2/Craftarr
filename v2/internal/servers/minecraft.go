package servers

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// RequiredJava : version de Java exigée par une version de Minecraft (même table que la v1).
//
//	< 1.17 → 8 ; 1.17 → 16 ; 1.18 à 1.20.4 → 17 ; 1.20.5 à 1.21.x → 21 ; 26.x et plus → 25
func RequiredJava(mc string) int {
	m := regexp.MustCompile(`^(\d+)\.(\d+)(?:\.(\d+))?`).FindStringSubmatch(mc)
	if m == nil {
		return 25 // LATEST ou inconnu : la dernière version publiée
	}
	major, _ := strconv.Atoi(m[1])
	minor, _ := strconv.Atoi(m[2])
	patch, _ := strconv.Atoi(m[3])
	switch {
	case major >= 26:
		return 25
	case major != 1:
		return 21
	case minor < 17:
		return 8
	case minor == 17:
		return 16
	case minor < 20 || (minor == 20 && patch <= 4):
		return 17
	default:
		return 21
	}
}

// Image : tag itzg/minecraft-server pour cette version de Java. pin fige une version testée de l'image.
func Image(java int, pin string) string {
	if pin != "" {
		return fmt.Sprintf("itzg/minecraft-server:%s-java%d", pin, java)
	}
	return fmt.Sprintf("itzg/minecraft-server:java%d", java)
}

var kindType = map[string]string{"vanilla": "VANILLA", "paper": "PAPER", "purpur": "PURPUR", "fabric": "FABRIC", "forge": "FORGE", "neoforge": "NEOFORGE"}

// SupportedKind : types d'installation proposés à la création (les modpacks arrivent avec le contenu).
func SupportedKind(k string) bool { _, ok := kindType[k]; return ok }

// Version : version publiée de Minecraft (manifeste de Mojang).
type Version struct {
	ID          string `json:"id"`
	ReleaseTime string `json:"releaseTime"`
	Java        int    `json:"java"`
}

// Versions met en cache le manifeste de Mojang (une requête par heure au plus).
type Versions struct {
	mu      sync.Mutex
	list    []Version
	fetched time.Time
	loaders map[string]loaderList // forge, neoforge
	client  *http.Client
}

const manifestURL = "https://piston-meta.mojang.com/mc/game/version_manifest_v2.json"

func NewVersions() *Versions { return &Versions{client: &http.Client{Timeout: 15 * time.Second}} }

func (v *Versions) Releases(ctx context.Context) ([]Version, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.list != nil && time.Since(v.fetched) < time.Hour {
		return v.list, nil
	}
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, manifestURL, nil)
	req.Header.Set("User-Agent", "Craftarr/2")
	resp, err := v.client.Do(req)
	if err != nil {
		if v.list != nil {
			return v.list, nil // dernière liste connue plutôt qu'une erreur
		}
		return nil, fmt.Errorf("manifeste Mojang : %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("manifeste Mojang : HTTP %d", resp.StatusCode)
	}
	var m struct {
		Versions []struct {
			ID, Type, ReleaseTime string
		}
	}
	if err := json.NewDecoder(resp.Body).Decode(&m); err != nil {
		return nil, fmt.Errorf("manifeste Mojang : %w", err)
	}
	out := make([]Version, 0, 128)
	for _, x := range m.Versions {
		if x.Type == "release" {
			out = append(out, Version{ID: x.ID, ReleaseTime: x.ReleaseTime, Java: RequiredJava(x.ID)})
		}
	}
	v.list, v.fetched = out, time.Now()
	return out, nil
}

// doneLine : ligne de log qui signale qu'un serveur Minecraft est prêt à accueillir des joueurs.
var doneLine = regexp.MustCompile(`Done \([0-9.,]+s\)! For help, type`)

// launchLine : l'image a fini de préparer le serveur et lance Java. Forge et NeoForge récents ont leur propre
// script de lancement, annoncé autrement.
var launchLine = regexp.MustCompile(`\[init\] (Starting the Minecraft server|Using Forge supplied run\.sh|Starting CurseForge server|Running FTB )`)

// ansi : séquences de couleur des terminaux, retirées des lignes de console.
var ansi = regexp.MustCompile(`\x1b\[[0-9;?]*[A-Za-z]`)

func cleanLine(s string) string {
	if strings.IndexByte(s, 0x1b) >= 0 {
		s = ansi.ReplaceAllString(s, "")
	}
	return s
}
