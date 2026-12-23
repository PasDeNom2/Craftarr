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

	"github.com/craftarr/craftarr/v2/internal/backup"
	"github.com/craftarr/craftarr/v2/internal/config"
	"github.com/craftarr/craftarr/v2/internal/importv1"
	"github.com/craftarr/craftarr/v2/internal/notify"
	"github.com/craftarr/craftarr/v2/internal/secret"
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
	st, err := store.OpenWith(ctx, cfg.DBPath(), nil, store.Options{NoWAL: cfg.NoWAL})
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
