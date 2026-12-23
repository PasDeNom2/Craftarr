package install

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/craftarr/craftarr/v2/internal/content"
	"github.com/craftarr/craftarr/v2/internal/store"
)

// SourceOwner : propriétaire de la clé d'un catalogue dans le coffre.
func SourceOwner(id string) string { return "source:" + id }

// LoadSources (re)lit les catalogues personnalisés actifs.
func (s *Service) LoadSources(ctx context.Context) error {
	list, err := s.st.Sources(ctx)
	if err != nil {
		return err
	}
	m := map[string]*content.Custom{}
	for _, src := range list {
		if !src.Enabled {
			continue
		}
		if c, err := s.customOf(ctx, src); err == nil {
			m[src.ID] = c
		} else {
			s.log.Warn("catalogue personnalisé illisible", "nom", src.Name, "err", err)
		}
	}
	s.customMu.Lock()
	s.custom = m
	s.customMu.Unlock()
	return nil
}

func (s *Service) customOf(ctx context.Context, src store.Source) (*content.Custom, error) {
	c := &content.Custom{ID: src.ID, Pool: s.Modrinth.Pool, MR: s.Modrinth, CF: s.CurseForge}
	if err := json.Unmarshal([]byte(src.Config), &c.Config); err != nil {
		return nil, err
	}
	c.Config.Defaults()
	if n, ct, err := s.st.Secret(ctx, SourceOwner(src.ID), "key"); err == nil {
		k, err := s.box.Open(SourceOwner(src.ID), "key", n, ct)
		if err != nil {
			return nil, err
		}
		c.Key = string(k)
	}
	return c, nil
}

// SourceHasKey : une clé est-elle enregistrée pour ce catalogue ?
func (s *Service) SourceHasKey(ctx context.Context, id string) bool {
	_, _, err := s.st.Secret(ctx, SourceOwner(id), "key")
	return err == nil
}

// SaveSource enregistre un catalogue. key nil : clé inchangée ; vide : retirée.
func (s *Service) SaveSource(ctx context.Context, src store.Source, key *string) error {
	if err := s.st.PutSource(ctx, src); err != nil {
		return err
	}
	if key != nil {
		if *key == "" {
			if err := s.st.DeleteSecret(ctx, SourceOwner(src.ID), "key"); err != nil {
				return err
			}
		} else {
			n, ct := s.box.Seal(SourceOwner(src.ID), "key", []byte(*key))
			if err := s.st.PutSecret(ctx, SourceOwner(src.ID), "key", n, ct); err != nil {
				return err
			}
		}
	}
	return s.LoadSources(ctx)
}

func (s *Service) DeleteSource(ctx context.Context, id string) error {
	if err := s.st.DeleteSource(ctx, id); err != nil {
		return err
	}
	if err := s.st.DeleteSecret(ctx, SourceOwner(id), "key"); err != nil {
		return err
	}
	return s.LoadSources(ctx)
}

// TestSource interroge un catalogue, actif ou non : nombre de modpacks trouvés et premier d'entre eux.
func (s *Service) TestSource(ctx context.Context, id string) ([]content.Hit, error) {
	list, err := s.st.Sources(ctx)
	if err != nil {
		return nil, err
	}
	for _, src := range list {
		if src.ID == id {
			c, err := s.customOf(ctx, src)
			if err != nil {
				return nil, err
			}
			hits, _, err := c.Search(ctx, content.Query{Type: "modpack"})
			return hits, err
		}
	}
	return nil, errors.New("catalogue introuvable")
}
