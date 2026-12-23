// Package backup : sauvegardes restic des serveurs (dépôt local dédupliqué et chiffré), rétention,
// restauration et export ZIP en flux.
//
// Pendant la sauvegarde d'un serveur en marche, ses écritures sont suspendues (save-off, puis
// save-all flush, dont la réponse RCON n'arrive qu'une fois le monde écrit) et reprennent dès la fin.
package backup

import (
	"bufio"
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/craftarr/craftarr/v2/internal/events"
	"github.com/craftarr/craftarr/v2/internal/level"
	"github.com/craftarr/craftarr/v2/internal/secret"
	"github.com/craftarr/craftarr/v2/internal/servers"
	"github.com/craftarr/craftarr/v2/internal/store"
	"github.com/craftarr/craftarr/v2/internal/tasks"
)

var (
	ErrNoRestic = errors.New("restic est introuvable : les sauvegardes sont indisponibles")
	ErrNotFound = errors.New("sauvegarde introuvable")
)

// Triggers (affichés tels quels).
const (
	Manual        = "manuelle"
	Scheduled     = "planifiée"
	BeforeUpdate  = "avant mise à jour"
	BeforeRestore = "avant restauration"
	BeforeImport  = "avant import du monde"
	ImportedV1    = "reprise v1" // sauvegarde ZIP de la v1 convertie : mondes et réglages seulement
	Fetched       = "hors site"  // instantané rapatrié du dépôt hors site
)

// exclus : régénérés par le serveur, ou propres à Craftarr
var excludes = []string{"logs", "crash-reports", "debug", "cache", ".cache", "*.tmp", "*.lock"}

// metaFile : état de Craftarr joint à chaque sauvegarde (modpack, fichiers suivis), relu à la restauration.
const metaFile = ".craftarr-backup.json"

type meta struct {
	MCVersion string                `json:"mcVersion"`
	Kind      string                `json:"kind"`
	Pack      store.Pack            `json:"pack"`
	Installed []store.InstalledFile `json:"installed"`
}

// Servers : ce que le service attend du gestionnaire de serveurs (servers.Manager).
type Servers interface {
	Server(id string) (store.Server, error)
	ServerDir(id string) string
	Status(id string) (servers.Status, error)
	Statuses(allow func(string) bool) []servers.Status
	Command(id, actor, cmd string) (string, error)
	Hold(ctx context.Context, id, detail string) (wasUp bool, release func(start bool), err error)
	Reconfigure(ctx context.Context, id string, fn func(s *store.Server)) error
	PauseSaves(id, actor string) (resume func(), err error)
}

type Service struct {
	st   *store.Store
	mgr  Servers
	run  *tasks.Runner
	log  *slog.Logger
	bin  string
	repo string
	data string // dossier des données (/data)
	pw   string // mot de passe du dépôt local
	env  []string
	box  *secret.Box

	offMu sync.Mutex // une seule opération sur le dépôt hors site à la fois

	// Events reçoit la fin des sauvegardes lancées par Submit (manuelles, planifiées, automatisations).
	Events events.Sink

	initMu sync.Mutex
	ready  bool
	pruneM sync.Mutex // forget --prune prend un verrou exclusif sur le dépôt
}

// New : bin = chemin de restic (vide = cherché dans le PATH), dataDir = /data.
func New(st *store.Store, mgr Servers, run *tasks.Runner, key []byte, bin, dataDir string, log *slog.Logger) *Service {
	if bin == "" {
		bin = "restic"
	}
	if p, err := exec.LookPath(bin); err == nil {
		bin = p
	} else {
		bin = ""
	}
	repo := filepath.Join(dataDir, "backups", "repo")
	tmp := filepath.Join(dataDir, "cache", "restic-tmp")
	os.MkdirAll(tmp, 0o700)
	pw := hex.EncodeToString(secret.Derive(key, "restic"))
	// environnement minimal construit explicitement : rien n'est hérité du processus
	env := []string{
		"RESTIC_REPOSITORY=" + repo,
		"RESTIC_PASSWORD=" + pw,
		"RESTIC_CACHE_DIR=" + filepath.Join(dataDir, "cache", "restic"),
		"TMPDIR=" + tmp,
		"HOME=" + tmp,
		"RESTIC_PROGRESS_FPS=4",
	}
	return &Service{st: st, mgr: mgr, run: run, log: log, bin: bin, repo: repo, data: dataDir, pw: pw, env: env, box: secret.NewBox(key)}
}

