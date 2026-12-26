package servers

import (
	"context"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/craftarr/craftarr/v2/internal/diag"
)

// Démarrages ratés : la console désigne les mods en cause ; ceux qui ne servent que dans le jeu sont désactivés et
// le serveur repart.

// Doctor connaît les fichiers des mods d'un serveur (service d'installation).
type Doctor interface {
	// Identify complète des mods désignés par la console : nom et fichier, quand ils se trouvent.
	Identify(id string, mods []diag.ModRef) []diag.ModRef
	// Removable : ceux qui peuvent être désactivés sans rien casser d'autre.
	Removable(id string, mods []diag.ModRef) []diag.ModRef
	Disable(ctx context.Context, id string, mods []diag.ModRef) (done []diag.ModRef)
	// KnowsClass : la version de Minecraft du serveur a-t-elle cette classe, désignée par son nom codé ? ok est faux dans
	// le doute.
	KnowsClass(id, class string) (known, ok bool)
}

// failedLine : Minecraft renonce à démarrer.
var failedLine = regexp.MustCompile(`/(?:ERROR|FATAL)\].*: Failed to start the minecraft server$`)

// checkHung : après un démarrage raté, un mod peut empêcher le processus de se terminer ; le serveur resterait
// « en démarrage » pour toujours. Aucun monde n'est chargé : il peut être tué.
func (r *runtime) checkHung(cid string, started int64) {
	select {
	case <-r.m.ctx.Done():
		return
	case <-time.After(10 * time.Second):
	}
	r.mu.Lock()
	hung := r.container == cid && r.status.State == Starting && r.status.StartedAt == started && !r.stopping && !r.hung
	r.hung = r.hung || hung
	r.mu.Unlock()
	if hung {
		r.m.log.Warn("démarrage raté, processus bloqué : arrêt", "serveur", r.srv.ID)
		if err := r.m.dk.KillContainer(r.m.ctx, cid); err != nil {
			r.m.log.Warn("arrêt du serveur bloqué", "serveur", r.srv.ID, "err", err)
		}
	}
}

const maxAside = 40 // mods désactivés pour un même démarrage

// scanLine lit une ligne de console (appelé sous r.mu).
func (r *runtime) scanLine(line string) {
	if launchLine.MatchString(line) { // nouveau lancement
		r.scan = diag.Scanner{}
		r.refreshIssues()
	} else if r.scan.Line(line) {
		r.refreshIssues()
	}
}

// refreshIssues publie les problèmes trouvés, et cherche les mods encore inconnus (appelé sous r.mu).
func (r *runtime) refreshIssues() {
	old := r.status.Issues
	r.status.Issues = nil
	if len(r.aside) > 0 {
		r.status.Issues = append(r.status.Issues, diag.Issue{Kind: diag.Disabled, Mods: slices.Clone(r.aside)})
	}
	var unknown []diag.ModRef
	for _, i := range r.scan.Issues() {
		for _, l := range [][]diag.ModRef{i.Mods, i.Needs} {
			for k, m := range l {
				if x, ok := r.known[m]; ok {
					l[k] = x
				} else if m.Name == "" || m.File == "" {
					unknown = append(unknown, m)
				}
			}
		}
		r.status.Issues = append(r.status.Issues, i)
	}
	if len(old)+len(r.status.Issues) > 0 {
		r.publishState()
	}
	if len(unknown) > 0 && !r.identifying && r.m.Doctor != nil {
		r.identifying = true
		go func() {
			time.Sleep(time.Second) // les lignes suivantes en disent souvent plus
			r.mu.Lock()
			unknown = unknown[:0]
			for _, i := range r.scan.Issues() {
				for _, m := range append(i.Mods, i.Needs...) {
					if _, ok := r.known[m]; !ok && (m.Name == "" || m.File == "") {
						unknown = append(unknown, m)
					}
				}
			}
			r.mu.Unlock()
			found := r.m.Doctor.Identify(r.srv.ID, unknown)
			r.mu.Lock()
			r.learn(unknown, found)
			r.identifying = false
			r.refreshIssues()
			r.mu.Unlock()
		}()
	}
}

func (r *runtime) learn(asked, found []diag.ModRef) {
	if r.known == nil || len(r.known) > 1000 {
		r.known = map[diag.ModRef]diag.ModRef{}
	}
	for i, m := range asked {
		r.known[m] = found[i]
	}
}

