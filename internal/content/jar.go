package content

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"io"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/BurntSushi/toml"
)

// Lecture des métadonnées d'un mod (fabric.mod.json, quilt.mod.json, mods.toml, neoforge.mods.toml), pour
// trouver les dépendances absentes. Les jars imbriqués comptent : ils fournissent leurs propres identifiants.

type JarInfo struct {
	IDs        []string // identifiants fournis, jars imbriqués compris
	Requires   []string // dépendances obligatoires côté serveur
	ClientOnly bool
	Name       string
	Version    string
}

// builtinIDs : fournis par le jeu ou par le loader.
var builtinIDs = map[string]bool{"minecraft": true, "java": true, "forge": true, "neoforge": true, "fml": true, "javafml": true, "lowcodefml": true,
	"mixinextras": true, "fabricloader": true, "fabric-loader": true, "quilt_loader": true, "quilt-loader": true}

const (
	maxNested  = 3
	maxMeta    = 2 << 20
	maxInnerMB = 64
)

// ReadJar lit un jar ; nil s'il n'a pas de métadonnées connues. loader : celles de ce loader d'abord (jars
// compatibles avec plusieurs).
func ReadJar(file, loader string) *JarInfo {
	z, err := zip.OpenReader(file)
	if err != nil {
		return nil
	}
	defer z.Close()
	return readJar(&z.Reader, loader, 0)
}

var (
	pluginName  = regexp.MustCompile(`(?m)^name:\s*["']?([^"'\r\n#]+)`)
	pluginVer   = regexp.MustCompile(`(?m)^version:\s*["']?([^"'\r\n#]+)`)
	manifestVer = regexp.MustCompile(`(?m)^Implementation-Version:\s*(\S+)`)
)

// JarName : nom et version qu'un mod ou un plugin se donne ; vides s'il n'en dit rien.
func JarName(file, loader string) (name, version string) {
	z, err := zip.OpenReader(file)
	if err != nil {
		return "", ""
	}
	defer z.Close()
	first := func(re *regexp.Regexp, files ...string) string {
		for _, n := range files {
			if f, err := z.Open(n); err == nil {
				b, _ := io.ReadAll(io.LimitReader(f, maxMeta))
				f.Close()
				if m := re.FindSubmatch(b); m != nil {
					return strings.TrimSpace(string(m[1]))
				}
			}
		}
		return ""
	}
	if j := readJar(&z.Reader, loader, maxNested); j != nil { // sans ouvrir les jars imbriqués
		name, version = j.Name, j.Version
	}
	plugin := []string{"paper-plugin.yml", "plugin.yml"}
	if name == "" || strings.Contains(name, "${") { // « ${mod_name} » : trou oublié par l'auteur
		name = first(pluginName, plugin...)
	}
	if version == "" {
		version = first(pluginVer, plugin...)
	}
	if strings.Contains(version, "${") { // « ${file.jarVersion} » : Forge la prend dans le manifeste
		version = first(manifestVer, "META-INF/MANIFEST.MF")
	}
	return name, version
}

func readJar(z *zip.Reader, loader string, depth int) *JarInfo {
	files := map[string]*zip.File{}
	for _, f := range z.File {
		files[f.Name] = f
	}
	read := func(name string, limit int64) []byte {
		f := files[name]
		if f == nil || int64(f.UncompressedSize64) > limit {
			return nil
		}
		r, err := f.Open()
		if err != nil {
			return nil
		}
		defer r.Close()
		b, err := io.ReadAll(io.LimitReader(r, limit))
		if err != nil {
			return nil
		}
		return b
	}
	order := []string{"neoforge", "forge", "quilt", "fabric"}
	switch loader {
	case "fabric":
		order = []string{"fabric", "quilt", "neoforge", "forge"}
	case "quilt":
		order = []string{"quilt", "fabric", "neoforge", "forge"}
	case "forge":
		order = []string{"forge", "neoforge", "quilt", "fabric"}
	}
	metaFile := map[string]string{"neoforge": "META-INF/neoforge.mods.toml", "forge": "META-INF/mods.toml", "quilt": "quilt.mod.json", "fabric": "fabric.mod.json"}
	var info *JarInfo
	var nested []string
	unread := false // fiche du loader présente, mais illisible
	for _, l := range order {
		b := read(metaFile[l], maxMeta)
		if b == nil {
			continue
		}
		switch l {
		case "fabric":
			info, nested = fromFabric(b)
		case "quilt":
			info, nested = fromQuilt(b)
		default:
			info = fromToml(string(b))
		}
		if info != nil {
			if unread { // jar universel : ce que demande la fiche d'un autre loader ne concerne pas celui-ci
				info.Requires = nil
			}
			break
		}
		unread = unread || l == loader
	}
	if b := read("META-INF/jarjar/metadata.json", maxMeta); b != nil {
		var m struct {
			Jars []struct {
				Path string `json:"path"`
			} `json:"jars"`
		}
		json.Unmarshal(b, &m)
		for _, j := range m.Jars {
			nested = append(nested, j.Path)
		}
	}
	if depth < maxNested {
		for _, n := range nested {
			b := read(n, maxInnerMB<<20)
			if b == nil {
				continue
			}
			iz, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
			if err != nil {
				continue
			}
			if in := readJar(iz, loader, depth+1); in != nil {
				if info == nil {
					info = &JarInfo{}
				}
				info.IDs = append(info.IDs, in.IDs...)
			}
		}
	}
	return info
}