func (s *Service) Available() bool { return s.bin != "" }

// restic exécute une commande restic ; la sortie standard est passée à out (ligne par ligne) si non nul.
func (s *Service) restic(ctx context.Context, out func(line []byte), args ...string) error {
	return s.resticEnv(ctx, s.env, out, args...)
}

// resticEnv : comme restic, avec un autre environnement (dépôt hors site).
func (s *Service) resticEnv(ctx context.Context, env []string, out func(line []byte), args ...string) error {
	if s.bin == "" {
		return ErrNoRestic
	}
	cmd := exec.CommandContext(ctx, s.bin, append([]string{"--retry-lock", "2m"}, args...)...)
	cmd.Env = env
	cmd.WaitDelay = 10 * time.Second
	var stderr bytes.Buffer
	cmd.Stderr = &limited{w: &stderr, n: 8 << 10}
	var stdout io.ReadCloser
	if out != nil {
		var err error
		if stdout, err = cmd.StdoutPipe(); err != nil {
			return err
		}
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	if out != nil {
		sc := bufio.NewScanner(stdout)
		sc.Buffer(make([]byte, 64<<10), 4<<20)
		for sc.Scan() {
			out(sc.Bytes())
		}
		io.Copy(io.Discard, stdout)
	}
	if err := cmd.Wait(); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		msg := strings.TrimSpace(stderr.String())
		if i := strings.LastIndex(msg, "\n"); i >= 0 && len(msg) > 400 {
			msg = msg[i+1:]
		}
		return fmt.Errorf("restic %s : %v : %s", args[0], err, msg)
	}
	return nil
}

type limited struct {
	w io.Writer
	n int
}

func (l *limited) Write(p []byte) (int, error) {
	if l.n > 0 {
		k := min(len(p), l.n)
		l.w.Write(p[:k])
		l.n -= k
	}
	return len(p), nil
}

// ensure crée le dépôt au premier usage et lève les verrous laissés par un arrêt brutal.
func (s *Service) ensure(ctx context.Context) error {
	s.initMu.Lock()
	defer s.initMu.Unlock()
	if s.ready {
		return nil
	}
	if s.bin == "" {
		return ErrNoRestic
	}
	if _, err := os.Stat(filepath.Join(s.repo, "config")); errors.Is(err, os.ErrNotExist) {
		if err := os.MkdirAll(filepath.Dir(s.repo), 0o700); err != nil {
			return err
		}
		if err := s.restic(ctx, nil, "init"); err != nil {
			return err
		}
		s.log.Info("dépôt de sauvegarde créé", "chemin", s.repo)
	} else if err := s.restic(ctx, nil, "unlock"); err != nil {
		return err
	}
	s.ready = true
	return nil
}

func tag(srvID string) string { return "srv:" + srvID }

// ---- sauvegarde ----

// Submit lance une sauvegarde dans une tâche du serveur.
func (s *Service) Submit(srvID, trigger, note, by string) (tasks.Info, error) {
	if !s.Available() {
		return tasks.Info{}, ErrNoRestic
	}
	return s.run.Submit(srvID, "backup", "Sauvegarde", by, func(ctx context.Context, t *tasks.T) error {
		b, err := s.Backup(ctx, t, srvID, trigger, note, by)
		s.emitDone(srvID, trigger, b, err, ctx.Err() != nil)
		if err != nil {
			return err
		}
		t.SetResult(b)
		return s.Prune(ctx, srvID)
	})
}

