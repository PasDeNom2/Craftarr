package backup

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/craftarr/craftarr/v2/internal/events"
	"github.com/craftarr/craftarr/v2/internal/store"
	"github.com/craftarr/craftarr/v2/internal/tasks"
)

// Sauvegarde hors site : les instantanés du dépôt local sont recopiés (restic copy) vers un second dépôt
// restic, distant. Seules les données absentes du dépôt distant sont envoyées. Un instantané peut être
// rapatrié dans le dépôt local, puis restauré comme une sauvegarde ordinaire.

var (
	ErrNoOffsite  = errors.New("aucun dépôt hors site n'est configuré")
	ErrBadOffsite = errors.New("configuration hors site invalide")
)

// OffsiteConfig : réglages du dépôt distant, chiffrés en base (le mot de passe et les variables peuvent
// contenir des identifiants).
type OffsiteConfig struct {
	Enabled     bool              `json:"enabled"`
	Repository  string            `json:"repository"`
	Password    string            `json:"password"`
	Env         map[string]string `json:"env"`
	EveryHours  int               `json:"everyHours"`
	KeepDaily   int               `json:"keepDaily"`
	KeepWeekly  int               `json:"keepWeekly"`
	KeepMonthly int               `json:"keepMonthly"`
}

// DefaultOffsite : valeurs proposées pour une première configuration.
var DefaultOffsite = OffsiteConfig{EveryHours: 24, KeepDaily: 7, KeepWeekly: 4, KeepMonthly: 6}

const offsiteOwner, offsiteName = "instance", "offsite"

// Backends acceptés. SFTP demande un client ssh, absent de l'image : refusé avec une explication.
var repoPrefixes = []string{"s3:", "b2:", "azure:", "gs:", "rest:", "swift:"}

var envKey = regexp.MustCompile(`^[A-Z][A-Z0-9_]{1,63}$`)

// variables que la configuration ne peut pas fixer : elles détourneraient restic ou le processus
func blockedEnv(k string) bool {
	return strings.HasPrefix(k, "RESTIC_") && k != "RESTIC_REST_USERNAME" && k != "RESTIC_REST_PASSWORD" ||
		strings.HasPrefix(k, "LD_") || strings.HasPrefix(k, "GO") ||
		slices.Contains([]string{"PATH", "HOME", "TMPDIR", "SSL_CERT_FILE", "SSL_CERT_DIR", "HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY"}, k)
}

// ValidateOffsite vérifie une configuration avant de l'enregistrer.
func ValidateOffsite(c *OffsiteConfig) error {
	c.Repository = strings.TrimSpace(c.Repository)
	switch {
	case c.Repository == "":
		return fmt.Errorf("%w : dépôt manquant", ErrBadOffsite)
	case strings.ContainsAny(c.Repository, "\r\n\x00"):
		return fmt.Errorf("%w : dépôt sur une seule ligne", ErrBadOffsite)
	case strings.HasPrefix(c.Repository, "sftp:"):
		return fmt.Errorf("%w : SFTP n'est pas disponible (pas de client ssh dans l'image) ; utilisez un serveur REST de restic, S3 ou un dossier monté", ErrBadOffsite)
	case strings.HasPrefix(c.Repository, "rclone:"):
		return fmt.Errorf("%w : rclone n'est pas disponible dans l'image", ErrBadOffsite)
	}
	if !strings.HasPrefix(c.Repository, "/") && !slices.ContainsFunc(repoPrefixes, func(p string) bool { return strings.HasPrefix(c.Repository, p) }) {
		return fmt.Errorf("%w : le dépôt doit commencer par s3:, b2:, azure:, gs:, rest:, swift: ou être un chemin absolu (dossier monté)", ErrBadOffsite)
	}
	if len(c.Password) < 8 || len(c.Password) > 256 {
		return fmt.Errorf("%w : mot de passe du dépôt de 8 à 256 caractères", ErrBadOffsite)
	}
	for k, v := range c.Env {
		if !envKey.MatchString(k) || blockedEnv(k) {
			return fmt.Errorf("%w : variable %q refusée", ErrBadOffsite, k)
		}
		if strings.ContainsAny(v, "\x00\r\n") || len(v) > 4096 {
			return fmt.Errorf("%w : valeur de %s invalide", ErrBadOffsite, k)
		}
	}
	if len(c.Env) > 20 {
		return fmt.Errorf("%w : 20 variables au plus", ErrBadOffsite)
	}
	if c.EveryHours < 0 || c.EveryHours > 720 || c.KeepDaily < 0 || c.KeepWeekly < 0 || c.KeepMonthly < 0 ||
		c.KeepDaily > 1000 || c.KeepWeekly > 1000 || c.KeepMonthly > 1000 {
		return fmt.Errorf("%w : fréquence ou rétention hors limites", ErrBadOffsite)
	}
	return nil
}

