package auth

// Perm : droits d'un compte non administrateur sur un serveur (masque de bits, colonne server_grants.perms).
// Avoir une ligne dans server_grants donne toujours la lecture : voir le serveur, sa console, ses joueurs,
// ses réglages et ses sauvegardes. Un administrateur a tous les droits sur tous les serveurs.
type Perm int64

const (
	PermControl    Perm = 1 << iota // démarrer, arrêter, redémarrer
	PermConsole                     // commandes de console ; op/deop (équivalent : /op passe par la console)
	PermPlayers                     // liste blanche, expulsion, message, bannissement
	PermBackup                      // lancer une sauvegarde
	PermRestore                     // restaurer une sauvegarde
	PermFilesRead                   // parcourir, lire et télécharger les fichiers
	PermFilesWrite                  // modifier, déposer, renommer, supprimer des fichiers
	PermContent                     // modpack, mods, annulation des tâches
	PermSettings                    // réglages du serveur et politique de sauvegarde

	// PermAdmin n'est jamais accordé : il réserve une opération aux administrateurs.
	PermAdmin Perm = 1 << 62
	// PermView : la lecture, implicite dès qu'un droit existe.
	PermView Perm = 0
)

// PermNames : nom de chaque droit dans l'API, dans l'ordre d'affichage.
var PermNames = []struct {
	Perm Perm
	Name string
}{
	{PermControl, "control"},
	{PermConsole, "console"},
	{PermPlayers, "players"},
	{PermBackup, "backup"},
	{PermRestore, "restore"},
	{PermFilesRead, "files.read"},
	{PermFilesWrite, "files.write"},
	{PermContent, "content"},
	{PermSettings, "settings"},
}

// PermAll : tous les droits accordables.
var PermAll = func() Perm {
	var p Perm
	for _, n := range PermNames {
		p |= n.Perm
	}
	return p
}()

func (p Perm) Has(need Perm) bool { return need != PermAdmin && p&need == need }

func (p Perm) Names() []string {
	out := []string{}
	for _, n := range PermNames {
		if p&n.Perm != 0 {
			out = append(out, n.Name)
		}
	}
	return out
}

// ParsePerms : noms → masque ; ok = false si un nom est inconnu. Écrire des fichiers implique de pouvoir
// les lire, et restaurer implique de voir les sauvegardes (lecture, toujours accordée).
func ParsePerms(names []string) (Perm, bool) {
	var p Perm
	for _, s := range names {
		found := false
		for _, n := range PermNames {
			if n.Name == s {
				p |= n.Perm
				found = true
			}
		}
		if !found {
			return 0, false
		}
	}
	if p&PermFilesWrite != 0 {
		p |= PermFilesRead
	}
	return p, true
}