// Backup sauvegarde le dossier du serveur, dans la tâche en cours (utilisé aussi avant une mise à jour,
// serveur arrêté). Un serveur en marche suspend ses écritures le temps de la sauvegarde.
func (s *Service) Backup(ctx context.Context, t *tasks.T, srvID, trigger, note, by string) (*store.Backup, error) {
	t.Phase("Préparation du dépôt")
	if err := s.ensure(ctx); err != nil {
		return nil, err
	}
	srv, err := s.mgr.Server(srvID)
	if err != nil {
		return nil, err
	}
	dir := s.mgr.ServerDir(srvID)
	if _, err := os.Stat(dir); err != nil {
		return nil, fmt.Errorf("dossier du serveur introuvable : %w", err)
	}
	if err := s.writeMeta(ctx, dir, &srv); err != nil {
		return nil, err
	}

	t0 := time.Now()
	var paused time.Time
	resume := func() {}
	if st, err := s.mgr.Status(srvID); err == nil && st.State == servers.Running {
		t.Phase("Pause des écritures du monde")
		if on, err := s.mgr.PauseSaves(srvID, "sauvegarde"); err == nil {
			paused, resume = time.Now(), on
			defer resume()
			// la réponse n'arrive qu'une fois les régions écrites sur le disque
			if _, err := s.mgr.Command(srvID, "sauvegarde", "save-all flush"); err != nil {
				resume()
				return nil, fmt.Errorf("save-all : %w", err)
			}
		} else {
			s.log.Warn("save-off impossible : sauvegarde sans pause des écritures", "serveur", srvID, "err", err)
		}
	}

	t.Phase("Sauvegarde")
	args := []string{"backup", "--json", "--host", "craftarr", "--tag", tag(srvID), "--tag", "trigger:" + strings.ReplaceAll(trigger, " ", "-")}
	for _, e := range excludes {
		args = append(args, "--exclude", filepath.Join(dir, e))
	}
	args = append(args, dir)
	final, err := s.snapshot(ctx, t, args)
	var pause time.Duration
	if !paused.IsZero() {
		resume()
		pause = time.Since(paused)
	}
	if err != nil {
		return nil, err
	}
	added := final.Packed
	if added == 0 {
		added = final.DataAdded
	}
	b := &store.Backup{ID: store.NewID(), ServerID: srvID, SnapshotID: final.Snapshot, Trigger: trigger, Note: note, CreatedBy: by,
		Files: final.FilesNew + final.FilesChg + final.FilesUnmod, BytesAdded: added, BytesTotal: final.Processed,
		DurationMS: time.Since(t0).Milliseconds(), PauseMS: pause.Milliseconds(), CreatedAt: store.Now()}
	if err := s.st.InsertBackup(ctx, b); err != nil {
		return nil, err
	}
	return b, nil
}

// summary : résumé de « restic backup --json ».
type summary struct {
	MessageType string `json:"message_type"`
	TotalBytes  int64  `json:"total_bytes"`
	BytesDone   int64  `json:"bytes_done"`
	FilesNew    int64  `json:"files_new"`
	FilesChg    int64  `json:"files_changed"`
	FilesUnmod  int64  `json:"files_unmodified"`
	DataAdded   int64  `json:"data_added"`
	Packed      int64  `json:"data_added_packed"`
	Processed   int64  `json:"total_bytes_processed"`
	Snapshot    string `json:"snapshot_id"`
}

// snapshot exécute « restic backup » (args complets) en suivant la progression.
func (s *Service) snapshot(ctx context.Context, t *tasks.T, args []string) (summary, error) {
	var final summary
	err := s.restic(ctx, func(line []byte) {
		var m summary
		if json.Unmarshal(line, &m) != nil {
			return
		}
		switch m.MessageType {
		case "status":
			if t != nil {
				t.Progress(m.BytesDone, m.TotalBytes)
			}
		case "summary":
			final = m
		}
	}, args...)
	if err == nil && final.Snapshot == "" {
		err = errors.New("restic n'a pas renvoyé d'instantané")
	}
	return final, err
}

func (s *Service) writeMeta(ctx context.Context, dir string, srv *store.Server) error {
	inst, err := s.st.InstalledFiles(ctx, srv.ID)
	if err != nil {
		return err
	}
	b, _ := json.Marshal(meta{MCVersion: srv.MCVersion, Kind: srv.Kind, Pack: srv.Pack, Installed: inst})
	return os.WriteFile(filepath.Join(dir, metaFile), b, 0o644)
}