// ParseEnv lit des lignes « CLE=valeur » (lignes vides et commentaires ignorés).
func ParseEnv(text string) (map[string]string, error) {
	out := map[string]string{}
	for _, l := range strings.Split(text, "\n") {
		l = strings.TrimSpace(strings.TrimSuffix(l, "\r"))
		if l == "" || strings.HasPrefix(l, "#") {
			continue
		}
		k, v, ok := strings.Cut(l, "=")
		if !ok {
			return nil, fmt.Errorf("%w : ligne sans « = » (%s)", ErrBadOffsite, strings.TrimSpace(k))
		}
		out[strings.TrimSpace(k)] = strings.TrimSpace(v)
	}
	return out, nil
}

// Offsite : configuration enregistrée (ok = false si aucune).
func (s *Service) Offsite(ctx context.Context) (OffsiteConfig, bool, error) {
	n, ct, err := s.st.Secret(ctx, offsiteOwner, offsiteName)
	if errors.Is(err, store.ErrNotFound) {
		return DefaultOffsite, false, nil
	} else if err != nil {
		return DefaultOffsite, false, nil
	}
	plain, err := s.box.Open(offsiteOwner, offsiteName, n, ct)
	if err != nil {
		return DefaultOffsite, false, err
	}
	c := DefaultOffsite
	if err := json.Unmarshal(plain, &c); err != nil {
		return DefaultOffsite, false, err
	}
	return c, true, nil
}

func (s *Service) SetOffsite(ctx context.Context, c OffsiteConfig) error {
	if err := ValidateOffsite(&c); err != nil {
		return err
	}
	b, _ := json.Marshal(c)
	n, ct := s.box.Seal(offsiteOwner, offsiteName, b)
	return s.st.PutSecret(ctx, offsiteOwner, offsiteName, n, ct)
}

func (s *Service) ClearOffsite(ctx context.Context) error {
	return s.st.DeleteSecret(ctx, offsiteOwner, offsiteName)
}

// remoteEnv : environnement d'une commande sur le dépôt distant ; le dépôt local en est la source
// (RESTIC_FROM_*) pour « copy » et « init --from-repo ». reverse : le dépôt local devient la destination.
func (s *Service) remoteEnv(c OffsiteConfig, reverse bool) []string {
	localRepo, localPw := s.repo, s.pw
	env := []string{}
	for _, e := range s.env {
		if !strings.HasPrefix(e, "RESTIC_REPOSITORY=") && !strings.HasPrefix(e, "RESTIC_PASSWORD=") {
			env = append(env, e)
		}
	}
	for k, v := range c.Env {
		env = append(env, k+"="+v)
	}
	dst, dstPw, src, srcPw := c.Repository, c.Password, localRepo, localPw
	if reverse {
		dst, dstPw, src, srcPw = localRepo, localPw, c.Repository, c.Password
	}
	return append(env, "RESTIC_REPOSITORY="+dst, "RESTIC_PASSWORD="+dstPw, "RESTIC_FROM_REPOSITORY="+src, "RESTIC_FROM_PASSWORD="+srcPw)
}