func fromFabric(b []byte) (*JarInfo, []string) {
	var j struct {
		ID, Name, Environment string
		Version               any
		Provides              []string
		Depends               map[string]any
		Jars                  []struct{ File string }
	}
	if json.Unmarshal(lenientJSON(b), &j) != nil || j.ID == "" {
		return nil, nil
	}
	out := &JarInfo{IDs: append([]string{j.ID}, j.Provides...), Name: j.Name, ClientOnly: j.Environment == "client"}
	out.Version, _ = j.Version.(string)
	for id := range j.Depends {
		out.Requires = append(out.Requires, id)
	}
	slices.Sort(out.Requires)
	var nested []string
	for _, x := range j.Jars {
		nested = append(nested, x.File)
	}
	return out, nested
}

func fromQuilt(b []byte) (*JarInfo, []string) {
	var j struct {
		Loader struct {
			ID       string
			Version  string
			Provides []json.RawMessage
			Depends  []json.RawMessage
			Jars     []string
			Metadata struct{ Name string }
		} `json:"quilt_loader"`
		Minecraft struct{ Environment string }
	}
	if json.Unmarshal(lenientJSON(b), &j) != nil || j.Loader.ID == "" {
		return nil, nil
	}
	// une entrée est un identifiant, ou un objet { id, optional }
	id := func(raw json.RawMessage) (string, bool) {
		var s string
		if json.Unmarshal(raw, &s) == nil {
			return s, false
		}
		var o struct {
			ID       string
			Optional any
		}
		json.Unmarshal(raw, &o)
		return o.ID, o.Optional != nil && o.Optional != false
	}
	out := &JarInfo{IDs: []string{j.Loader.ID}, Name: j.Loader.Metadata.Name, Version: j.Loader.Version, ClientOnly: j.Minecraft.Environment == "client"}
	for _, r := range j.Loader.Provides {
		if s, _ := id(r); s != "" {
			out.IDs = append(out.IDs, s)
		}
	}
	for _, r := range j.Loader.Depends {
		if s, opt := id(r); s != "" && !opt {
			out.Requires = append(out.Requires, s[strings.LastIndexByte(s, ':')+1:]) // « groupe:id »
		}
	}
	return out, j.Loader.Jars
}

var (
	tomlArray = regexp.MustCompile(`^\[\[\s*([^\]]+?)\s*\]\]`)
	tomlKV    = regexp.MustCompile(`^"?([A-Za-z0-9_.-]+)"?\s*=\s*(.*)$`)
	tomlStr   = regexp.MustCompile(`^"((?:[^"\\]|\\.)*)"|^'([^']*)'`)
)

type dep = map[string]string

// tomlTables lit un tableau de tables, écrit « [[x]] » ou « x = [ {…}, {…} ] ».
func tomlTables(v any) []dep {
	var out []dep
	add := func(m map[string]any) {
		d := dep{}
		for k, x := range m {
			switch x := x.(type) {
			case string:
				d[k] = x
			case bool:
				d[k] = strconv.FormatBool(x)
			}
		}
		out = append(out, d)
	}
	switch v := v.(type) {
	case []map[string]any:
		for _, m := range v {
			add(m)
		}
	case []any:
		for _, x := range v {
			if m, ok := x.(map[string]any); ok {
				add(m)
			}
		}
	}
	return out
}

func fromToml(text string) *JarInfo {
	var doc map[string]any
	if _, err := toml.Decode(strings.TrimPrefix(text, "\ufeff"), &doc); err != nil {
		return modsInfo(looseToml(text))
	}
	var deps []dep
	if m, ok := doc["dependencies"].(map[string]any); ok {
		for _, v := range m {
			deps = append(deps, tomlTables(v)...)
		}
	}
	client, _ := doc["clientSideOnly"].(bool)
	return modsInfo(tomlTables(doc["mods"]), deps, client)
}

