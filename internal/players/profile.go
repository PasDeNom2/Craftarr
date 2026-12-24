package players

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/craftarr/craftarr/v2/internal/level"
	"github.com/craftarr/craftarr/v2/internal/nbt"
)

// Count : un identifiant de Minecraft et sa valeur.
type Count struct {
	ID    string `json:"id"`
	Value int64  `json:"value"`
}

// Stats : statistiques tenues par Minecraft.
type Stats struct {
	PlaySeconds  int64   `json:"playSeconds"`
	Deaths       int64   `json:"deaths"`
	MobKills     int64   `json:"mobKills"`
	PlayerKills  int64   `json:"playerKills"`
	DamageDealt  int64   `json:"damageDealt" doc:"Points de vie"`
	DamageTaken  int64   `json:"damageTaken" doc:"Points de vie"`
	Jumps        int64   `json:"jumps"`
	Meters       int64   `json:"meters"`
	BlocksMined  int64   `json:"blocksMined"`
	ItemsCrafted int64   `json:"itemsCrafted"`
	TopMined     []Count `json:"topMined"`
	TopKilled    []Count `json:"topKilled"`
	TopCrafted   []Count `json:"topCrafted"`
	TopUsed      []Count `json:"topUsed"`
	Distances    []Count `json:"distances" doc:"En mètres"`
}

type Advancement struct {
	ID string `json:"id"`
	At int64  `json:"at"`
}

type Enchant struct {
	ID    string `json:"id"`
	Level int    `json:"level"`
}

type Item struct {
	Slot     int       `json:"slot"`
	ID       string    `json:"id"`
	Count    int       `json:"count"`
	Name     string    `json:"name,omitempty" doc:"Nom donné à l'enclume"`
	Damage   int       `json:"damage,omitempty"`
	Enchants []Enchant `json:"enchants,omitempty"`
}

// Data : le fichier du joueur (vie, position, inventaire), écrit par Minecraft à chaque sauvegarde du monde.
type Data struct {
	SavedAt    int64           `json:"savedAt"`
	Health     float64         `json:"health"`
	MaxHealth  float64         `json:"maxHealth"`
	Food       int             `json:"food"`
	XPLevel    int             `json:"xpLevel"`
	XPProgress float64         `json:"xpProgress"`
	GameMode   int             `json:"gameMode" doc:"0 survie, 1 créatif, 2 aventure, 3 spectateur"`
	Dimension  string          `json:"dimension"`
	Pos        []float64       `json:"pos"`
	DeathPos   []float64       `json:"deathPos,omitempty"`
	DeathDim   string          `json:"deathDim,omitempty"`
	Selected   int             `json:"selected"`
	Inventory  []Item          `json:"inventory"`
	Equipment  map[string]Item `json:"equipment" doc:"head, chest, legs, feet, offhand"`
	EnderChest []Item          `json:"enderChest"`
}

// Profile : ce que le monde sait d'un joueur ; chaque partie manque si le fichier n'existe pas.
type Profile struct {
	Name         string        `json:"name"`
	UUID         string        `json:"uuid"`
	Stats        *Stats        `json:"stats,omitempty"`
	Data         *Data         `json:"data,omitempty"`
	Advancements []Advancement `json:"advancements"`
	InProgress   int           `json:"inProgress" doc:"Progrès commencés"`
}

var uuidRe = regexp.MustCompile(`^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$`)

// Profile lit la fiche d'un joueur dans le monde du serveur.
func (s *Service) Profile(ctx context.Context, srvID, name string) (*Profile, error) {
	if !validName.MatchString(name) {
		return nil, ErrBadName
	}
	dir := s.mgr.ServerDir(srvID)
	p := &Profile{Name: name, Advancements: []Advancement{}}
	known, err := s.st.Players(ctx, srvID)
	if err != nil {
		return nil, err
	}
	found := false
	for _, k := range known {
		if strings.EqualFold(k.Name, name) {
			p.Name, p.UUID, found = k.Name, k.UUID, true
		}
	}
	for _, l := range []string{"whitelist.json", "ops.json", "banned-players.json"} { // inscrit mais jamais venu
		for _, e := range readList(dir, l) {
			if !found && strings.EqualFold(e.Name, name) {
				p.Name, p.UUID, found = e.Name, e.UUID, true
			}
		}
	}
	for _, e := range readList(dir, "usercache.json") { // l'UUID que ce serveur utilise (différent hors ligne)
		if strings.EqualFold(e.Name, name) && e.UUID != "" {
			p.UUID, found = e.UUID, true
			break
		}
	}
	if !found {
		return nil, ErrNotSeen
	}
	p.UUID = strings.ToLower(p.UUID)
	if !uuidRe.MatchString(p.UUID) {
		return p, nil
	}
	read, done, err := worldFiles(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return p, nil
	}
	if err != nil {
		return nil, err
	}
	defer done()
	if b, _ := read(statsFiles(p.UUID)...); b != nil {
		p.Stats = parseStats(b)
	}
	if b, _ := read("players/advancements/"+p.UUID+".json", "advancements/"+p.UUID+".json"); b != nil {
		p.Advancements, p.InProgress = parseAdvancements(b)
	}
	if b, at := read(dataFiles(p.UUID)...); b != nil {
		if f, err := nbt.Decode(b); err == nil {
			p.Data = parseData(f.Root)
			p.Data.SavedAt = at.UnixMilli()
		}
	}
	return p, nil
}

