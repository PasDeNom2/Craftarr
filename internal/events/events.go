// Package events : événements notables de l'instance (état des serveurs, joueurs, sauvegardes,
// automatisations), émis par les services et consommés par les notifications.
package events

type Kind string

const (
	ServerStarted    Kind = "server.started"
	ServerStopped    Kind = "server.stopped"
	ServerCrashed    Kind = "server.crashed"
	PlayerJoin       Kind = "player.join"
	PlayerLeave      Kind = "player.leave"
	ServerEmpty      Kind = "server.empty" // le dernier joueur est parti
	BackupDone       Kind = "backup.done"
	BackupFailed     Kind = "backup.failed"
	AutomationDone   Kind = "automation.done"
	AutomationFailed Kind = "automation.failed"
	DiskLow          Kind = "instance.disk"        // disque des données presque plein
	RepoDamaged      Kind = "instance.backup_repo" // la vérification du dépôt de sauvegardes a échoué
)

// Event : Text est une phrase complète, prête à afficher.
type Event struct {
	Kind       Kind
	Server     string // id du serveur
	ServerName string
	Text       string
	At         int64 // millisecondes Unix
	Bad        bool  // événement d'erreur (couleur rouge dans Discord)
}

// Sink reçoit les événements ; il ne doit jamais bloquer (appelé sous verrou par le superviseur).
type Sink func(Event)

// Catalog : événements proposés dans l'interface, dans l'ordre d'affichage.
var Catalog = []struct {
	Kind  Kind
	Label string
}{
	{ServerCrashed, "Plantage"},
	{ServerStarted, "Démarrage"},
	{ServerStopped, "Arrêt"},
	{BackupFailed, "Sauvegarde en échec"},
	{BackupDone, "Sauvegarde réussie"},
	{AutomationFailed, "Automatisation en échec"},
	{AutomationDone, "Automatisation exécutée"},
	{PlayerJoin, "Arrivée d'un joueur"},
	{PlayerLeave, "Départ d'un joueur"},
	{ServerEmpty, "Dernier joueur parti"},
	{DiskLow, "Disque presque plein"},
	{RepoDamaged, "Dépôt de sauvegardes abîmé"},
}

func Known(k string) bool {
	for _, c := range Catalog {
		if string(c.Kind) == k {
			return true
		}
	}
	return false
}

// Fanout : un Sink qui transmet à plusieurs (chacun doit rester non bloquant).
func Fanout(sinks ...Sink) Sink {
	return func(e Event) {
		for _, s := range sinks {
			if s != nil {
				s(e)
			}
		}
	}
}
