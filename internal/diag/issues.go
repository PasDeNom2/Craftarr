package diag

import (
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Lecture en direct de la console : ce qui empêche un serveur de démarrer, et les mods en cause.

// ModRef : un mod désigné par la console, par son identifiant, son nom, son fichier ou une de ses classes.
type ModRef struct {
	ID    string `json:"id,omitempty"`
	Name  string `json:"name,omitempty"`
	File  string `json:"file,omitempty" doc:"Fichier du dossier des mods"`
	Class string `json:"-"`
}

const (
	Client    = "client"    // mod fait pour le jeu, qui ne fonctionne pas sur un serveur
	Missing   = "missing"   // Mods demandent Needs, absent ou dans une autre version ; Needs peut être le jeu ou le loader (Platform)
	Conflict  = "conflict"  // Mods incompatibles entre eux
	Duplicate = "duplicate" // le même mod dans plusieurs fichiers
	Java      = "java"      // Mods demandent une version de Java plus récente
	Mixin     = "mixin"     // Mods n'arrivent pas à modifier le jeu ou un autre mod
	Failed    = "failed"    // Mods n'arrivent pas à se charger
	Disabled  = "disabled"  // Mods désactivés par Craftarr pour que le serveur démarre
)

// Issue : un problème connu et les mods concernés.
type Issue struct {
	Kind  string   `json:"kind" enum:"client,missing,conflict,duplicate,java,mixin,failed,disabled"`
	Mods  []ModRef `json:"mods"`
	Needs []ModRef `json:"needs,omitempty" doc:"Mods demandés (kind : missing)"`
	Java  int      `json:"java,omitempty" doc:"Version de Java demandée (kind : java)"`
}

// platforms : le jeu et les loaders, que des mods demandent comme un autre mod.
var platforms = map[string]string{"minecraft": "Minecraft", "java": "Java", "fabricloader": "Fabric Loader", "quilt_loader": "Quilt Loader", "forge": "Forge", "neoforge": "NeoForge"}

// Platform : nom du jeu ou du loader qui porte cet identifiant, vide pour un mod. Un mod qui en demande une autre version
// n'est pas fait pour ce serveur.
func Platform(id string) string { return platforms[strings.ToLower(id)] }

type fault struct {
	mod    ModRef
	client bool
	mixin  bool
	coded  string // classe du jeu introuvable, sous le nom codé de Fabric : Settle dit ce qu'elle signifie
}

// Scanner lit la console d'un lancement ligne par ligne. Le zéro est prêt à l'emploi.
type Scanner struct {
	faults   []*fault
	cur      *fault // la trace qui suit concerne ce mod
	optional bool   // liste des dépendances facultatives : sans conséquence
	others   []Issue
}

// fabOf : ce que demande un mod Fabric, « mod 'Sodium' (sodium) », « 'Minecraft' (minecraft) » ou, s'il manque, « sodium ».
const fabOf = ` of (?:(?:mod )?'(.+?)' \(([\w.-]+)\)|(?:mod )?([\w.-]+))`

var (
	section = regexp.MustCompile(`§.`)
	logHead = regexp.MustCompile(`^\[[^\]]*\d\d:\d\d:\d\d[^\]]*\]`)
	warnRe  = regexp.MustCompile(`^(?:\[[^\]]*\] ?)*\[[^\]]*/(?:WARN|INFO|DEBUG)\]`)

	infoRe = regexp.MustCompile(`^(?:\[[^\]]*\] ?)*?\[[^\]]*/INFO\]`)

	// une classe du jeu client demandée sur un serveur
	clientRe = regexp.MustCompile(`for invalid dist DEDICATED_SERVER|in environment type SERVER|(?:NoClassDefFoundError|ClassNotFoundException): (?:net[./]minecraft[./]client[./]|com[./]mojang[./]blaze3d[./])`)

	// sur Fabric, les classes du jeu portent un nom codé : celles du client manquent tout autant, mais rien ne le dit
	codedRe = regexp.MustCompile(`(?:NoClassDefFoundError|ClassNotFoundException): net[./]minecraft[./](class_\d+(?:\$class_\d+)*)`)

	createRe  = regexp.MustCompile(`Failed to create mod instance\. ModID: ([\w.-]+)`)
	blockRe   = regexp.MustCompile(`^-- (?:Mod loading issue for: |MOD )(\S+) --`)
	modFileRe = regexp.MustCompile(`^\s*Mod [Ff]ile: (.+\.jar)\s*$`)
	// « - BlueMap (5.16) » tout court : la liste des plugins de Paper, pas un échec
	failRe     = regexp.MustCompile(`(?:Failure message: |^\s*- )(.+?) \(([\w.-]+)\) (?:has failed to load|has class loading errors|encountered an error)|LoaderExceptionModCrash: Caught exception from (.+?) \(([\w.-]+)\)`)
	entryRe    = regexp.MustCompile(`Could not execute entrypoint stage '[^']*' due to errors, provided by '([^']+)'`)
	mixinRe    = regexp.MustCompile(`Mixin apply (?:for mod ([\w.-]+) )?failed (\S+?)(?: from mod ([\w.-]+))?(?: ->|$|\s)`)
	mandatory  = regexp.MustCompile(`(?i)Missing or unsupported (mandatory|optional) dependencies`)
	forgeDepRe = regexp.MustCompile(`Mod ID: '([^']+)', Requested by: '([^']+)'`)
	forgeDupRe = regexp.MustCompile(`Mod ID: '([^']+)' from mod files: (.+)$`)
	fabDepRe   = regexp.MustCompile(`^\s*- Mod '(.+?)' \(([\w.-]+)\) .*?requires (.+)` + fabOf + `, (?:which is missing|which is disabled|but )`)
	fabBreakRe = regexp.MustCompile(`^\s*- Mod '(.+?)' \(([\w.-]+)\) .*?is incompatible with (.+)` + fabOf)
	digits     = regexp.MustCompile(`\d+`)
	javaRe     = regexp.MustCompile(`UnsupportedClassVersionError: (\S+) has been compiled by .*?class file version (\d+)`)
)

func (s *Scanner) fault(id, name string) *fault {
	for _, f := range s.faults {
		if strings.EqualFold(f.mod.ID, id) {
			if name != "" {
				f.mod.Name = name
			}
			return f
		}
	}
	f := &fault{mod: ModRef{ID: id, Name: name}}
	s.faults = append(s.faults, f)
	return f
}

// add ajoute un problème, ou complète le même. La clé réunit ceux qui se disent en une phrase.
func (s *Scanner) add(i Issue) {
	for k := range s.others {
		o := &s.others[k]
		if o.Kind != i.Kind || o.Java != i.Java {
			continue
		}
		switch i.Kind {
		case Missing: // une phrase par mod demandé
			if !strings.EqualFold(o.Needs[0].ID, i.Needs[0].ID) {
				continue
			}
		case Conflict, Duplicate:
			if !slices.Equal(o.Mods, i.Mods) {
				continue
			}
		}
		for _, m := range i.Mods {
			if !slices.ContainsFunc(o.Mods, func(x ModRef) bool { return x == m }) {
				o.Mods = append(o.Mods, m)
			}
		}
		return
	}
	s.others = append(s.others, i)
}

// Line lit une ligne ; vrai si elle peut avoir changé le résultat.
func (s *Scanner) Line(l string) bool {
	if strings.Contains(l, "§") {
		l = section.ReplaceAllString(l, "")
	}
	head := logHead.MatchString(l)
	if head && infoRe.MatchString(l) { // dont le chat des joueurs
		s.cur = nil
		return false
	}
	if m := blockRe.FindStringSubmatch(l); m != nil {
		s.cur = s.fault(m[1], "")
		return true
	}
	if m := createRe.FindStringSubmatch(l); m != nil {
		s.cur = s.fault(m[1], "")
		return true
	}
	if m := entryRe.FindStringSubmatch(l); m != nil {
		s.cur = s.fault(m[1], "")
		s.cur.client = s.cur.client || clientRe.MatchString(l)
		return true
	}
	if m := failRe.FindStringSubmatch(l); m != nil {
		s.cur = s.fault(m[2]+m[4], m[1]+m[3])
		return true
	}
	if m := mixinRe.FindStringSubmatch(l); m != nil {
		if warnRe.MatchString(l) { // mixin facultatif : le jeu s'en passe
			s.cur = nil
			return false
		}
		id := m[3]
		if id == "" {
			id = m[1]
		}
		if id == "" { // seulement « sodium.mixins.json:Classe »
			id, _, _ = strings.Cut(strings.TrimPrefix(m[2], "mixins."), ".")
		}
		known := slices.ContainsFunc(s.faults, func(f *fault) bool { return strings.EqualFold(f.mod.ID, id) })
		s.cur = s.fault(id, "")
		s.cur.mixin = s.cur.mixin || !known
		return true
	}
	if m := mandatory.FindStringSubmatch(l); m != nil {
		s.cur, s.optional = nil, strings.EqualFold(m[1], "optional")
		return false
	}
	if m := forgeDepRe.FindStringSubmatch(l); m != nil {
		if s.optional {
			return false
		}
		s.add(Issue{Kind: Missing, Mods: []ModRef{{ID: m[2]}}, Needs: []ModRef{{ID: m[1], Name: Platform(m[1])}}})
		return true
	}
	if m := forgeDupRe.FindStringSubmatch(l); m != nil {
		i := Issue{Kind: Duplicate}
		for _, f := range strings.Split(m[2], ",") {
			i.Mods = append(i.Mods, ModRef{ID: m[1], File: strings.TrimSpace(f)})
		}
		s.add(i)
		return true
	}
	for kind, re := range map[string]*regexp.Regexp{Missing: fabDepRe, Conflict: fabBreakRe} {
		m := re.FindStringSubmatch(l)
		if m == nil {
			continue
		}
		by, other := ModRef{ID: m[2], Name: m[1]}, ModRef{ID: m[5] + m[6], Name: m[4]}
		if p := Platform(other.ID); p != "" {
			other.Name = p // Java s'annonce sous le nom de sa machine virtuelle
		}
		switch {
		case kind == Missing && other.ID == "java":
			v, _ := strconv.Atoi(digits.FindString(m[3]))
			s.add(Issue{Kind: Java, Java: v, Mods: []ModRef{by}})
		case kind == Missing || Platform(other.ID) != "":
			s.add(Issue{Kind: Missing, Mods: []ModRef{by}, Needs: []ModRef{other}})
		default:
			s.add(Issue{Kind: Conflict, Mods: []ModRef{by, other}})
		}
		return true
	}
	if m := javaRe.FindStringSubmatch(l); m != nil {
		v, _ := strconv.Atoi(m[2])
		s.add(Issue{Kind: Java, Java: v - 44, Mods: []ModRef{{Class: strings.ReplaceAll(m[1], ".", "/")}}})
		return true
	}
	if head { // nouvelle entrée du journal : la trace est finie
		s.cur = nil
		return false
	}
	if s.cur == nil {
		return false
	}
	if strings.HasPrefix(l, "-- ") && !strings.HasPrefix(l, "-- Head") { // autre partie du rapport de plantage
		s.cur = nil
		return false
	}
	if m := modFileRe.FindStringSubmatch(l); m != nil {
		s.cur.mod.File = path.Base(strings.ReplaceAll(m[1], `\`, "/"))
		return true
	}
	if !s.cur.client && clientRe.MatchString(l) {
		s.cur.client = true
		return true
	}
	if m := codedRe.FindStringSubmatch(l); m != nil && s.cur.coded == "" {
		s.cur.coded = "net/minecraft/" + m[1]
	}
	return false
}

// Settle tranche le cas des classes au nom codé (« net/minecraft/class_310 ») introuvables. Si cette version de Minecraft
// les connaît, elles n'existent que dans le jeu ; sinon, le mod est fait pour une autre version. ok est faux dans le doute.
func (s *Scanner) Settle(knows func(class string) (known, ok bool)) {
	s.faults = slices.DeleteFunc(s.faults, func(f *fault) bool {
		if f.client || f.coded == "" {
			return false
		}
		known, ok := knows(f.coded)
		f.client = ok && known
		if !ok || known {
			return false
		}
		s.add(Issue{Kind: Missing, Mods: []ModRef{f.mod}, Needs: []ModRef{{ID: "minecraft", Name: Platform("minecraft")}}})
		return true
	})
}

// Issues : les problèmes trouvés, le plus parlant d'abord.
func (s *Scanner) Issues() []Issue {
	by := map[string][]ModRef{}
	for _, f := range s.faults {
		k := Failed
		if f.client {
			k = Client
		} else if f.mixin {
			k = Mixin
		}
		by[k] = append(by[k], f.mod)
	}
	var out []Issue
	if m := by[Client]; m != nil {
		out = append(out, Issue{Kind: Client, Mods: m})
	}
	for _, i := range s.others {
		i.Mods, i.Needs = slices.Clone(i.Mods), slices.Clone(i.Needs)
		out = append(out, i)
	}
	// un mod dont on connaît déjà la raison n'est pas redit « en échec »
	said := func(m ModRef) bool {
		return m.ID != "" && slices.ContainsFunc(s.others, func(i Issue) bool {
			return slices.ContainsFunc(i.Mods, func(x ModRef) bool { return strings.EqualFold(x.ID, m.ID) })
		})
	}
	for _, k := range []string{Mixin, Failed} {
		if m := slices.DeleteFunc(by[k], said); len(m) > 0 {
			out = append(out, Issue{Kind: k, Mods: m})
		}
	}
	return out
}