// Minecraft 26 range ces dossiers sous players/
func statsFiles(uuid string) []string {
	return []string{"players/stats/" + uuid + ".json", "stats/" + uuid + ".json"}
}
func dataFiles(uuid string) []string {
	return []string{"players/data/" + uuid + ".dat", "playerdata/" + uuid + ".dat"}
}

// worldFiles ouvre le monde du serveur : read renvoie le premier fichier présent et sa date.
func worldFiles(dir string) (read func(...string) ([]byte, time.Time), done func(), err error) {
	root, err := os.OpenRoot(filepath.Join(dir, level.Name(dir)))
	if err != nil {
		return nil, nil, err
	}
	return func(paths ...string) ([]byte, time.Time) {
		for _, f := range paths {
			if fi, err := root.Stat(f); err == nil && fi.Mode().IsRegular() && fi.Size() < 16<<20 {
				if b, err := root.ReadFile(f); err == nil {
					return b, fi.ModTime()
				}
			}
		}
		return nil, time.Time{}
	}, func() { root.Close() }, nil
}

func top(m map[string]int64, n int) []Count {
	out := make([]Count, 0, len(m))
	for k, v := range m {
		out = append(out, Count{k, v})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Value != out[j].Value {
			return out[i].Value > out[j].Value
		}
		return out[i].ID < out[j].ID
	})
	return out[:min(n, len(out))]
}

func total(m map[string]int64) (n int64) {
	for _, v := range m {
		n += v
	}
	return
}

func parseStats(b []byte) *Stats {
	var raw struct {
		Stats map[string]map[string]int64 `json:"stats"`
	}
	if json.Unmarshal(b, &raw) != nil || raw.Stats == nil {
		return nil
	}
	custom := raw.Stats["minecraft:custom"]
	g := func(k string) int64 { return custom["minecraft:"+k] }
	st := &Stats{
		PlaySeconds: max(g("play_time"), g("play_one_minute")) / 20, Deaths: g("deaths"), MobKills: g("mob_kills"), PlayerKills: g("player_kills"),
		DamageDealt: g("damage_dealt") / 10, DamageTaken: g("damage_taken") / 10, Jumps: g("jump"),
		BlocksMined: total(raw.Stats["minecraft:mined"]), ItemsCrafted: total(raw.Stats["minecraft:crafted"]),
		TopMined: top(raw.Stats["minecraft:mined"], 8), TopKilled: top(raw.Stats["minecraft:killed"], 8),
		TopCrafted: top(raw.Stats["minecraft:crafted"], 8), TopUsed: top(raw.Stats["minecraft:used"], 8),
	}
	dist := map[string]int64{}
	for k, v := range custom {
		if d, ok := strings.CutSuffix(strings.TrimPrefix(k, "minecraft:"), "_one_cm"); ok && v >= 100 {
			dist[d] = v / 100
			if d != "fall" {
				st.Meters += v / 100
			}
		}
	}
	st.Distances = top(dist, 20)
	return st
}

func parseAdvancements(b []byte) ([]Advancement, int) {
	out := []Advancement{}
	var raw map[string]json.RawMessage
	if json.Unmarshal(b, &raw) != nil {
		return out, 0
	}
	started := 0
	for id, m := range raw {
		if id == "DataVersion" || strings.Contains(id, ":recipes/") {
			continue
		}
		var a struct {
			Done     bool              `json:"done"`
			Criteria map[string]string `json:"criteria"`
		}
		if json.Unmarshal(m, &a) != nil {
			continue
		}
		if !a.Done {
			started++
			continue
		}
		var at int64
		for _, d := range a.Criteria {
			if t, err := time.Parse("2006-01-02 15:04:05 -0700", d); err == nil {
				at = max(at, t.UnixMilli())
			}
		}
		out = append(out, Advancement{id, at})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].At != out[j].At {
			return out[i].At > out[j].At
		}
		return out[i].ID < out[j].ID
	})
	return out, started
}

// text : nom personnalisé, en NBT (1.21.5 et plus) ou en JSON dans une chaîne.
func text(v any) string {
	switch n := v.(type) {
	case string:
		var j any
		if (strings.HasPrefix(n, "{") || strings.HasPrefix(n, "[") || strings.HasPrefix(n, `"`)) && json.Unmarshal([]byte(n), &j) == nil {
			return textJSON(j)
		}
		return n
	case nbt.Compound:
		out := n.Str("text")
		for _, e := range n.List("extra") {
			out += text(e)
		}
		return out
	case nbt.List:
		out := ""
		for _, e := range n.Items {
			out += text(e)
		}
		return out
	}
	return ""
}

