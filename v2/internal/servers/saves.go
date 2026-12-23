package servers

import (
	"errors"
	"os"
	"path/filepath"
	"time"
)

// Suspension des écritures du monde (save-off / save-on) pendant une sauvegarde ou une copie.
//
// Une marque sur le disque dit que save-off a été envoyé et pas encore annulé : si Craftarr s'arrête entre
// les deux, il renvoie save-on dès qu'il retrouve le serveur. Sans cela, Minecraft continuerait à tourner
// sans plus rien enregistrer.

func (m *Manager) savesMark(id string) string {
	return filepath.Join(m.opt.DataDir, "servers", id, "saves-paused")
}

// PauseSaves suspend les écritures du monde. Les suspensions se cumulent : elles reprennent quand la
// dernière est levée. resume peut être appelée plusieurs fois.
func (m *Manager) PauseSaves(id, actor string) (resume func(), err error) {
	r, err := m.get(id)
	if err != nil {
		return nil, err
	}
	r.saveMu.Lock()
	defer r.saveMu.Unlock()
	if r.saves == 0 {
		if err := os.WriteFile(m.savesMark(id), nil, 0o644); err != nil {
			return nil, err
		}
		if _, err := m.Command(id, actor, "save-off"); err != nil {
			// la commande a pu passer malgré l'erreur (réponse perdue) : save-on dans le doute
			r.resumeSaves(actor)
			return nil, err
		}
	}
	r.saves++
	done := false
	return func() {
		r.saveMu.Lock()
		defer r.saveMu.Unlock()
		if done {
			return
		}
		done = true
		if r.saves--; r.saves == 0 {
			r.resumeSaves(actor)
		}
	}, nil
}

// resumeSaves envoie save-on et retire la marque (appelé sous saveMu). Un serveur arrêté repart de toute
// façon avec ses écritures actives.
func (r *runtime) resumeSaves(actor string) {
	var err error
	for i := 0; i < 3; i++ {
		if i > 0 {
			time.Sleep(2 * time.Second)
		}
		if _, err = r.m.Command(r.srv.ID, actor, "save-on"); err == nil || errors.Is(err, ErrNotRunning) {
			os.Remove(r.m.savesMark(r.srv.ID))
			return
		}
	}
	r.m.log.Warn("reprise des écritures du monde impossible : nouvel essai au prochain démarrage", "serveur", r.srv.ID, "err", err)
}

// recoverSaves rétablit les écritures laissées suspendues par un arrêt brutal de Craftarr.
func (r *runtime) recoverSaves() {
	r.saveMu.Lock()
	defer r.saveMu.Unlock()
	if r.saves > 0 {
		return
	}
	if _, err := os.Stat(r.m.savesMark(r.srv.ID)); err == nil {
		r.m.log.Info("écritures du monde rétablies après une sauvegarde interrompue", "serveur", r.srv.ID)
		r.resumeSaves("Craftarr")
	}
}