// autopsy relit la console d'un démarrage raté : le flux en direct peut avoir manqué les dernières lignes. finish est
// appelé sous r.mu avec ce qui a empêché le démarrage, si Craftarr n'y a pas remédié.
func (r *runtime) autopsy(cid string, since, died time.Time, finish func(issues []diag.Issue)) {
	ctx, cancel := context.WithTimeout(r.m.ctx, 15*time.Second)
	defer cancel()
	var scan diag.Scanner
	r.m.dk.Logs(ctx, cid, -1, since, func(at time.Time, line string) {
		if at.After(died.Add(50 * time.Millisecond)) { // Docker l'a déjà relancé
			cancel()
			return
		}
		scan.Line(cleanLine(line))
	})
	scan.Settle(func(class string) (bool, bool) { return r.m.Doctor.KnowsClass(r.srv.ID, class) })
	var client []diag.ModRef
	var issues []diag.Issue
	for _, i := range scan.Issues() {
		if i.Kind == diag.Mixin { // pas toujours fatal
			continue
		}
		asked := append(slices.Clone(i.Mods), i.Needs...)
		found := r.m.Doctor.Identify(r.srv.ID, asked)
		r.mu.Lock()
		r.learn(asked, found)
		r.mu.Unlock()
		i.Mods, i.Needs = found[:len(i.Mods)], found[len(i.Mods):]
		issues = append(issues, i)
		if i.Kind == diag.Client {
			client = append(client, i.Mods...)
		}
	}
	if len(client) > 0 {
		client = r.m.Doctor.Removable(r.srv.ID, client)
	}
	r.mu.Lock()
	r.autopsying = false
	if r.status.State != Crashed && r.status.State != Starting { // arrêté ou supprimé entre-temps
		r.mu.Unlock()
		return
	}
	r.scan = scan
	r.refreshIssues()
	if len(client) == 0 || len(r.aside) >= maxAside {
		finish(issues)
		r.mu.Unlock()
		return
	}
	r.mu.Unlock()
	r.setAside(client, func() { finish(issues) })
}

// setAside désactive des mods du jeu et relance le serveur ; failed est appelé sous r.mu si c'est impossible.
func (r *runtime) setAside(mods []diag.ModRef, failed func()) {
	id := r.srv.ID
	_, release, err := r.m.Hold(r.m.ctx, id, "Un mod du jeu empêche le démarrage : il est désactivé.")
	if err != nil {
		r.m.log.Warn("mods du jeu", "serveur", id, "err", err)
		r.mu.Lock()
		defer r.mu.Unlock()
		if r.status.State == Crashed || r.status.State == Starting {
			failed()
		}
		return
	}
	done := r.m.Doctor.Disable(r.m.ctx, id, mods)
	if len(done) == 0 {
		release(false)
		r.mu.Lock()
		defer r.mu.Unlock()
		failed()
		return
	}
	r.mu.Lock()
	r.aside = append(r.aside, done...)
	r.keepAside = true
	for _, m := range done {
		r.ring.add("[Craftarr] " + modLabel(m) + " ne fonctionne que dans le jeu : mod désactivé (" + m.File + "), le serveur redémarre.")
	}
	r.scheduleFlush()
	r.mu.Unlock()
	r.m.log.Info("mods du jeu désactivés", "serveur", id, "mods", len(done))
	release(true)
}

func modLabel(m diag.ModRef) string {
	for _, s := range []string{m.Name, m.ID, m.File} {
		if s != "" {
			return s
		}
	}
	return "?"
}

// blameText : phrase affichée quand des mods ont empêché le démarrage, tirée du problème le plus parlant ; vide si aucun
// n'est en cause. sure : tant que les mods ne changent pas, un nouvel essai donnerait le même résultat.
func blameText(issues []diag.Issue) (text string, sure bool) {
	names := func(mods []diag.ModRef) (string, bool) {
		var l []string
		for _, m := range mods {
			if n := modLabel(m); n != "?" && !slices.Contains(l, n) {
				l = append(l, n)
			}
		}
		many := len(l) > 1
		if len(l) > 4 {
			l = append(l[:4], "…")
		}
		return strings.Join(l, ", "), many
	}
	pick := func(many bool, one, more string) string {
		if many {
			return more
		}
		return one
	}
	const start = "Le serveur n'a pas pu démarrer"
	for _, i := range issues {
		l, many := names(i.Mods)
		if l == "" {
			if i.Kind != diag.Java {
				continue
			}
			l = "un mod" // le fichier de cette classe n'a pas été trouvé
		}
		switch i.Kind {
		case diag.Client:
			return start + " : " + l + pick(many, " ne fonctionne que dans le jeu.", " ne fonctionnent que dans le jeu."), true
		case diag.Missing:
			if p := diag.Platform(i.Needs[0].ID); p != "" {
				return start + " : " + l + pick(many, " n'est pas fait pour cette version de ", " ne sont pas faits pour cette version de ") + p + ".", true
			}
			var all []diag.ModRef
			for _, x := range issues {
				if x.Kind == diag.Missing && diag.Platform(x.Needs[0].ID) == "" {
					all = append(all, x.Needs...)
				}
			}
			need, several := names(all)
			if several {
				return start + ". Des mods manquent, ou ne sont pas dans la bonne version : " + need + ".", true
			}
			return start + " : " + need + " manque, ou n'est pas dans la bonne version. Demandé par " + l + ".", true
		case diag.Conflict:
			return start + ". Mods incompatibles entre eux : " + l + ".", true
		case diag.Duplicate:
			return start + ". Mod présent en double : " + l + ".", true
		case diag.Java:
			return start + " : " + l + pick(many, " demande Java ", " demandent Java ") + strconv.Itoa(i.Java) + ".", true
		}
	}
	var failed []diag.ModRef
	for _, i := range issues {
		failed = append(failed, i.Mods...)
	}
	if l, _ := names(failed); l != "" {
		return start + ". En cause : " + l + ".", false
	}
	return "", false
}