// redact retire des messages de restic tout ce qui pourrait révéler un identifiant.
var userinfo = regexp.MustCompile(`([a-z0-9+.-]+://)[^/\s@]+@`)

func redact(c OffsiteConfig, msg string) string {
	msg = userinfo.ReplaceAllString(msg, "$1***@")
	secrets := []string{c.Password}
	for _, v := range c.Env {
		secrets = append(secrets, v)
	}
	for _, v := range secrets {
		if len(v) >= 4 {
			msg = strings.ReplaceAll(msg, v, "***")
		}
	}
	return msg
}

func (s *Service) remote(ctx context.Context, c OffsiteConfig, reverse bool, out func([]byte), args ...string) error {
	err := s.resticEnv(ctx, s.remoteEnv(c, reverse), out, args...)
	if err != nil && ctx.Err() == nil {
		return errors.New(redact(c, err.Error()))
	}
	return err
}

var noRepo = regexp.MustCompile(`(?i)(does not exist|unable to open config file|Is there a repository at the following location|repository not found|no such file or directory)`)

// TestOffsite vérifie l'accès au dépôt distant et le crée s'il n'existe pas encore (avec les paramètres
// de découpage du dépôt local : la déduplication entre les deux dépôts en dépend).
func (s *Service) TestOffsite(ctx context.Context, c OffsiteConfig) (created bool, err error) {
	if err := ValidateOffsite(&c); err != nil {
		return false, err
	}
	if err := s.ensure(ctx); err != nil {
		return false, err
	}
	s.offMu.Lock()
	defer s.offMu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	err = s.remote(ctx, c, false, nil, "cat", "config")
	if err == nil {
		return false, nil
	}
	if !noRepo.MatchString(err.Error()) {
		return false, err
	}
	if err := s.remote(ctx, c, false, nil, "init", "--copy-chunker-params"); err != nil {
		return false, err
	}
	return true, nil
}

// RemoteSnapshot : instantané du dépôt distant.
type RemoteSnapshot struct {
	ID       string   `json:"id"`
	Short    string   `json:"short"`
	Time     int64    `json:"time"`
	Original string   `json:"-"`
	Paths    []string `json:"-"`
	Trigger  string   `json:"trigger"`
}

type resticSnap struct {
	ID       string    `json:"id"`
	ShortID  string    `json:"short_id"`
	Time     time.Time `json:"time"`
	Original string    `json:"original"`
	Paths    []string  `json:"paths"`
	Tags     []string  `json:"tags"`
}

func toRemote(sn resticSnap) RemoteSnapshot {
	r := RemoteSnapshot{ID: sn.ID, Short: sn.ShortID, Time: sn.Time.UnixMilli(), Original: sn.Original, Paths: sn.Paths}
	for _, t := range sn.Tags {
		if v, ok := strings.CutPrefix(t, "trigger:"); ok {
			r.Trigger = strings.ReplaceAll(v, "-", " ")
		}
	}
	return r
}

func listSnaps(buf []byte) ([]resticSnap, error) {
	var snaps []resticSnap
	if len(bytes.TrimSpace(buf)) == 0 {
		return nil, nil
	}
	err := json.Unmarshal(buf, &snaps)
	return snaps, err
}

// OffsiteSnapshots : instantanés d'un serveur dans le dépôt distant, du plus récent au plus ancien.
func (s *Service) OffsiteSnapshots(ctx context.Context, srvID string) ([]RemoteSnapshot, error) {
	c, ok, err := s.Offsite(ctx)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, ErrNoOffsite
	}
	var buf bytes.Buffer
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	if err := s.remote(ctx, c, false, func(l []byte) { buf.Write(l) }, "snapshots", "--json", "--no-lock", "--tag", tag(srvID)); err != nil {
		return nil, err
	}
	snaps, err := listSnaps(buf.Bytes())
	if err != nil {
		return nil, err
	}
	out := make([]RemoteSnapshot, 0, len(snaps))
	for _, sn := range snaps {
		out = append(out, toRemote(sn))
	}
	slices.SortFunc(out, func(a, b RemoteSnapshot) int { return int(b.Time - a.Time) })
	return out, nil
}

