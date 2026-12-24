package backup

import (
	"context"
	"os"
	"path/filepath"
	"time"

	"github.com/craftarr/craftarr/v2/internal/content"
	"github.com/craftarr/craftarr/v2/internal/store"
)

// maxArchive : taille décompressée maximale d'une sauvegarde ZIP convertie.
const maxArchive = 64 << 30

// ImportArchive convertit une sauvegarde ZIP (celles de la v1 : mondes et fichiers de réglages à la racine)
// en instantané restic du serveur, daté de sa création. L'archive est extraite dans un dossier temporaire,
// dont le chemin est gardé comme racine de l'instantané ; la restauration ne remplace que ce qu'elle contient.
func (s *Service) ImportArchive(ctx context.Context, srvID, zipPath string, at time.Time, note string) (*store.Backup, error) {
	if err := s.ensure(ctx); err != nil {
		return nil, err
	}
	id := store.NewID()
	tmp := filepath.Join(s.data, "cache", "v1-backups", id)
	if err := os.MkdirAll(tmp, 0o700); err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)
	files, size, err := content.ExtractDir(ctx, zipPath, tmp, maxArchive, func(rel string) (string, bool) { return rel, true }, nil)
	if err != nil {
		return nil, err
	}
	t0 := time.Now()
	args := []string{"backup", "--json", "--host", "craftarr", "--tag", tag(srvID), "--tag", "trigger:reprise-v1",
		"--time", at.Local().Format("2006-01-02 15:04:05"), tmp}
	sum, err := s.snapshot(ctx, nil, args)
	if err != nil {
		return nil, err
	}
	added := sum.Packed
	if added == 0 {
		added = sum.DataAdded
	}
	b := &store.Backup{ID: id, ServerID: srvID, SnapshotID: sum.Snapshot, Trigger: ImportedV1, Note: note, Files: int64(files),
		BytesAdded: added, BytesTotal: size, DurationMS: time.Since(t0).Milliseconds(), CreatedAt: at.UnixMilli(), Root: tmp}
	if err := s.st.InsertBackup(ctx, b); err != nil {
		return nil, err
	}
	return b, nil
}