// Prune applique la rétention du serveur (restic forget --prune), puis aligne la liste en base.
func (s *Service) Prune(ctx context.Context, srvID string) error {
	p, err := s.st.Policy(ctx, srvID)
	if err != nil {
		return err
	}
	s.pruneM.Lock()
	defer s.pruneM.Unlock()
	args := []string{"forget", "--dry-run", "--json", "--tag", tag(srvID), "--keep-last", fmt.Sprint(p.KeepLast)}
	for _, k := range []struct {
		flag string
		n    int
	}{{"--keep-daily", p.KeepDaily}, {"--keep-weekly", p.KeepWeekly}, {"--keep-monthly", p.KeepMonthly}} {
		if k.n > 0 {
			args = append(args, k.flag, fmt.Sprint(k.n))
		}
	}
	// restic dit ce que la politique retirerait ; les sauvegardes épinglées en sont ôtées avant de le faire
	var buf bytes.Buffer
	if err := s.restic(ctx, func(l []byte) { buf.Write(l) }, args...); err != nil {
		return err
	}
	var groups []struct {
		Remove []struct {
			ID string `json:"id"`
		} `json:"remove"`
	}
	if buf.Len() > 0 {
		if err := json.Unmarshal(buf.Bytes(), &groups); err != nil {
			return fmt.Errorf("réponse de restic illisible : %w", err)
		}
	}
	list, err := s.st.Backups(ctx, srvID)
	if err != nil {
		return err
	}
	pinned := map[string]bool{}
	for _, b := range list {
		if b.Pinned {
			pinned[b.SnapshotID] = true
		}
	}
	drop := []string{"forget", "--prune"}
	for _, g := range groups {
		for _, sn := range g.Remove {
			if !pinned[sn.ID] {
				drop = append(drop, sn.ID)
			}
		}
	}
	if len(drop) > 2 {
		if err := s.restic(ctx, nil, drop...); err != nil {
			return err
		}
	}
	return s.sync(ctx, srvID)
}

// ErrPinned : une sauvegarde épinglée ne se supprime pas par mégarde.
var ErrPinned = errors.New("cette sauvegarde est épinglée : libérez-la avant de la supprimer")

// Check : résultat de la dernière vérification du dépôt.
type Check struct {
	At    int64  `json:"at"`
	Error string `json:"error,omitempty"`
}

const checkKey = "backup.check"

// LastCheck : dernière vérification (nil s'il n'y en a pas eu).
func (s *Service) LastCheck(ctx context.Context) *Check {
	v, err := s.st.KV(ctx, checkKey)
	if err != nil || v == "" {
		return nil
	}
	var c Check
	if json.Unmarshal([]byte(v), &c) != nil {
		return nil
	}
	return &c
}

// CheckRepo vérifie la structure du dépôt et relit une petite partie de ses données, tirée au sort.
func (s *Service) CheckRepo(ctx context.Context) (Check, error) {
	if err := s.ensure(ctx); err != nil {
		return Check{}, err
	}
	s.pruneM.Lock()
	err := s.restic(ctx, nil, "check", "--read-data-subset=2%")
	s.pruneM.Unlock()
	if ctx.Err() != nil {
		return Check{}, ctx.Err()
	}
	c := Check{At: time.Now().UnixMilli()}
	if err != nil {
		c.Error = err.Error()
		s.log.Error("vérification du dépôt de sauvegardes", "err", err)
		if s.Events != nil {
			s.Events(events.Event{Kind: events.RepoDamaged, Text: "La vérification du dépôt de sauvegardes a échoué : " + c.Error, At: c.At, Bad: true})
		}
	}
	b, _ := json.Marshal(c)
	return c, s.st.SetKV(ctx, checkKey, string(b))
}

// CheckWeekly vérifie le dépôt chaque semaine, quand aucune tâche n'est en cours.
func (s *Service) CheckWeekly(ctx context.Context) {
	if !s.Available() {
		return
	}
	t := time.NewTicker(30 * time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		if _, err := os.Stat(filepath.Join(s.repo, "config")); err != nil || len(s.run.Active()) > 0 {
			continue // pas encore de sauvegarde, ou machine occupée
		}
		if c := s.LastCheck(ctx); c != nil && time.Since(time.UnixMilli(c.At)) < 7*24*time.Hour {
			continue
		}
		if _, err := s.CheckRepo(ctx); err != nil && ctx.Err() == nil {
			s.log.Warn("vérification du dépôt de sauvegardes", "err", err)
		}
	}
}