// SendOffsite recopie les instantanés du serveur vers le dépôt distant, puis y applique la rétention.
func (s *Service) SendOffsite(srvID, by string) (tasks.Info, error) {
	if !s.Available() {
		return tasks.Info{}, ErrNoRestic
	}
	c, ok, err := s.Offsite(context.Background())
	if err != nil {
		return tasks.Info{}, err
	}
	if !ok {
		return tasks.Info{}, ErrNoOffsite
	}
	return s.run.Submit(srvID, "offsite.send", "Envoi hors site", by, func(ctx context.Context, t *tasks.T) error {
		n, err := s.sendOffsite(ctx, t, c, srvID)
		if err != nil {
			s.emitOffsite(srvID, err)
			return err
		}
		t.SetResult(map[string]int{"copied": n})
		return nil
	})
}

func (s *Service) sendOffsite(ctx context.Context, t *tasks.T, c OffsiteConfig, srvID string) (copied int, err error) {
	t.Phase("En attente du dépôt hors site")
	s.offMu.Lock()
	defer s.offMu.Unlock()
	if err := s.ensure(ctx); err != nil {
		return 0, err
	}
	run, err := s.st.StartOffsiteRun(ctx, srvID, "send")
	if err != nil {
		return 0, err
	}
	defer func() { s.st.FinishOffsiteRun(context.WithoutCancel(ctx), run, copied, err) }()
	t.Phase("Copie des instantanés")
	err = s.remote(ctx, c, false, func(l []byte) {
		if bytes.Contains(l, []byte("copy started")) {
			copied++
		}
	}, "copy", "--tag", tag(srvID))
	if err != nil {
		return copied, err
	}
	t.Phase("Rétention hors site")
	args := []string{"forget", "--prune", "--tag", tag(srvID), "--keep-last", "1"}
	for _, k := range []struct {
		flag string
		n    int
	}{{"--keep-daily", c.KeepDaily}, {"--keep-weekly", c.KeepWeekly}, {"--keep-monthly", c.KeepMonthly}} {
		if k.n > 0 {
			args = append(args, k.flag, fmt.Sprint(k.n))
		}
	}
	return copied, s.remote(ctx, c, false, nil, args...)
}

