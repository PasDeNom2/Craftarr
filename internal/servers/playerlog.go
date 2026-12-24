package servers

import (
	"regexp"
	"strings"
	"time"
)

// PlayerLine : une ligne de console qui parle d'un joueur. Name est tel qu'écrit par le jeu ; pour une mort ou
// un résultat de commande, le lecteur vérifie qu'il s'agit bien d'un joueur connu.
type PlayerLine struct {
	Server string
	At     int64  // millisecondes
	Nano   int64  // même heure, exacte : écarte les lignes relues
	Kind   string // login, join, lost, leave, chat, me, command, result, advancement, death, boot
	Name   string
	Text   string
	Extra  string // login : position ; death : tueur ; advancement : task, goal ou challenge
	With   string // death : arme
}

const playerName = `\.?[A-Za-z0-9_]{1,16}`

var (
	// même exigence que joinLine : en-tête complet juste avant le message, qu'un joueur ne peut pas imiter
	logHead  = regexp.MustCompile(`^(?:\[[^\]]*\] ?)+: (?:System chat: )?`)
	loginMsg = regexp.MustCompile(`^(` + playerName + `)\[(.*)\] logged in with entity id -?\d+ at \((.*)\)$`)
	lostMsg  = regexp.MustCompile(`^(` + playerName + `) (?:\([^)]*\) )?lost connection: (.*)$`)
	gameMsg  = regexp.MustCompile(`^(` + playerName + `) (joined|left) the game$`)
	chatMsg  = regexp.MustCompile(`^(?:\[Not Secure\] )?<([^>]{1,80})> (.+)$`)
	meMsg    = regexp.MustCompile(`^(?:\[Not Secure\] )?\* (` + playerName + `) (.+)$`)
	cmdMsg   = regexp.MustCompile(`^(` + playerName + `) issued server command: (/.*)$`)
	resMsg   = regexp.MustCompile(`^\[(` + playerName + `): (.+)\]$`)
	advMsg   = regexp.MustCompile(`^(` + playerName + `) has (made the advancement|reached the goal|completed the challenge) \[(.+)\]$`)
	deathMsg = regexp.MustCompile(`^(` + playerName + `) ((?:was|walked into|drowned|died|experienced kinetic energy|blew up|hit the ground|fell|` +
		`left the confines|went up in flames|went off with a bang|burned to death|tried to swim in lava|discovered the floor was lava|suffocated|` +
		`starved|froze to death|withered away|didn't want to live)\b.*)$`)
	notDeath = regexp.MustCompile(`^was (?:kicked|banned|not|given|teleported|added|removed|moved|opped|muted|jailed|warned|set)\b`)
	killedBy = regexp.MustCompile(` (?:by|fighting|escape) (` + playerName + `)(?: (?:using|with) \[?(.+?)\]?)?$`)
	bootMsg  = regexp.MustCompile(`^Starting minecraft server version `)
	// mots de passe des plugins de connexion
	secretCmd = regexp.MustCompile(`(?i)^(/(?:[a-z0-9_-]+:)?(?:login|log|l|register|reg|unregister|changepassword|changepass|changepw|cp|2fa|totp|email|premium|authme)) .+$`)
)

// parsePlayerLine reconnaît une ligne utile à l'historique des joueurs (nil sinon).
func parsePlayerLine(line string) *PlayerLine {
	head := logHead.FindString(line)
	if head == "" {
		return nil
	}
	msg := strings.TrimSpace(mcFormat.ReplaceAllString(line[len(head):], ""))
	if msg == "" {
		return nil
	}
	if m := chatMsg.FindStringSubmatch(msg); m != nil { // d'abord : le texte d'un joueur ne doit rien imiter
		return &PlayerLine{Kind: "chat", Name: m[1], Text: m[2]}
	}
	if m := meMsg.FindStringSubmatch(msg); m != nil {
		return &PlayerLine{Kind: "me", Name: m[1], Text: m[2]}
	}
	if m := cmdMsg.FindStringSubmatch(msg); m != nil {
		return &PlayerLine{Kind: "command", Name: m[1], Text: secretCmd.ReplaceAllString(m[2], "$1 •••")}
	}
	if m := resMsg.FindStringSubmatch(msg); m != nil {
		return &PlayerLine{Kind: "result", Name: m[1], Text: m[2]}
	}
	if m := loginMsg.FindStringSubmatch(msg); m != nil {
		return &PlayerLine{Kind: "login", Name: m[1], Text: hostOf(m[2]), Extra: m[3]}
	}
	if m := gameMsg.FindStringSubmatch(msg); m != nil {
		if m[2] == "joined" {
			return &PlayerLine{Kind: "join", Name: m[1]}
		}
		return &PlayerLine{Kind: "leave", Name: m[1]}
	}
	if m := lostMsg.FindStringSubmatch(msg); m != nil {
		return &PlayerLine{Kind: "lost", Name: m[1], Text: m[2]}
	}
	if m := advMsg.FindStringSubmatch(msg); m != nil {
		return &PlayerLine{Kind: "advancement", Name: m[1], Text: m[3],
			Extra: map[string]string{"made the advancement": "task", "reached the goal": "goal", "completed the challenge": "challenge"}[m[2]]}
	}
	if m := deathMsg.FindStringSubmatch(msg); m != nil && !notDeath.MatchString(m[2]) {
		p := &PlayerLine{Kind: "death", Name: m[1], Text: m[2]}
		if k := killedBy.FindStringSubmatch(m[2]); k != nil {
			p.Extra, p.With = k[1], k[2]
		}
		return p
	}
	if bootMsg.MatchString(msg) {
		return &PlayerLine{Kind: "boot"}
	}
	return nil
}

// hostOf : adresse sans le port (« /10.0.0.2:51234 », « /[::1]:51234 »).
func hostOf(a string) string {
	a = strings.TrimPrefix(a, "/")
	if i := strings.LastIndexByte(a, ':'); i > 0 {
		a = a[:i]
	}
	return strings.Trim(a, "[]")
}

// PlayerLines : lignes de console sur les joueurs, dans l'ordre (un seul lecteur).
func (m *Manager) PlayerLines() <-chan PlayerLine { return m.playerLines }

// playerLine transmet la ligne si elle concerne un joueur (appelé sous r.mu, sans jamais attendre).
func (r *runtime) playerLine(at time.Time, line string) {
	p := parsePlayerLine(line)
	if p == nil {
		return
	}
	p.Server, p.At, p.Nano = r.srv.ID, at.UnixMilli(), at.UnixNano()
	select {
	case r.m.playerLines <- *p:
	default:
		r.m.log.Warn("file de l'historique des joueurs pleine", "serveur", r.srv.ID)
	}
}