// looseToml : des mods publient un TOML invalide que leur loader accepte ; on en lit les tables [[mods]] et
// [[dependencies.x]].
func looseToml(text string) (mods, deps []dep, clientOnly bool) {
	cur := dep{}
	top := cur
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	for i := 0; i < len(lines); i++ {
		l := strings.TrimSpace(lines[i])
		if l == "" || l[0] == '#' {
			continue
		}
		if m := tomlArray.FindStringSubmatch(l); m != nil {
			cur = dep{}
			if m[1] == "mods" {
				mods = append(mods, cur)
			} else if strings.HasPrefix(m[1], "dependencies.") {
				deps = append(deps, cur)
			}
			continue
		}
		if l[0] == '[' {
			cur = dep{}
			continue
		}
		m := tomlKV.FindStringSubmatch(l)
		if m == nil {
			continue
		}
		v := m[2]
		skipTo := ""
		switch {
		case strings.HasPrefix(v, "'''") || strings.HasPrefix(v, `"""`):
			if q := v[:3]; !strings.Contains(v[3:], q) {
				skipTo = q
			}
		case strings.HasPrefix(v, "[") && !strings.Contains(v, "]"):
			skipTo = "]"
		default:
			if q := tomlStr.FindStringSubmatch(v); q != nil {
				cur[m[1]] = q[1] + q[2]
			} else {
				v, _, _ = strings.Cut(v, "#")
				cur[m[1]] = strings.TrimSpace(v)
			}
		}
		if skipTo != "" {
			for i++; i < len(lines) && !strings.Contains(lines[i], skipTo); i++ {
			}
		}
	}
	return mods, deps, top["clientSideOnly"] == "true"
}

func modsInfo(mods, deps []dep, clientOnly bool) *JarInfo {
	out := &JarInfo{}
	for _, m := range mods {
		if m["modId"] != "" {
			out.IDs = append(out.IDs, m["modId"])
		}
	}
	if len(out.IDs) == 0 {
		return nil
	}
	out.Name, out.Version, out.ClientOnly = mods[0]["displayName"], mods[0]["version"], clientOnly
	for _, d := range deps {
		required := strings.EqualFold(d["type"], "required") || (d["type"] == "" && d["mandatory"] == "true")
		if d["modId"] != "" && required && !strings.EqualFold(d["side"], "CLIENT") {
			out.Requires = append(out.Requires, d["modId"])
		}
	}
	slices.Sort(out.Requires)
	return out
}

// lenientJSON : des mods publient un JSON avec commentaires, virgules en trop ou retours à la ligne dans les
// textes, que leur loader accepte.
func lenientJSON(b []byte) []byte {
	b = bytes.TrimPrefix(b, []byte("\xef\xbb\xbf"))
	if json.Valid(b) {
		return b
	}
	var out []byte
	in := false
	for i := 0; i < len(b); i++ {
		c := b[i]
		if in {
			switch {
			case c == '\\' && i+1 < len(b):
				out = append(out, c, b[i+1])
				i++
				continue
			case c == '"':
				in = false
			case c == '\n':
				out = append(out, '\\', 'n')
				continue
			case c == '\t':
				out = append(out, '\\', 't')
				continue
			case c == '\r':
				continue
			}
			out = append(out, c)
			continue
		}
		if c == '/' && i+1 < len(b) && b[i+1] == '/' {
			for i < len(b) && b[i] != '\n' {
				i++
			}
			continue
		}
		if c == '/' && i+1 < len(b) && b[i+1] == '*' {
			end := bytes.Index(b[i+2:], []byte("*/"))
			if end < 0 {
				break
			}
			i += end + 3
			continue
		}
		in = c == '"'
		out = append(out, c)
	}
	return trailingComma.ReplaceAll(out, []byte("$1"))
}

var trailingComma = regexp.MustCompile(`,(\s*[}\]])`)

// Missing : dépendance obligatoire qu'aucun mod présent ne fournit.
type Missing struct {
	ID       string   `json:"id"`
	NeededBy []string `json:"neededBy"`
	Files    []string `json:"-"` // fichiers de ces mods
}

// MissingDeps compare ce que les jars demandent à ce qu'ils fournissent.
func MissingDeps(jars map[string]*JarInfo) []Missing {
	norm := depID
	have := map[string]bool{}
	for _, j := range jars {
		if j.ClientOnly { // ignoré par le loader d'un serveur : il ne demande et ne fournit rien
			continue
		}
		for _, id := range j.IDs {
			have[norm(id)] = true
		}
	}
	need := map[string]*Missing{}
	for file, j := range jars {
		if j.ClientOnly {
			continue
		}
		for _, id := range j.Requires {
			n := norm(id)
			if builtinIDs[strings.ToLower(id)] || have[n] || (strings.HasPrefix(n, "fabric_") && have["fabric_api"]) || (n == "fabric" && have["fabric_api"]) {
				continue
			}
			if need[n] == nil {
				need[n] = &Missing{ID: id}
			}
			need[n].Files = append(need[n].Files, file)
			name := j.Name
			if name == "" {
				name = strings.TrimSuffix(path.Base(file), ".jar")
			}
			if !slices.Contains(need[n].NeededBy, name) {
				need[n].NeededBy = append(need[n].NeededBy, name)
			}
		}
	}
	out := []Missing{}
	for _, m := range need {
		slices.Sort(m.NeededBy)
		out = append(out, *m)
	}
	slices.SortFunc(out, func(a, b Missing) int { return strings.Compare(a.ID, b.ID) })
	return out
}
