// Package diag : rapports de plantage et journaux d'un serveur, leur résumé, et leur partage sur mclo.gs.
package diag

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	MaxRead  = 2 << 20  // affiché dans l'interface
	MaxShare = 10 << 20 // limite de mclo.gs
)

var (
	ErrNotFound = errors.New("fichier introuvable")
	ErrEmpty    = errors.New("ce fichier est vide")

	nameRe = regexp.MustCompile(`^(crash-reports/[^/\\]+\.txt|logs/(latest\.log|[^/\\]+\.log\.gz))$`)
)

// Report : un rapport de plantage ou un journal.
type Report struct {
	Name string `json:"name"`
	Kind string `json:"kind" enum:"crash,log"`
	Size int64  `json:"size"`
	At   int64  `json:"at"`
}

// Summary : l'essentiel d'un rapport de plantage.
type Summary struct {
	Description string `json:"description,omitempty"`
	Exception   string `json:"exception,omitempty"`
	Mod         string `json:"mod,omitempty" doc:"Mod en cause probable"`
	Frame       string `json:"frame,omitempty" doc:"Ligne qui le désigne"`
}

// Content : un fichier et son résumé.
type Content struct {
	Report
	Text      string   `json:"text"`
	Truncated bool     `json:"truncated"`
	Summary   *Summary `json:"summary,omitempty"`
	Issues    []Issue  `json:"issues,omitempty" doc:"Problèmes connus et mods en cause"`
}

// List : rapports et journaux du serveur, du plus récent au plus ancien.
func List(dir string) ([]Report, error) {
	out := []Report{}
	root, err := os.OpenRoot(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	defer root.Close()
	for _, d := range []string{"crash-reports", "logs"} {
		h, err := root.Open(d)
		if err != nil {
			continue
		}
		des, _ := h.ReadDir(-1)
		h.Close()
		for _, de := range des {
			name := d + "/" + de.Name()
			fi, err := de.Info()
			if err != nil || !fi.Mode().IsRegular() || !nameRe.MatchString(name) {
				continue
			}
			kind := "log"
			if d == "crash-reports" {
				kind = "crash"
			}
			out = append(out, Report{name, kind, fi.Size(), fi.ModTime().UnixMilli()})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].At != out[j].At {
			return out[i].At > out[j].At
		}
		return out[i].Name > out[j].Name
	})
	return out, nil
}

func read(dir, name string, max int64) (Report, []byte, bool, error) {
	var r Report
	if !nameRe.MatchString(name) {
		return r, nil, false, ErrNotFound
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return r, nil, false, ErrNotFound
	}
	defer root.Close()
	fi, err := root.Lstat(name)
	if err != nil || !fi.Mode().IsRegular() { // pas de lien ni de tube nommé
		return r, nil, false, ErrNotFound
	}
	f, err := root.Open(name)
	if err != nil {
		return r, nil, false, ErrNotFound
	}
	defer f.Close()
	r = Report{name, "log", fi.Size(), fi.ModTime().UnixMilli()}
	if strings.HasPrefix(name, "crash-reports/") {
		r.Kind = "crash"
	}
	var src io.Reader = f
	if strings.HasSuffix(name, ".gz") {
		z, err := gzip.NewReader(f)
		if err != nil {
			return r, nil, false, fmt.Errorf("archive illisible : %w", err)
		}
		src = z
	}
	b, err := io.ReadAll(io.LimitReader(src, max+1)) // borne aussi la décompression
	if err != nil {
		return r, nil, false, fmt.Errorf("lecture : %w", err)
	}
	cut := int64(len(b)) > max
	if cut {
		b = b[:max]
		for len(b) > 0 && !utf8.RuneStart(b[len(b)-1]) {
			b = b[:len(b)-1]
		}
		if len(b) > 0 && b[len(b)-1] >= utf8.RuneSelf {
			b = b[:len(b)-1]
		}
	}
	return r, bytes.ToValidUTF8(b, []byte("\uFFFD")), cut, nil
}

// Read : contenu d'un rapport, 2 Mio au plus.
func Read(dir, name string) (*Content, error) {
	r, b, cut, err := read(dir, name, MaxRead)
	if err != nil {
		return nil, err
	}
	c := &Content{Report: r, Text: string(b), Truncated: cut}
	if r.Kind == "crash" {
		c.Summary = Summarize(c.Text)
	}
	var scan Scanner
	for l := range strings.Lines(c.Text) {
		scan.Line(strings.TrimRight(l, "\r\n"))
	}
	c.Issues = scan.Issues()
	return c, nil
}

// ---- résumé d'un plantage ----

var (
	descRe  = regexp.MustCompile(`^Description:\s*(.+)$`)
	excRe   = regexp.MustCompile(`^(?:Caused by:\s*)?(?:[a-z_][\w$]*\.)+[A-Z][\w$]*(?::\s.*|:)?$`)
	excName = regexp.MustCompile(`(Exception|Error|Throwable)(:|$)`)
	frameRe = regexp.MustCompile(`^\s*at\s+(.+)$`)
	layerRe = regexp.MustCompile(`^(TRANSFORMER|MC-BOOTSTRAP|PLUGIN)/([^/@]+)@[^/]*/`)
	jarRe   = regexp.MustCompile(`(?i)~?\[([^/\]]+?\.jar)[^\]]*\]`)
	coreJar = regexp.MustCompile(`(?i)^(server|minecraft|forge|neoforge|paper|purpur|spigot|bukkit|fabric-loader|quilt-loader)([-_.]|$)`)
	loader  = regexp.MustCompile(`(?i)^[a-z0-9_-]+//`)
)

