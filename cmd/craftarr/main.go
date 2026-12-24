// Craftarr v2 : un seul binaire (API + interface embarquée).
//
//	craftarr serve                      démarre le serveur (commande par défaut)
//	craftarr migrate                    applique les migrations puis s'arrête
//	craftarr reset-password <compte>    génère un nouveau mot de passe et ferme les sessions du compte
//	craftarr create-user <compte> [admin|user]  crée un compte avec un mot de passe généré
//	craftarr healthcheck                sonde locale (pour HEALTHCHECK Docker, sans wget ni curl dans l'image)
//	craftarr openapi                    écrit la spécification OpenAPI (génération du client TypeScript)
//	craftarr version
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	_ "time/tzdata" // fuseaux horaires embarqués : l'image finale n'en contient pas

	"github.com/craftarr/craftarr/v2/internal/api"
	"github.com/craftarr/craftarr/v2/internal/auth"
	"github.com/craftarr/craftarr/v2/internal/automation"
	"github.com/craftarr/craftarr/v2/internal/backup"
	"github.com/craftarr/craftarr/v2/internal/config"
	"github.com/craftarr/craftarr/v2/internal/content"
	"github.com/craftarr/craftarr/v2/internal/docker"
	"github.com/craftarr/craftarr/v2/internal/events"
	"github.com/craftarr/craftarr/v2/internal/hub"
	"github.com/craftarr/craftarr/v2/internal/i18n"
	"github.com/craftarr/craftarr/v2/internal/install"
	"github.com/craftarr/craftarr/v2/internal/notify"
	"github.com/craftarr/craftarr/v2/internal/players"
	"github.com/craftarr/craftarr/v2/internal/router"
	"github.com/craftarr/craftarr/v2/internal/selfupdate"
	"github.com/craftarr/craftarr/v2/internal/servers"
	"github.com/craftarr/craftarr/v2/internal/store"
	"github.com/craftarr/craftarr/v2/internal/tasks"
	"github.com/craftarr/craftarr/v2/internal/world"
	"github.com/craftarr/craftarr/v2/web"
)

func main() {
	cmd := "serve"
	if len(os.Args) > 1 {
		cmd = os.Args[1]
	}
	var err error
	switch cmd {
	case "serve":
		err = serve()
	case "migrate":
		err = migrate()
	case "reset-password":
		err = resetPassword(os.Args[2:])
	case "create-user":
		err = createUser(os.Args[2:])
	case "import-v1":
		err = importV1(os.Args[2:])
	case "healthcheck":
		err = healthcheck()
	case "openapi":
		// spécification OpenAPI 3.1 sur la sortie standard (sert à générer le client TypeScript)
		var b []byte
		b, err = json.MarshalIndent(api.New(&config.Config{}, nil, slog.Default(), nil).API.OpenAPI(), "", "  ")
		if err == nil {
			os.Stdout.Write(append(b, '\n'))
		}
	case "version", "--version", "-v":
		fmt.Println("craftarr", api.Version)
	case "help", "--help", "-h":
		fmt.Println("usage : craftarr [serve|migrate|reset-password <compte>|create-user <compte> [admin|user]|import-v1 <dossier v1> [--apply]|healthcheck|version]")
	default:
		err = fmt.Errorf("commande inconnue %q (voir craftarr help)", cmd)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "craftarr :", err)
		if errors.Is(err, os.ErrPermission) || strings.Contains(err.Error(), "readonly database") || strings.Contains(err.Error(), "unable to open database") {
			fmt.Fprintf(os.Stderr, "Le dossier de données doit appartenir au compte %d:%d (PUID et PGID du fichier .env) : relancez setup.sh, ou corrigez son propriétaire avec chown.\n", os.Getuid(), os.Getgid())
		}
		os.Exit(1)
	}
}

func newLogger(c *config.Config) *slog.Logger {
	var lvl slog.Level
	if err := lvl.UnmarshalText([]byte(c.LogLevel)); err != nil {
		lvl = slog.LevelInfo
	}
	opts := &slog.HandlerOptions{Level: lvl}
	if c.LogFormat == "json" {
		return slog.New(slog.NewJSONHandler(os.Stdout, opts))
	}
	return slog.New(slog.NewTextHandler(os.Stdout, opts))
}