func textJSON(j any) string {
	switch n := j.(type) {
	case string:
		return n
	case []any:
		out := ""
		for _, e := range n {
			out += textJSON(e)
		}
		return out
	case map[string]any:
		out, _ := n["text"].(string)
		return out + textJSON(n["extra"])
	}
	return ""
}

func num(c nbt.Compound, keys ...string) float64 {
	for _, k := range keys {
		if v, ok := c.Num(k); ok {
			if math.IsNaN(v) || math.IsInf(v, 0) { // JSON ne sait pas les écrire
				return 0
			}
			return v
		}
	}
	return 0
}

func item(v any) (Item, bool) {
	c, _ := v.(nbt.Compound)
	id := c.Str("id")
	if id == "" || id == "minecraft:air" {
		return Item{}, false
	}
	it := Item{ID: id, Slot: int(num(c, "Slot")), Count: 1}
	if n := num(c, "count", "Count"); n > 0 {
		it.Count = int(n)
	}
	comp, tag := c.Compound("components"), c.Compound("tag")
	if n := comp.Get("minecraft:custom_name"); n != nil {
		it.Name = text(n)
	} else {
		it.Name = text(tag.Compound("display").Get("Name"))
	}
	it.Damage = int(num(comp, "minecraft:damage"))
	if it.Damage == 0 {
		it.Damage = int(num(tag, "Damage"))
	}
	ench := comp.Compound("minecraft:enchantments")
	if len(ench) == 0 {
		ench = comp.Compound("minecraft:stored_enchantments")
	}
	if l := ench.Compound("levels"); l != nil { // 1.20.5 à 1.21.4
		ench = l
	}
	for _, f := range ench {
		if n, ok := nbt.Number(f.Value); ok && f.Name != "show_in_tooltip" {
			it.Enchants = append(it.Enchants, Enchant{f.Name, int(n)})
		}
	}
	for _, k := range []string{"Enchantments", "StoredEnchantments"} {
		for _, e := range tag.List(k) {
			ec, _ := e.(nbt.Compound)
			it.Enchants = append(it.Enchants, Enchant{ec.Str("id"), int(num(ec, "lvl"))})
		}
	}
	return it, true
}

func items(l []any) []Item {
	out := []Item{}
	for _, v := range l {
		if it, ok := item(v); ok {
			out = append(out, it)
		}
	}
	return out
}

func coords(l []any) []float64 {
	out := []float64{}
	for _, v := range l {
		if n, ok := nbt.Number(v); ok && !math.IsNaN(n) && !math.IsInf(n, 0) {
			out = append(out, math.Round(n*10)/10)
		}
	}
	return out
}

func parseData(r nbt.Compound) *Data {
	d := &Data{Health: num(r, "Health"), MaxHealth: 20, Food: int(num(r, "foodLevel")), XPLevel: int(num(r, "XpLevel")), XPProgress: num(r, "XpP"),
		GameMode: int(num(r, "playerGameType")), Pos: coords(r.List("Pos")), Selected: int(num(r, "SelectedItemSlot")),
		Inventory: []Item{}, Equipment: map[string]Item{}, EnderChest: items(r.List("EnderItems"))}
	switch dim := r.Get("Dimension").(type) {
	case string:
		d.Dimension = dim
	case int32: // avant 1.16
		d.Dimension = map[int32]string{-1: "minecraft:the_nether", 0: "minecraft:overworld", 1: "minecraft:the_end"}[dim]
	}
	eq := r.Compound("equipment") // 1.21.5 et plus
	for _, k := range []string{"head", "chest", "legs", "feet", "offhand"} {
		if it, ok := item(eq.Get(k)); ok {
			d.Equipment[k] = it
		}
	}
	old := map[int]string{100: "feet", 101: "legs", 102: "chest", 103: "head", -106: "offhand"}
	for _, it := range items(r.List("Inventory")) {
		if k := old[it.Slot]; k != "" {
			d.Equipment[k] = it
		} else if it.Slot >= 0 && it.Slot < 36 {
			d.Inventory = append(d.Inventory, it)
		}
	}
	for _, k := range []string{"attributes", "Attributes"} {
		for _, v := range r.List(k) {
			a, _ := v.(nbt.Compound)
			if id := a.Str("id") + a.Str("Name"); strings.HasSuffix(id, "max_health") || strings.HasSuffix(id, "maxHealth") {
				if n := num(a, "base", "Base"); n > 0 {
					d.MaxHealth = n
				}
			}
		}
	}
	d.MaxHealth = max(d.MaxHealth, math.Ceil(d.Health))
	if dl := r.Compound("LastDeathLocation"); dl != nil {
		d.DeathDim = dl.Str("dimension")
		if p, ok := dl.Get("pos").([]int32); ok && len(p) == 3 {
			d.DeathPos = []float64{float64(p[0]), float64(p[1]), float64(p[2])}
		}
	}
	return d
}