// FetchOffsite rapatrie un instantané du dépôt distant dans le dépôt local : il apparaît ensuite parmi les
// sauvegardes du serveur, et se restaure comme les autres.
func (s *Service) FetchOffsite(srvID, snapID, by string) (tasks.Info, error) {
	if !s.Available() {
		return tasks.Info{}, ErrNoRestic
	}
	c, ok, err := s.Offsite(context.Background())
	if err != nil {
		return tasks.Info{}, err
	}
	if !ok {
		return tasks.Info{}, ErrNoOffsite
	}
	return s.run.Submit(srvID, "offsite.fetch", "Rapatriement d'une sauvegarde hors site", by, func(ctx context.Context, t *tasks.T) (err error) {
		t.Phase("En attente du dépôt hors site")
		s.offMu.Lock()
		defer s.offMu.Unlock()
		if err := s.ensure(ctx); err != nil {
			return err
		}
		run, err := s.st.StartOffsiteRun(ctx, srvID, "fetch")
		if err != nil {
			return err
		}
		defer func() { s.st.FinishOffsiteRun(context.WithoutCancel(ctx), run, 1, err) }()
		// l'instantané doit appartenir à ce serveur
		var buf bytes.Buffer
		if err := s.remote(ctx, c, false, func(l []byte) { buf.Write(l) }, "snapshots", "--json", "--no-lock", "--tag", tag(srvID)); err != nil {
			return err
		}
		snaps, err := listSnaps(buf.Bytes())
		if err != nil {
			return err
		}
		i := slices.IndexFunc(snaps, func(sn resticSnap) bool { return sn.ID == snapID })
		if i < 0 {
			return ErrNotFound
		}
		rs := snaps[i]
		t.Phase("Copie dans le dépôt local")
		if err := s.remote(ctx, c, true, nil, "copy", rs.ID); err != nil {
			return err
		}
		// retrouver l'instantané local correspondant (déjà présent, ou nouvelle copie)
		buf.Reset()
		if err := s.restic(ctx, func(l []byte) { buf.Write(l) }, "snapshots", "--json", "--tag", tag(srvID)); err != nil {
			return err
		}
		local, err := listSnaps(buf.Bytes())
		if err != nil {
			return err
		}
		var found *resticSnap
		for _, l := range local {
			if l.ID == rs.Original || l.Original == rs.ID || (rs.Original != "" && l.Original == rs.Original) {
				found = &l
				break
			}
		}
		if found == nil {
			return errors.New("instantané introuvable dans le dépôt local après la copie")
		}
		known, err := s.st.Backups(ctx, srvID)
		if err != nil {
			return err
		}
		for _, b := range known {
			if b.SnapshotID == found.ID {
				t.SetResult(map[string]string{"backup": b.ID, "already": "true"})
				return nil
			}
		}
		root := ""
		if len(found.Paths) > 0 && found.Paths[0] != s.mgr.ServerDir(srvID) {
			root = found.Paths[0]
		}
		trigger := Fetched
		if toRemote(*found).Trigger == "reprise v1" {
			trigger = ImportedV1 // restauration partielle, comme l'original
		}
		b := &store.Backup{ID: store.NewID(), ServerID: srvID, SnapshotID: found.ID, Trigger: trigger, CreatedBy: by,
			Note: "rapatriée du dépôt hors site", CreatedAt: found.Time.UnixMilli(), Root: root}
		if err := s.st.InsertBackup(ctx, b); err != nil {
			return err
		}
		t.SetResult(map[string]string{"backup": b.ID})
		return nil
	})
}

// ScheduleOffsite envoie hors site, à la fréquence choisie, les serveurs qui ont une sauvegarde locale plus
// récente que leur dernier envoi réussi.
func (s *Service) ScheduleOffsite(ctx context.Context) {
	if !s.Available() {
		return
	}
	s.st.AbortOffsiteRuns(ctx)
	tick := time.NewTicker(time.Minute)
	defer tick.Stop()
	tried := map[string]time.Time{}
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		c, ok, err := s.Offsite(ctx)
		if err != nil || !ok || !c.Enabled || c.EveryHours == 0 {
			continue
		}
		list, err := s.st.ListServers(ctx)
		if err != nil {
			continue
		}
		active := map[string]bool{}
		for _, a := range s.run.Active() {
			active[a.ServerID] = true
		}
		for _, sv := range list {
			last, _ := s.st.LastBackupAt(ctx, sv.ID)
			sent, _ := s.st.LastOffsiteSuccess(ctx, sv.ID)
			if last == 0 || last <= sent || time.Since(time.UnixMilli(sent)) < time.Duration(c.EveryHours)*time.Hour {
				continue
			}
			if active[sv.ID] || time.Since(tried[sv.ID]) < time.Hour {
				continue
			}
			tried[sv.ID] = time.Now()
			if _, err := s.SendOffsite(sv.ID, ""); err != nil {
				s.log.Warn("envoi hors site planifié", "serveur", sv.ID, "err", err)
			}
		}
	}
}

func (s *Service) emitOffsite(srvID string, err error) {
	if s.Events == nil || errors.Is(err, context.Canceled) {
		return
	}
	name := srvID
	if sv, e := s.st.ServerByID(context.Background(), srvID); e == nil {
		name = sv.Name
	}
	s.Events(events.Event{Kind: events.BackupFailed, Bad: true, Server: srvID, ServerName: name, At: time.Now().UnixMilli(),
		Text: fmt.Sprintf("Envoi hors site de %s en échec : %v", name, err)})
}