func serve() error {
	t0 := time.Now()
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	log := newLogger(cfg)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	dk, err := docker.New(cfg.DockerHost)
	if err != nil {
		return err
	}
	cfg.SetHostData(dk.HostPath(ctx, cfg.DataDir))
	if cfg.NoWAL {
		log.Info("dossier de données sur un hôte Windows : journal SQLite classique (le WAL n'y est pas fiable)")
	}
	st, err := store.OpenWith(ctx, cfg.DBPath(), log, store.Options{NoWAL: cfg.NoWAL})
	if err != nil {
		return err
	}
	defer st.Close()

	// fichiers temporaires (envois reçus par formulaire…) sur le disque des données : /tmp est en mémoire
	tmp := filepath.Join(cfg.DataDir, "cache", "tmp")
	if err := os.MkdirAll(tmp, 0o700); err == nil {
		os.Setenv("TMPDIR", tmp)
	}

	h := hub.New()
	mgr, err := servers.New(servers.Options{
		DataDir: cfg.DataDir, HostDataDir: cfg.HostDataDir, Name: cfg.Name, Network: cfg.Network, ImagePin: cfg.ImagePin, TZ: cfg.TZ,
	}, st, dk, h, log)
	if err != nil {
		return err
	}
	i18n.SetLang(cfg.Lang)
	nt := notify.New(st, mgr.Key(), log)
	if u, err := url.Parse(cfg.DockerHost); err == nil && u.Hostname() != "" {
		nt.Blocked = append(nt.Blocked, u.Hostname())
	}
	go nt.Run(ctx)

	pool := content.NewPool()
	cas, err := content.NewCAS(filepath.Join(cfg.DataDir, "cache"), st, pool)
	if err != nil {
		return err
	}
	runner := tasks.New(ctx, st, h, log)
	inst := install.New(st, cas, pool, mgr, runner, mgr.Key(), cfg.CurseForgeKey, log)
	bk := backup.New(st, mgr, runner, mgr.Key(), cfg.ResticBin, cfg.DataDir, log)
	inst.BeforeApply = bk.BeforeUpdate
	mgr.Doctor = inst
	bk.Events = nt.Sink
	go bk.Schedule(ctx)
	go bk.ScheduleOffsite(ctx)
	go bk.CheckWeekly(ctx)
	wd := world.New(st, mgr, runner, bk, inst, cfg.DataDir, log)
	go wd.RunPregen(ctx)
	pl := players.New(st, mgr, log)
	pl.HeadDir = filepath.Join(cfg.DataDir, "cache", "heads")
	pl.Events = nt.Sink
	go pl.Run(ctx)
	loc := time.Local
	if cfg.TZ != "" {
		if l, err := time.LoadLocation(cfg.TZ); err == nil {
			loc = l
		} else {
			log.Warn("fuseau horaire inconnu, UTC utilisé pour les automatisations", "TZ", cfg.TZ)
		}
	}
	au := automation.New(st, mgr, bk, loc, log)
	au.Tasks = runner
	au.Events = nt.Sink
	go au.Run(ctx)
	// les événements vont aux notifications et aux automatisations « sur événement »
	sink := events.Fanout(nt.Sink, au.Sink)
	bk.Events, pl.Events = sink, sink
	mgr.StayAwake = wd.Pregenerating
	wd.OnPregen = func(id string) { h.Publish("fleet", id, hub.Encode(map[string]any{"t": "pregen", "id": id})) }
	mgr.Events = sink // avant mgr.Run : le superviseur l'utilise sous verrou
	// opérations coupées par le dernier arrêt : remises en ordre avant que le superviseur ne relance les serveurs
	inst.Recover(ctx)
	wd.Recover(ctx)
	go mgr.RunMetrics(ctx)
	go inst.AutoUpdate(ctx)
	go func() {
		if err := mgr.Run(ctx); err != nil {
			log.Error("superviseur des serveurs", "err", err)
		}
	}()

	if err := inst.LoadSources(ctx); err != nil {
		log.Warn("catalogues personnalisés", "err", err)
	}
	rt := router.New(st, dk, mgr, cfg.Name, cfg.Network, selfURL(cfg.Addr), mgr.Key(), log)
	go rt.Run(ctx)

	setupCode := ""
	if n, err := st.CountUsers(ctx); err == nil && n == 0 {
		setupCode = api.NewSetupCode()
	}
	srv := api.New(cfg, st, log, api.SPA(web.Dist()), api.Deps{SetupCode: setupCode, Previous: previousInstall(cfg, st, dk, mgr, nt, bk, stop), Servers: mgr, Versions: servers.NewVersions(), Hub: h, Install: inst, Tasks: runner, Backups: bk, Players: pl, Automations: au, Notify: nt, World: wd, Router: rt, Updater: selfupdate.New(api.Version, cfg.DataDir, dk, pool, log), Key: mgr.Key()})
	httpSrv := &http.Server{
		Addr:              cfg.Addr,
		Handler:           srv,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
		// pas de WriteTimeout global : WebSocket et téléchargements longs. Chaque handler borne lui-même.
	}

	if setupCode != "" {
		log.Info("aucun compte : ouvrez l'interface pour créer l'administrateur", "code de premier démarrage", setupCode)
	}
	go housekeeping(ctx, st, inst, mgr, sink, log)

	errc := make(chan error, 1)
	go func() { errc <- httpSrv.ListenAndServe() }()
	log.Info("Craftarr démarré", "version", api.Version, "adresse", cfg.Addr, "données", cfg.DataDir, "démarrage", time.Since(t0).Round(time.Millisecond))

	select {
	case err := <-errc:
		if !errors.Is(err, http.ErrServerClosed) {
			return err
		}
	case <-ctx.Done():
		log.Info("arrêt demandé")
	}
	st.TouchSessions(context.Background(), store.Now()) // le temps de jeu compte jusqu'à maintenant
	shCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return httpSrv.Shutdown(shCtx)
}

