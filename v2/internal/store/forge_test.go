package store

import (
	"context"
	"path/filepath"
	"testing"
)

// La migration 14 élargit la contrainte sans rien perdre, et la nouvelle liste reste vérifiée.
func TestForgeKinds(t *testing.T) {
	ctx := context.Background()
	s, err := Open(ctx, filepath.Join(t.TempDir(), "t.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.Migrate(ctx, nil); err != nil {
		t.Fatal(err)
	}
	for i, k := range []string{"forge", "neoforge", "paper"} {
		if err := s.CreateServer(ctx, &Server{Name: k, Kind: k, RAMMB: 2048, Port: 25565 + i, CoverBiome: "plains", CoverTech: "riso"}); err != nil {
			t.Errorf("%s : %v", k, err)
		}
	}
	if err := s.CreateServer(ctx, &Server{Name: "x", Kind: "inconnu", RAMMB: 2048, Port: 25600}); err == nil {
		t.Error("type inconnu accepté")
	}
	var ok string
	if err := s.DB.QueryRow(`PRAGMA integrity_check`).Scan(&ok); err != nil || ok != "ok" {
		t.Errorf("intégrité : %s %v", ok, err)
	}
}