var coreModules = map[string]bool{"minecraft": true, "forge": true, "neoforge": true, "fmlcore": true, "javafmllanguage": true, "lowcodelanguage": true,
	"mclanguage": true, "modlauncher": true, "securejarhandler": true, "bootstraplauncher": true}

var corePackages = []string{"java.", "javax.", "sun.", "jdk.", "com.sun.", "net.minecraft.", "com.mojang.", "io.netty.", "org.apache.", "com.google.",
	"org.slf4j.", "org.lwjgl.", "it.unimi.", "org.spongepowered.", "cpw.mods.", "net.minecraftforge.", "net.neoforged.", "net.fabricmc.",
	"org.quiltmc.", "io.papermc.", "com.destroystokyo.", "org.bukkit.", "org.spigotmc.", "knot."}

// Summarize extrait la description, l'exception et le mod probablement en cause.
func Summarize(text string) *Summary {
	s := &Summary{}
	sc := bufio.NewScanner(strings.NewReader(text))
	sc.Buffer(nil, 1<<20)
	for sc.Scan() {
		l := strings.TrimRight(sc.Text(), "\r ")
		if s.Description == "" {
			if m := descRe.FindStringSubmatch(l); m != nil {
				s.Description = m[1]
				continue
			}
		}
		if s.Exception == "" {
			if excRe.MatchString(l) && excName.MatchString(l) {
				s.Exception = l
			}
			continue
		}
		if m := frameRe.FindStringSubmatch(l); m != nil {
			if mod := guilty(m[1]); mod != "" {
				s.Mod, s.Frame = mod, m[1]
				break
			}
		}
	}
	if *s == (Summary{}) {
		return nil
	}
	return s
}

// guilty : mod désigné par une ligne de pile, vide pour Minecraft, Java et les loaders.
func guilty(frame string) string {
	if m := layerRe.FindStringSubmatch(frame); m != nil { // Java 17+ : TRANSFORMER/modid@1.2.3/pkg.Classe…
		id := strings.ToLower(m[2])
		if m[1] == "MC-BOOTSTRAP" || coreModules[id] || strings.HasPrefix(id, "java.") || strings.HasPrefix(id, "jdk.") {
			return ""
		}
		return m[2]
	}
	if m := jarRe.FindStringSubmatch(frame); m != nil && !coreJar.MatchString(m[1]) && !strings.HasPrefix(m[1], "?") {
		cls := loader.ReplaceAllString(frame, "")
		core := false
		for _, p := range corePackages {
			core = core || strings.HasPrefix(cls, p)
		}
		if !core {
			return m[1]
		}
	}
	cls, _, _ := strings.Cut(loader.ReplaceAllString(frame, ""), "(")
	for _, p := range corePackages {
		if strings.HasPrefix(cls, p) {
			return ""
		}
	}
	seg := strings.Split(cls, ".")
	if len(seg) < 3 { // classe obscurcie de Minecraft (« abc.a ») : ne désigne personne
		return ""
	}
	return strings.Join(seg[:min(3, len(seg)-1)], ".")
}

// ---- partage ----

// Insight : une remarque de l'analyse automatique de mclo.gs.
type Insight struct {
	Label     string   `json:"label"`
	Message   string   `json:"message"`
	Solutions []string `json:"solutions"`
}

type Shared struct {
	URL       string    `json:"url"`
	Truncated bool      `json:"truncated"`
	Insights  []Insight `json:"insights"`
}

// API : adresse de mclo.gs (remplacée dans les tests).
var API = "https://api.mclo.gs/1"

var client = &http.Client{Timeout: 20 * time.Second}

// Share publie un fichier sur mclo.gs : quiconque a le lien peut le lire. mclo.gs masque lui-même les adresses IP.
func Share(ctx context.Context, dir, name string) (*Shared, error) {
	_, b, cut, err := read(dir, name, MaxShare)
	if err != nil {
		return nil, err
	}
	if len(bytes.TrimSpace(b)) == 0 {
		return nil, ErrEmpty
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, API+"/log", strings.NewReader(url.Values{"content": {string(b)}}.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("User-Agent", "craftarr/2")
	var up struct {
		Success bool
		ID, URL string
		Error   string
	}
	if err := call(req, &up); err != nil {
		return nil, err
	}
	if !up.Success || !strings.HasPrefix(up.URL, "https://") {
		return nil, fmt.Errorf("mclo.gs a refusé le fichier : %s", up.Error)
	}
	out := &Shared{URL: up.URL, Truncated: cut, Insights: []Insight{}}
	// l'analyse est un plus : son échec n'annule pas le partage
	if req, err = http.NewRequestWithContext(ctx, http.MethodGet, API+"/insights/"+url.PathEscape(up.ID), nil); err != nil {
		return out, nil
	}
	req.Header.Set("User-Agent", "craftarr/2")
	var in struct {
		Analysis struct {
			Problems []struct {
				Message   string
				Solutions []struct{ Message string }
			}
			Information []struct{ Message, Label, Value string }
		}
	}
	if call(req, &in) == nil {
		for _, p := range in.Analysis.Problems {
			i := Insight{Label: "problem", Message: p.Message, Solutions: []string{}}
			for _, s := range p.Solutions {
				i.Solutions = append(i.Solutions, s.Message)
			}
			out.Insights = append(out.Insights, i)
		}
		for _, f := range in.Analysis.Information {
			out.Insights = append(out.Insights, Insight{Label: "info", Message: f.Message, Solutions: []string{}})
		}
	}
	return out, nil
}

func call(req *http.Request, out any) error {
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("mclo.gs injoignable : %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("mclo.gs a répondu HTTP %d", resp.StatusCode)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(out)
}