// housekeeping : chaque heure, sessions expirées, cache inutilisé et place sur le disque.
func housekeeping(ctx context.Context, st *store.Store, inst *install.Service, mgr *servers.Manager, sink events.Sink, log *slog.Logger) {
	t := time.NewTicker(time.Hour)
	defer t.Stop()
	alerted := false
	for {
		if total, free := mgr.Disk(); total > 0 {
			used := 1 - float64(free)/float64(total)
			switch {
			case used > 0.9 && !alerted:
				alerted = true
				msg := fmt.Sprintf("Le disque des données est plein à %.0f %% : il reste %.0f Go.", used*100, float64(free)/1e9)
				log.Warn("disque presque plein", "occupé", fmt.Sprintf("%.0f %%", used*100))
				sink(events.Event{Kind: events.DiskLow, Text: msg, At: store.Now(), Bad: true})
			case used < 0.85:
				alerted = false
			}
		}
		if n, size, err := inst.CleanCache(ctx); err != nil && ctx.Err() == nil {
			log.Warn("nettoyage du cache", "err", err)
		} else if n > 0 {
			log.Info("cache nettoyé", "fichiers", n, "octets", size)
		}
		if n, err := st.PurgeExpiredSessions(ctx, store.Now()); err != nil && ctx.Err() == nil {
			log.Warn("purge des sessions", "err", err)
		} else if n > 0 {
			log.Debug("sessions expirées purgées", "nombre", n)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func migrate() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	st, err := store.OpenWith(context.Background(), cfg.DBPath(), newLogger(cfg), store.Options{KeepJournal: true})
	if err != nil {
		return err
	}
	defer st.Close()
	v, err := st.Version(context.Background())
	if err != nil {
		return err
	}
	fmt.Println("schéma à jour, version", v)
	return nil
}

func resetPassword(args []string) error {
	if len(args) != 1 || strings.TrimSpace(args[0]) == "" {
		return errors.New("usage : craftarr reset-password <compte>")
	}
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	ctx := context.Background()
	st, err := store.OpenWith(ctx, cfg.DBPath(), nil, store.Options{KeepJournal: true})
	if err != nil {
		return err
	}
	defer st.Close()
	u, err := st.UserByName(ctx, args[0])
	if errors.Is(err, store.ErrNotFound) {
		return fmt.Errorf("compte %q introuvable", args[0])
	} else if err != nil {
		return err
	}
	pw := auth.RandomPassword()
	hash, err := auth.HashPassword(pw)
	if err != nil {
		return err
	}
	if err := st.SetPassword(ctx, u.ID, hash); err != nil {
		return err
	}
	if err := st.DeleteUserSessions(ctx, u.ID); err != nil {
		return err
	}
	st.Audit(ctx, store.AuditEntry{UserID: u.ID, Actor: "console", Action: "auth.password_reset", Target: u.Username})
	fmt.Printf("Nouveau mot de passe pour %s : %s\nToutes ses sessions ont été fermées.\n", u.Username, pw)
	return nil
}

func createUser(args []string) error {
	if len(args) < 1 || len(args) > 2 || strings.TrimSpace(args[0]) == "" {
		return errors.New("usage : craftarr create-user <compte> [admin|user]")
	}
	role := "user"
	if len(args) == 2 {
		role = args[1]
	}
	if role != "admin" && role != "user" {
		return errors.New("rôle : admin ou user")
	}
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	ctx := context.Background()
	st, err := store.OpenWith(ctx, cfg.DBPath(), nil, store.Options{KeepJournal: true})
	if err != nil {
		return err
	}
	defer st.Close()
	pw := auth.RandomPassword()
	hash, err := auth.HashPassword(pw)
	if err != nil {
		return err
	}
	u := &store.User{Username: strings.TrimSpace(args[0]), PasswordHash: hash, Role: role}
	if err := st.CreateUser(ctx, u); errors.Is(err, store.ErrConflict) {
		return fmt.Errorf("le compte %q existe déjà", u.Username)
	} else if err != nil {
		return err
	}
	st.Audit(ctx, store.AuditEntry{UserID: u.ID, Actor: "console", Action: "user.create", Target: u.Username})
	fmt.Printf("Compte %s (%s) créé. Mot de passe : %s\n", u.Username, role, pw)
	return nil
}

func healthcheck() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	addr := cfg.Addr
	if strings.HasPrefix(addr, ":") {
		addr = "127.0.0.1" + addr
	}
	cl := &http.Client{Timeout: 3 * time.Second}
	resp, err := cl.Get("http://" + addr + "/api/healthz")
	if err != nil {
		return err
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("statut %d", resp.StatusCode)
	}
	return nil
}

// selfURL : adresse de Craftarr sur le réseau Docker (le nom d'un conteneur y désigne son adresse).
func selfURL(addr string) string {
	h, _ := os.Hostname()
	_, port, err := net.SplitHostPort(addr)
	if err != nil || port == "" {
		port = "8080"
	}
	return "http://" + net.JoinHostPort(h, port)
}