// sync retire de la base les sauvegardes dont l'instantané a disparu du dépôt.
func (s *Service) sync(ctx context.Context, srvID string) error {
	var buf bytes.Buffer
	if err := s.restic(ctx, func(l []byte) { buf.Write(l) }, "snapshots", "--json", "--tag", tag(srvID)); err != nil {
		return err
	}
	var snaps []struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(buf.Bytes(), &snaps); err != nil {
		return err
	}
	keep := map[string]bool{}
	for _, sn := range snaps {
		keep[sn.ID] = true
	}
	return s.st.KeepBackups(ctx, srvID, keep)
}

// Delete oublie un instantané (les données non partagées sont libérées au prochain nettoyage).
func (s *Service) Delete(ctx context.Context, srvID, id string) error {
	b, err := s.st.BackupByID(ctx, srvID, id)
	if err != nil {
		return ErrNotFound
	}
	if b.Pinned {
		return ErrPinned
	}
	if err := s.ensure(ctx); err != nil {
		return err
	}
	s.pruneM.Lock()
	defer s.pruneM.Unlock()
	if err := s.restic(ctx, nil, "forget", "--prune", b.SnapshotID); err != nil {
		return err
	}
	return s.st.DeleteBackup(ctx, id)
}

// DeleteAll efface toutes les sauvegardes d'un serveur supprimé, épinglées comprises.
func (s *Service) DeleteAll(ctx context.Context, srvID string) error {
	list, err := s.st.Backups(ctx, srvID)
	if err != nil || len(list) == 0 {
		return err
	}
	if err := s.ensure(ctx); err != nil {
		return err
	}
	s.pruneM.Lock()
	defer s.pruneM.Unlock()
	args := []string{"forget", "--prune"}
	for _, b := range list {
		args = append(args, b.SnapshotID)
	}
	if err := s.restic(ctx, nil, args...); err != nil {
		return err
	}
	return s.st.KeepBackups(ctx, srvID, map[string]bool{})
}

// BeforeUpdate : sauvegarde de sécurité d'un serveur arrêté, avant d'appliquer une mise à jour
// (si la politique du serveur la demande et si restic est disponible).
func (s *Service) BeforeUpdate(ctx context.Context, t *tasks.T, srvID string) error {
	if !s.Available() {
		return nil
	}
	if p, err := s.st.Policy(ctx, srvID); err != nil || !p.BeforeUpdate {
		return err
	}
	_, err := s.Backup(ctx, t, srvID, BeforeUpdate, "", "")
	return err
}

// ---- restauration ----

// Restore remplace le dossier du serveur (ou seulement ses mondes) par une sauvegarde. Une sauvegarde
// « avant restauration » est faite d'abord : l'opération elle-même peut être annulée par une restauration.
func (s *Service) Restore(srvID, id string, worldOnly bool, by string) (tasks.Info, error) {
	b, err := s.st.BackupByID(context.Background(), srvID, id)
	if err != nil {
		return tasks.Info{}, ErrNotFound
	}
	title := "Restauration"
	if worldOnly {
		title = "Restauration du monde"
	}
	return s.run.Submit(srvID, "backup.restore", title, by, func(ctx context.Context, t *tasks.T) (err error) {
		if err := s.ensure(ctx); err != nil {
			return err
		}
		dir := s.mgr.ServerDir(srvID)
		tmp := filepath.Join(filepath.Dir(dir), "restore.tmp")
		os.RemoveAll(tmp)
		defer os.RemoveAll(tmp)

		t.Phase("Extraction de la sauvegarde")
		// extraite à côté pendant que le serveur tourne encore : l'interruption ne dure que l'échange
		err = s.restic(ctx, func(line []byte) {
			var m struct {
				MessageType string `json:"message_type"`
				TotalBytes  int64  `json:"total_bytes"`
				BytesDone   int64  `json:"bytes_restored"`
			}
			if json.Unmarshal(line, &m) == nil && m.MessageType == "status" {
				t.Progress(m.BytesDone, m.TotalBytes)
			}
		}, "restore", "--json", b.SnapshotID+":"+filepath.ToSlash(rootOf(b, dir)), "--target", tmp)
		if err != nil {
			return err
		}

		t.Phase("Arrêt du serveur")
		wasUp, release, err := s.mgr.Hold(ctx, srvID, title)
		if err != nil {
			return err
		}
		defer func() { release(wasUp) }()

		if _, err := s.Backup(ctx, t, srvID, BeforeRestore, "", by); err != nil {
			return fmt.Errorf("sauvegarde de sécurité impossible, rien n'a été restauré : %w", err)
		}

		t.Phase("Remplacement des fichiers")
		if worldOnly {
			return swapWorlds(dir, tmp)
		}
		if b.Trigger == ImportedV1 {
			// la sauvegarde de la v1 ne contient que les mondes et les réglages : le reste (mods, serveur) est gardé
			return swapEntries(dir, tmp)
		}
		old := filepath.Join(filepath.Dir(dir), "server.old")
		os.RemoveAll(old)
		if err := os.Rename(dir, old); err != nil {
			return err
		}
		if err := os.Rename(tmp, dir); err != nil {
			os.Rename(old, dir)
			return err
		}
		if err := s.restoreMeta(ctx, srvID, dir); err != nil {
			// fichiers et base doivent rester cohérents : retour à l'état précédent
			os.RemoveAll(tmp)
			os.Rename(dir, tmp)
			os.Rename(old, dir)
			return err
		}
		os.RemoveAll(old)
		return nil
	})
}

