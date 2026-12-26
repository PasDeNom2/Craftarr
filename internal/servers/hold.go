package servers

import (
	"context"
	"errors"
	"maps"
	"path/filepath"
	"strings"

	"github.com/craftarr/craftarr/v2/internal/docker"
	"github.com/craftarr/craftarr/v2/internal/store"
)

// serverType : valeur TYPE de l'image itzg. Les modpacks utilisent le loader du pack.
func serverType(s *store.Server) string {
	switch strings.ToLower(s.Pack.Loader) {
	case "forge":
		return "FORGE"
	case "neoforge":
		return "NEOFORGE"
	case "fabric":
		return "FABRIC"
	case "quilt":
		return "QUILT"
	}
	if t := kindType[s.Kind]; t != "" {
		return t
	}
	return "VANILLA"
}

// loaderEnv : version du loader imposée par le modpack (l'image l'installe au démarrage).
func loaderEnv(s *store.Server) []string {
	v := s.Pack.LoaderVersion
	if v == "" {
		return nil
	}
	switch strings.ToLower(s.Pack.Loader) {
	case "forge":
		return []string{"FORGE_VERSION=" + v}
	case "neoforge":
		return []string{"NEOFORGE_VERSION=" + v}
	case "fabric":
		return []string{"FABRIC_LOADER_VERSION=" + v}
	case "quilt":
		return []string{"QUILT_LOADER_VERSION=" + v}
	}
	return nil
}

// ServerDir : dossier des fichiers du serveur, vu par Craftarr.
func (m *Manager) ServerDir(id string) string {
	return filepath.Join(m.opt.DataDir, "servers", id, "server")
}

// Server : configuration courante d'un serveur.
func (m *Manager) Server(id string) (store.Server, error) {
	r, err := m.get(id)
	if err != nil {
		return store.Server{}, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.srv, nil
}

// Register ajoute un serveur créé en base sans préparer son conteneur : une tâche (installation d'un
// modpack) s'en charge, puis le démarre.
func (m *Manager) Register(s *store.Server) {
	r := m.newRuntime(*s, Provisioning)
	r.busy, r.reserved = true, true
	r.status.Progress = &Progress{Phase: "Installation du modpack"}
	m.mu.Lock()
	m.rt[s.ID] = r
	m.mu.Unlock()
	r.mu.Lock()
	r.publishState()
	r.mu.Unlock()
}

// Reserve : l'installation d'un serveur resté sans modpack recommence ; il repasse « en préparation », comme après Register.
func (m *Manager) Reserve(id string) {
	r, err := m.get(id)
	if err != nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.busy && (r.status.State == Error || r.status.State == Stopped) {
		r.busy, r.reserved = true, true
		r.status.Progress = &Progress{Phase: "Installation du modpack"}
		r.setState(Provisioning, "")
	}
}

// Abandon : l'installation d'un serveur créé par Register a échoué ; le serveur passe en erreur (il peut
// être supprimé ou réinstallé). Sans effet si une autre action est en cours.
func (m *Manager) Abandon(id, msg string) {
	r, err := m.get(id)
	if err != nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.reserved || !r.busy {
		r.busy, r.reserved = false, false
		r.setState(Error, msg)
	}
}

// Hold réserve le serveur pour une tâche qui modifie ses fichiers : il est arrêté proprement s'il tournait,
// et aucune autre action (démarrage…) n'est possible avant release. release(start) le relance si demandé.
func (m *Manager) Hold(ctx context.Context, id, detail string) (wasUp bool, release func(start bool), err error) {
	r, err := m.get(id)
	if err != nil {
		return false, nil, err
	}
	r.mu.Lock()
	if (r.busy && !r.reserved) || r.status.State == Deleting || r.status.State == Stopping {
		r.mu.Unlock()
		return false, nil, ErrBusy
	}
	r.busy, r.reserved = true, false
	cid := r.container
	up := cid != "" && (r.status.State == Starting || r.status.State == Running || r.status.State == Crashed)
	// planté à répétition, il ne redémarrait plus : la tâche ne le relance pas à la place de l'utilisateur
	wasUp = up && (r.status.State != Crashed || r.srv.DesiredRunning)
	if up {
		r.stopping = true
		r.setState(Stopping, detail)
	}
	r.mu.Unlock()
	release = func(start bool) {
		r.mu.Lock()
		r.busy = false
		if r.status.State == Provisioning {
			r.setState(Stopped, "")
		}
		r.mu.Unlock()
		if start {
			if err := m.Start(m.ctx, id); err != nil {
				m.log.Warn("redémarrage après la tâche", "serveur", id, "err", err)
			}
		}
	}
	if up {
		// l'arrêt va au bout même si la tâche est annulée : elle le constate ensuite et relance le serveur
		if err := m.stopContainer(context.WithoutCancel(ctx), r, cid); err != nil {
			release(false)
			return false, nil, err
		}
	}
	return wasUp, release, nil
}

// Reconfigure change la configuration (pack, loader, version) d'un serveur réservé par Hold : son conteneur
// est supprimé, et recréé avec le bon environnement au prochain démarrage. La nouvelle configuration est
// enregistrée : elle doit survivre à un redémarrage de Craftarr.
func (m *Manager) Reconfigure(ctx context.Context, id string, fn func(s *store.Server)) error {
	r, err := m.get(id)
	if err != nil {
		return err
	}
	r.mu.Lock()
	next := r.srv
	fn(&next)
	if err := m.st.SetInstall(ctx, &next); err != nil {
		r.mu.Unlock()
		return err
	}
	r.srv = next
	cid := r.container
	r.container = ""
	if r.status.State == Error { // erreur d'avant ce changement
		r.setState(Stopped, "")
	}
	r.mu.Unlock()
	if cid != "" {
		if err := m.dk.RemoveContainer(ctx, cid); err != nil && !errors.Is(err, docker.ErrNotFound) {
			// sans gravité : le prochain démarrage remplace un conteneur du même nom
			m.log.Warn("suppression de l'ancien conteneur", "serveur", id, "err", err)
		}
	}
	return nil
}

// Update modifie ce qui peut changer après la création (nom, mémoire, pochette, réglages de jeu) et
// l'enregistre. Le conteneur n'est pas touché : il est recréé au prochain démarrage si sa configuration
// a changé (Status.RestartNeeded le signale tant que le serveur tourne).
func (m *Manager) Update(ctx context.Context, id string, fn func(s *store.Server) error) (store.Server, error) {
	r, err := m.get(id)
	if err != nil {
		return store.Server{}, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	next := r.srv
	next.Settings = maps.Clone(r.srv.Settings)
	if err := fn(&next); err != nil {
		return store.Server{}, err
	}
	if err := m.st.UpdateServer(ctx, &next); err != nil {
		return store.Server{}, err
	}
	r.srv = next
	r.publishState()
	return next, nil
}

// Touch modifie la copie en mémoire d'un serveur (pour une valeur déjà enregistrée en base, comme le nom du
// profil actif) et publie son état. Le conteneur n'est pas touché.
func (m *Manager) Touch(id string, fn func(s *store.Server)) {
	r, err := m.get(id)
	if err != nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	fn(&r.srv)
	r.publishState()
}

// Query envoie une commande par RCON sans l'ajouter à la console : lectures périodiques (progression de la
// prégénération…), qui noieraient la console.
func (m *Manager) Query(id, cmd string) (string, error) {
	r, err := m.get(id)
	if err != nil {
		return "", err
	}
	r.mu.Lock()
	up := r.status.State == Running
	r.mu.Unlock()
	if !up {
		return "", ErrNotRunning
	}
	return r.rcon().Command(cmd)
}
