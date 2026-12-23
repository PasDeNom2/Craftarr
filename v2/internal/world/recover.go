package world

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"

	"github.com/craftarr/craftarr/v2/internal/store"
)

// Un changement de profil échange deux dossiers puis enregistre l'échange en base. S'il est coupé entre les
// deux, cette marque permet de remettre les dossiers en accord avec la base au démarrage suivant.

type swapMark struct {
	Archive string `json:"archive"` // profil créé pour l'installation active
	Profile string `json:"profile"` // profil activé (vide : installation neuve)
}

func (s *Service) markPath(srvID string) string {
	return filepath.Join(filepath.Dir(s.mgr.ServerDir(srvID)), "profile-switch.json")
}

func (s *Service) markSwap(srvID, archive, profile string) (done func(), err error) {
	b, _ := json.Marshal(swapMark{archive, profile})
	p := s.markPath(srvID)
	if err := os.WriteFile(p, b, 0o644); err != nil {
		return nil, err
	}
	return func() { os.Remove(p) }, nil
}

// Recover termine ou annule les changements de profil interrompus (à appeler avant le superviseur).
func (s *Service) Recover(ctx context.Context) {
	list, err := s.st.ListServers(ctx)
	if err != nil {
		return
	}
	for _, sv := range list {
		b, err := os.ReadFile(s.markPath(sv.ID))
		if err != nil {
			continue
		}
		var m swapMark
		if json.Unmarshal(b, &m) == nil && m.Archive != "" {
			if err := s.undoSwap(ctx, sv, m); err != nil {
				s.log.Error("changement de profil interrompu", "serveur", sv.Name, "err", err)
				continue
			}
		}
		os.Remove(s.markPath(sv.ID))
	}
}

func (s *Service) undoSwap(ctx context.Context, sv *store.Server, m swapMark) error {
	if _, err := s.st.Profile(ctx, sv.ID, m.Archive); err == nil {
		return nil // enregistré en base : les dossiers étaient déjà échangés
	}
	exists := func(p string) bool { _, err := os.Stat(p); return err == nil }
	dir, arch := s.mgr.ServerDir(sv.ID), s.profileDir(sv.ID, m.Archive)
	if !exists(arch) {
		return nil // rien n'avait encore bougé
	}
	if exists(dir) {
		if m.Profile != "" && !exists(s.profileDir(sv.ID, m.Profile)) {
			if err := os.Rename(dir, s.profileDir(sv.ID, m.Profile)); err != nil {
				return err
			}
		} else if err := os.Remove(dir); err != nil { // dossier neuf : vide
			return err
		}
	}
	s.log.Info("changement de profil interrompu : installation précédente remise en place", "serveur", sv.Name)
	return os.Rename(arch, dir)
}