// rootOf : dossier du serveur dans l'instantané.
func rootOf(b store.Backup, dir string) string {
	if b.Root != "" {
		return b.Root
	}
	return dir
}

// swapEntries remplace, à la racine du serveur, chaque élément présent dans la sauvegarde.
func swapEntries(dir, tmp string) error {
	ents, err := os.ReadDir(tmp)
	if err != nil || len(ents) == 0 {
		return errors.New("sauvegarde vide")
	}
	for _, e := range ents {
		dst := filepath.Join(dir, e.Name())
		old := dst + ".old"
		os.RemoveAll(old)
		if _, err := os.Lstat(dst); err == nil {
			if err := os.Rename(dst, old); err != nil {
				return err
			}
		}
		if err := os.Rename(filepath.Join(tmp, e.Name()), dst); err != nil {
			os.Rename(old, dst)
			return err
		}
		os.RemoveAll(old)
	}
	return nil
}

// swapWorlds remplace les dossiers du monde par ceux de la sauvegarde. Le monde a pu être renommé
// (level-name) depuis : celui de la sauvegarde prend le nom du monde actuel.
func swapWorlds(dir, tmp string) error {
	cur, from := level.Name(dir), level.Name(tmp)
	if _, err := os.Stat(filepath.Join(tmp, from)); err != nil {
		from = cur // sauvegarde sans server.properties (reprise v1)
	}
	ents, err := os.ReadDir(tmp)
	if err != nil {
		return err
	}
	found := false
	for _, e := range ents {
		suffix, ok := level.Suffix(from, e.Name())
		if !ok || !e.IsDir() {
			continue
		}
		found = true
		dst := filepath.Join(dir, cur+suffix)
		old := dst + ".old"
		os.RemoveAll(old)
		if _, err := os.Stat(dst); err == nil {
			if err := os.Rename(dst, old); err != nil {
				return err
			}
		}
		if err := os.Rename(filepath.Join(tmp, e.Name()), dst); err != nil {
			os.Rename(old, dst)
			return err
		}
		os.RemoveAll(old)
	}
	if !found {
		return errors.New("aucun monde dans cette sauvegarde")
	}
	return nil
}

// restoreMeta remet en base le modpack et les fichiers suivis tels qu'au moment de la sauvegarde.
func (s *Service) restoreMeta(ctx context.Context, srvID, dir string) error {
	raw, err := os.ReadFile(filepath.Join(dir, metaFile))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	var m meta
	if err := json.Unmarshal(raw, &m); err != nil {
		return err
	}
	cur, err := s.st.InstalledFiles(ctx, srvID)
	if err != nil {
		return err
	}
	var remove []string
	for _, f := range cur {
		remove = append(remove, f.Path)
	}
	if err := s.st.ReplaceInstalled(ctx, srvID, remove, m.Installed); err != nil {
		return err
	}
	srv, err := s.mgr.Server(srvID)
	if err != nil {
		return err
	}
	if m.Kind == "" {
		m.Kind = srv.Kind
	}
	if srv.Kind == m.Kind && srv.MCVersion == m.MCVersion && srv.Pack == m.Pack {
		return nil
	}
	return s.mgr.Reconfigure(ctx, srvID, func(sv *store.Server) { sv.Kind, sv.MCVersion, sv.Pack = m.Kind, m.MCVersion, m.Pack })
}

// ---- export ----

