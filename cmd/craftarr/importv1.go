package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/craftarr/craftarr/v2/internal/api"
	"github.com/craftarr/craftarr/v2/internal/backup"
	"github.com/craftarr/craftarr/v2/internal/config"
	"github.com/craftarr/craftarr/v2/internal/docker"
	"github.com/craftarr/craftarr/v2/internal/importv1"
	"github.com/craftarr/craftarr/v2/internal/notify"
	"github.com/craftarr/craftarr/v2/internal/secret"
	"github.com/craftarr/craftarr/v2/internal/servers"
	"github.com/craftarr/craftarr/v2/internal/store"
)

const importUsage = `usage : craftarr import-v1 <dossier de données v1> [--apply]

Sans --apply, rien n'est écrit : le rapport décrit ce qui serait importé.
Arrêtez Craftarr v1 (ses conteneurs Minecraft utilisent les mêmes ports) et Craftarr v2 pendant l'import,
puis redémarrez la v2. La v1 n'est jamais modifiée. La clé de chiffrement de la v1 est lue dans
secrets.json, ou dans CRAFTARR_V1_ENCRYPTION_KEY.`

func importV1(args []string) error {
	var from string
	apply := false
	for _, a := range args {
		switch {
		case a == "--apply":
			apply = true
		case a == "-h" || a == "--help":
			fmt.Println(importUsage)
			return nil
		case strings.HasPrefix(a, "-"):
			return fmt.Errorf("option inconnue %q\n%s", a, importUsage)
		case from == "":
			from = a
		default:
			return errors.New(importUsage)
		}
	}
	if from == "" {
		return errors.New(importUsage)
	}
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	st, err := store.OpenWith(ctx, cfg.DBPath(), nil, store.Options{KeepJournal: true})
	if err != nil {
		return err
	}
	defer st.Close()
	if err := st.Migrate(ctx, nil); err != nil {
		return err
	}
	key, err := secret.LoadKey(filepath.Join(cfg.DataDir, "secret.key"))
	if err != nil {
		return err
	}
	nt := notify.New(st, key, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if u, err := url.Parse(cfg.DockerHost); err == nil && u.Hostname() != "" {
		nt.Blocked = append(nt.Blocked, u.Hostname())
	}
	if apply {
		fmt.Println("Import de", from, "→", cfg.DataDir)
	} else {
		fmt.Println("Import à blanc de", from, "(rien n'est écrit ; ajoutez --apply pour importer)")
	}
	rep, err := importv1.Run(ctx, st, importv1.Options{
		From: from, DataDir: cfg.DataDir, Key: key, V1Key: os.Getenv("CRAFTARR_V1_ENCRYPTION_KEY"),
		Apply: apply, Hooks: nt, Backups: backup.New(st, nil, nil, key, cfg.ResticBin, cfg.DataDir, slog.New(slog.NewTextHandler(io.Discard, nil))),
		Out: os.Stdout,
	})
	if rep != nil {
		printReport(rep, apply)
	}
	if err != nil {
		return err
	}
	if apply {
		st.Audit(ctx, store.AuditEntry{Actor: "console", Action: "v1.import",
			Detail: map[string]int{"comptes": rep.Users, "serveurs": rep.Servers, "joueurs": rep.Players}})
		fmt.Println("\nTerminé. Redémarrez Craftarr v2 pour qu'il prenne en compte les serveurs importés.")
	}
	return nil
}

// previousInstall : reprise de l'ancienne version depuis l'écran d'accueil, quand son dossier est monté sur V1Dir.
func previousInstall(cfg *config.Config, st *store.Store, dk *docker.Client, mgr *servers.Manager, nt *notify.Service, bk *backup.Service, restart func()) *api.PreviousInstall {
	found := func() bool {
		fi, err := os.Stat(filepath.Join(cfg.V1Dir, "craftarr.db"))
		if err != nil || !fi.Mode().IsRegular() {
			return false
		}
		own, err := os.Stat(cfg.DBPath()) // le même dossier monté deux fois n'est pas une ancienne installation
		return err != nil || !os.SameFile(fi, own)
	}
	// serveurs Minecraft de l'ancienne version encore en marche : leurs mondes changeraient pendant la copie
	running := func(ctx context.Context) ([]docker.ContainerSummary, error) {
		list, err := dk.ListContainers(ctx, "craftarr.server-id")
		var out []docker.ContainerSummary
		for _, c := range list {
			id := filepath.Base(c.Labels["craftarr.server-id"])
			if _, err := os.Stat(filepath.Join(cfg.V1Dir, "servers", id)); err == nil && c.State != "exited" && c.State != "created" {
				out = append(out, c)
			}
		}
		return out, err
	}
	return &api.PreviousInstall{
		Found: found,
		Check: func(ctx context.Context) error {
			if e := mgr.DockerError(); e != "" {
				return errors.New(e)
			}
			return nil
		},
		Import: func(ctx context.Context, line func(string)) ([]string, error) {
			opt := importv1.Options{From: cfg.V1Dir, DataDir: cfg.DataDir, Key: mgr.Key(), V1Key: os.Getenv("CRAFTARR_V1_ENCRYPTION_KEY"), Hooks: nt, Backups: bk}
			line("Lecture de l'ancienne installation")
			dry, err := importv1.Run(ctx, st, opt) // à blanc : rien n'est écrit si quelque chose ne va pas
			if err != nil {
				return nil, err
			}
			if total, free := mgr.Disk(); total > 0 && free < dry.Bytes+dry.BackupBytes+(1<<30) {
				return nil, fmt.Errorf("place insuffisante sur le disque : %s à copier, %s libres", humanBytes(dry.Bytes+dry.BackupBytes), humanBytes(free))
			}
			up, err := running(ctx)
			if err != nil {
				return nil, err
			}
			for _, c := range up {
				line("Arrêt de " + strings.TrimPrefix(strings.Join(c.Names, ""), "/"))
				if err := dk.StopContainer(ctx, c.ID, 2*time.Minute); err != nil {
					return nil, fmt.Errorf("arrêt des serveurs de l'ancienne version : %w", err)
				}
			}
			opt.Apply, opt.Out = true, lineWriter(line)
			rep, err := importv1.Run(ctx, st, opt)
			if err != nil {
				if rep != nil {
					return rep.Notes, err
				}
				return nil, err
			}
			st.Audit(ctx, store.AuditEntry{Actor: "craftarr", Action: "v1.import",
				Detail: map[string]int{"comptes": rep.Users, "serveurs": rep.Servers, "joueurs": rep.Players}})
			return rep.Notes, nil
		},
		Restart: func() { // le temps que l'interface lise le résultat
			time.Sleep(5 * time.Second)
			restart()
		},
	}
}

// lineWriter transmet chaque ligne écrite.
type lineWriter func(string)

func (w lineWriter) Write(b []byte) (int, error) {
	if l := strings.Trim(string(b), " ·\n"); l != "" {
		w(l)
	}
	return len(b), nil
}

func printReport(r *importv1.Report, apply bool) {
	verb := "à importer"
	if apply {
		verb = "importés"
	}
	fmt.Printf("\nÉléments %s :\n", verb)
	line := func(n int, what string) {
		if n > 0 {
			fmt.Printf("  %5d  %s\n", n, what)
		}
	}
	line(r.Users, "comptes (mot de passe v1 conservé, converti à la première connexion)")
	line(r.Servers, fmt.Sprintf("serveurs (%d fichiers, %s)", r.Files, humanBytes(r.Bytes)))
	line(r.Grants, "droits par serveur")
	line(r.Keys, "clés d'API (toujours valables)")
	line(r.TwoFactor, "comptes avec leur double authentification (codes de secours compris)")
	line(r.Profiles, "profils d'installation rangés")
	line(r.Pregen, "prégénérations actives (Chunky)")
	line(r.Backups, fmt.Sprintf("sauvegardes ZIP converties en instantanés (%s)", humanBytes(r.BackupBytes)))
	line(r.Players, "joueurs")
	line(r.Automations, "automatisations")
	line(r.Webhooks, "webhook de notification")
	line(r.Sources, "catalogue personnalisé")
	line(r.Metrics, "mesure horaire")
	line(r.Audit, "entrées du journal d'activité")
	if r.CurseForgeKey {
		fmt.Println("      ✓  clé CurseForge")
	}
	if r.Offsite {
		fmt.Println("      ✓  dépôt de sauvegarde hors site")
	}
	if r.Skipped > 0 {
		fmt.Printf("  %5d  éléments déjà importés lors d'un passage précédent (ignorés)\n", r.Skipped)
	}
	if len(r.Notes) > 0 {
		fmt.Println("\nÀ savoir :")
		for _, n := range r.Notes {
			fmt.Println("  -", n)
		}
	}
}

func humanBytes(n int64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.1f Gio", float64(n)/(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%.1f Mio", float64(n)/(1<<20))
	default:
		return fmt.Sprintf("%d Kio", n>>10)
	}
}