// Export écrit la sauvegarde en ZIP, en flux (rien n'est stocké).
func (s *Service) Export(ctx context.Context, srvID, id string, w io.Writer) error {
	b, err := s.st.BackupByID(ctx, srvID, id)
	if err != nil {
		return ErrNotFound
	}
	if err := s.ensure(ctx); err != nil {
		return err
	}
	if s.bin == "" {
		return ErrNoRestic
	}
	cmd := exec.CommandContext(ctx, s.bin, "dump", "--archive", "zip", b.SnapshotID+":"+filepath.ToSlash(rootOf(b, s.mgr.ServerDir(srvID))), "/")
	cmd.Env = s.env
	cmd.Stdout = w
	var stderr bytes.Buffer
	cmd.Stderr = &limited{w: &stderr, n: 4 << 10}
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("restic dump : %v : %s", err, strings.TrimSpace(stderr.String()))
	}
	return nil
}

// ---- planification ----

// Schedule lance les sauvegardes planifiées (vérifié chaque minute). Un serveur arrêté n'est pas
// sauvegardé : rien n'a changé depuis sa dernière sauvegarde.
func (s *Service) Schedule(ctx context.Context) {
	if !s.Available() {
		s.log.Warn("restic introuvable : sauvegardes désactivées")
		return
	}
	tick := time.NewTicker(time.Minute)
	defer tick.Stop()
	tried := map[string]time.Time{} // après un échec, pas de nouvel essai avant 30 minutes
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		for _, st := range s.mgr.Statuses(func(string) bool { return true }) {
			if st.State != servers.Running {
				continue
			}
			p, err := s.st.Policy(ctx, st.ID)
			if err != nil || p.EveryHours == 0 {
				continue
			}
			last, err := s.st.LastBackupAt(ctx, st.ID)
			if err != nil || time.Since(time.UnixMilli(last)) < time.Duration(p.EveryHours)*time.Hour {
				continue
			}
			// déjà une tâche pour ce serveur (sauvegarde ou autre) : on réessaie à la minute suivante
			busy := false
			for _, a := range s.run.Active() {
				busy = busy || a.ServerID == st.ID
			}
			if busy || time.Since(tried[st.ID]) < 30*time.Minute {
				continue
			}
			tried[st.ID] = time.Now()
			if _, err := s.Submit(st.ID, Scheduled, "", ""); err != nil {
				s.log.Warn("sauvegarde planifiée", "serveur", st.ID, "err", err)
			}
		}
	}
}

// Stats : taille réelle du dépôt (après déduplication et compression).
func (s *Service) Stats(ctx context.Context) (stored int64, err error) {
	err = filepath.WalkDir(s.repo, func(_ string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if !d.IsDir() {
			if fi, e := d.Info(); e == nil {
				stored += fi.Size()
			}
		}
		return nil
	})
	return
}

func (s *Service) emitDone(srvID, trigger string, b *store.Backup, err error, cancelled bool) {
	if s.Events == nil || cancelled {
		return
	}
	name := srvID
	if sv, e := s.st.ServerByID(context.Background(), srvID); e == nil {
		name = sv.Name
	}
	ev := events.Event{Kind: events.BackupDone, Server: srvID, ServerName: name, At: time.Now().UnixMilli()}
	if err != nil {
		ev.Kind, ev.Bad, ev.Text = events.BackupFailed, true, fmt.Sprintf("Sauvegarde %s de %s en échec : %v", trigger, name, err)
	} else {
		ev.Text = fmt.Sprintf("Sauvegarde %s de %s terminée en %s s (+%s).", trigger, name, frDec(float64(b.DurationMS)/1000), human(b.BytesAdded))
	}
	s.Events(ev)
}

func human(n int64) string {
	switch {
	case n >= 1<<30:
		return frDec(float64(n)/(1<<30)) + " Gio"
	case n >= 1<<20:
		return frDec(float64(n)/(1<<20)) + " Mio"
	case n >= 1<<10:
		return fmt.Sprintf("%.0f Kio", float64(n)/(1<<10))
	}
	return fmt.Sprintf("%d o", n)
}

// frDec écrit un nombre à une décimale avec la virgule française.
func frDec(v float64) string { return strings.Replace(strconv.FormatFloat(v, 'f', 1, 64), ".", ",", 1) }
