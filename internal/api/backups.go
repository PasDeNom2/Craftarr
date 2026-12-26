package api

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/craftarr/craftarr/v2/internal/auth"
	"github.com/craftarr/craftarr/v2/internal/backup"
	"github.com/craftarr/craftarr/v2/internal/store"
)

const tagBackups = "Sauvegardes"

type BackupDTO struct {
	ID         string `json:"id"`
	Snapshot   string `json:"snapshot" doc:"Identifiant court de l'instantané restic"`
	Trigger    string `json:"trigger"`
	Note       string `json:"note"`
	Files      int64  `json:"files"`
	BytesAdded int64  `json:"bytesAdded" doc:"Données nouvelles stockées (après déduplication et compression)"`
	BytesTotal int64  `json:"bytesTotal" doc:"Taille logique du dossier sauvegardé"`
	DurationMS int64  `json:"durationMs"`
	PauseMS    int64  `json:"pauseMs" doc:"Durée de la pause des écritures du monde (0 si le serveur était arrêté)"`
	CreatedAt  int64  `json:"createdAt"`
	Pinned     bool   `json:"pinned" doc:"Jamais supprimée par la politique de conservation"`
}

type PolicyDTO struct {
	EveryHours   int  `json:"everyHours" minimum:"0" maximum:"720" doc:"0 = pas de sauvegarde planifiée"`
	KeepLast     int  `json:"keepLast" minimum:"1" maximum:"1000"`
	KeepDaily    int  `json:"keepDaily" minimum:"0" maximum:"1000"`
	KeepWeekly   int  `json:"keepWeekly" minimum:"0" maximum:"1000"`
	KeepMonthly  int  `json:"keepMonthly" minimum:"0" maximum:"1000"`
	BeforeUpdate bool `json:"beforeUpdate" doc:"Sauvegarder avant chaque mise à jour du modpack"`
}

type BackupPath struct {
	ServerID
	Backup string `path:"backup" minLength:"32" maxLength:"32" pattern:"^[0-9a-f]+$"`
}

func backupDTO(b store.Backup) BackupDTO {
	short := b.SnapshotID
	if len(short) > 8 {
		short = short[:8]
	}
	return BackupDTO{ID: b.ID, Snapshot: short, Trigger: b.Trigger, Note: b.Note, Files: b.Files, BytesAdded: b.BytesAdded,
		BytesTotal: b.BytesTotal, DurationMS: b.DurationMS, PauseMS: b.PauseMS, CreatedAt: b.CreatedAt, Pinned: b.Pinned}
}

func backupErr(err error) error {
	switch {
	case errors.Is(err, backup.ErrNoRestic):
		return huma.Error503ServiceUnavailable(err.Error())
	case errors.Is(err, backup.ErrPinned):
		return huma.Error409Conflict(err.Error())
	case errors.Is(err, backup.ErrNotFound):
		return huma.Error404NotFound(err.Error())
	}
	return actionErr(err)
}

func (s *Server) backupAccess(ctx context.Context, id string, need auth.Perm) (*store.Server, error) {
	if s.backups == nil || s.tasks == nil {
		return nil, huma.Error503ServiceUnavailable("Sauvegardes indisponibles.")
	}
	return s.access(ctx, id, need)
}

func (s *Server) registerBackups() {
	huma.Register(s.API, huma.Operation{
		OperationID: "listBackups", Method: http.MethodGet, Path: "/api/servers/{id}/backups", Tags: []string{tagBackups},
		Summary: "Sauvegardes d'un serveur, politique et taille du dépôt",
	}, func(ctx context.Context, in *ServerID) (*struct {
		Body struct {
			Available bool        `json:"available" doc:"restic est présent"`
			Backups   []BackupDTO `json:"backups"`
			Policy    PolicyDTO   `json:"policy"`
			Stored    int64       `json:"stored" doc:"Taille réelle du dépôt (tous serveurs)"`
			NextAt    int64       `json:"nextAt,omitempty" doc:"Prochaine sauvegarde planifiée (si le serveur tourne)"`
		}
	}, error) {
		sv, err := s.backupAccess(ctx, in.ID, auth.PermView)
		if err != nil {
			return nil, err
		}
		list, err := s.store.Backups(ctx, sv.ID)
		if err != nil {
			return nil, err
		}
		p, err := s.store.Policy(ctx, sv.ID)
		if err != nil {
			return nil, err
		}
		out := &struct {
			Body struct {
				Available bool        `json:"available" doc:"restic est présent"`
				Backups   []BackupDTO `json:"backups"`
				Policy    PolicyDTO   `json:"policy"`
				Stored    int64       `json:"stored" doc:"Taille réelle du dépôt (tous serveurs)"`
				NextAt    int64       `json:"nextAt,omitempty" doc:"Prochaine sauvegarde planifiée (si le serveur tourne)"`
			}
		}{}
		out.Body.Available = s.backups.Available()
		out.Body.Backups = make([]BackupDTO, 0, len(list))
		for _, b := range list {
			out.Body.Backups = append(out.Body.Backups, backupDTO(b))
		}
		out.Body.Policy = PolicyDTO(p)
		out.Body.Stored, _ = s.backups.Stats(ctx)
		if p.EveryHours > 0 {
			last := int64(0)
			if len(list) > 0 {
				last = list[0].CreatedAt
			}
			next := last + int64(time.Duration(p.EveryHours)*time.Hour/time.Millisecond)
			out.Body.NextAt = max(next, store.Now())
		}
		return out, nil
	})

	huma.Register(s.API, huma.Operation{
		OperationID: "createBackup", Method: http.MethodPost, Path: "/api/servers/{id}/backups", Tags: []string{tagBackups},
		Summary: "Sauvegarder maintenant", DefaultStatus: http.StatusAccepted,
	}, func(ctx context.Context, in *struct {
		ServerID
		Body struct {
			Note string `json:"note,omitempty" maxLength:"200"`
		}
	}) (*taskOutput, error) {
		sv, err := s.backupAccess(ctx, in.ID, auth.PermBackup)
		if err != nil {
			return nil, err
		}
		ti, err := s.backups.Submit(sv.ID, backup.Manual, in.Body.Note, principal(ctx).User.ID)
		if err != nil {
			return nil, backupErr(err)
		}
		s.audit(ctx, "backup.create", sv.Slug)
		return &taskOutput{Body: ti}, nil
	})

	huma.Register(s.API, huma.Operation{
		OperationID: "restoreBackup", Method: http.MethodPost, Path: "/api/servers/{id}/backups/{backup}/restore", Tags: []string{tagBackups},
		Summary:       "Restaurer une sauvegarde",
		Description:   "Une sauvegarde de l'état actuel est faite d'abord. Le serveur est arrêté le temps de l'échange, puis relancé s'il tournait.",
		DefaultStatus: http.StatusAccepted,
	}, func(ctx context.Context, in *struct {
		BackupPath
		Body struct {
			WorldOnly bool `json:"worldOnly" doc:"Ne restaurer que les mondes (mods et réglages inchangés)"`
		}
	}) (*taskOutput, error) {
		sv, err := s.backupAccess(ctx, in.ID, auth.PermRestore)
		if err != nil {
			return nil, err
		}
		ref := s.backupRef(ctx, sv, in.Backup)
		ti, err := s.backups.Restore(sv.ID, in.Backup, in.Body.WorldOnly, principal(ctx).User.ID)
		if err != nil {
			return nil, backupErr(err)
		}
		s.audit(ctx, "backup.restore", ref)
		return &taskOutput{Body: ti}, nil
	})

	huma.Register(s.API, huma.Operation{
		OperationID: "pinBackup", Method: http.MethodPut, Path: "/api/servers/{id}/backups/{backup}/pinned", Tags: []string{tagBackups},
		Summary: "Épingler ou libérer une sauvegarde", DefaultStatus: http.StatusNoContent,
		Description: "Une sauvegarde épinglée n'est jamais supprimée par la politique de conservation.",
	}, func(ctx context.Context, in *struct {
		BackupPath
		Body struct {
			Pinned bool `json:"pinned"`
		}
	}) (*struct{}, error) {
		sv, err := s.backupAccess(ctx, in.ID, auth.PermBackup)
		if err != nil {
			return nil, err
		}
		if err := s.store.PinBackup(ctx, sv.ID, in.Backup, in.Body.Pinned); errors.Is(err, store.ErrNotFound) {
			return nil, huma.Error404NotFound("Sauvegarde introuvable.")
		} else if err != nil {
			return nil, err
		}
		s.audit(ctx, map[bool]string{true: "backup.pin", false: "backup.unpin"}[in.Body.Pinned], s.backupRef(ctx, sv, in.Backup))
		return nil, nil
	})

	huma.Register(s.API, huma.Operation{
		OperationID: "checkBackupRepo", Method: http.MethodPost, Path: "/api/storage/check", Tags: []string{tagBackups},
		Summary: "Vérifier le dépôt de sauvegardes maintenant", Description: "Peut durer plusieurs minutes sur un gros dépôt. Faite aussi chaque semaine.",
	}, func(ctx context.Context, _ *struct{}) (*struct{ Body backup.Check }, error) {
		if err := requireAdmin(ctx); err != nil {
			return nil, err
		}
		if s.backups == nil {
			return nil, errNoDocker
		}
		c, err := s.backups.CheckRepo(context.WithoutCancel(ctx))
		if err != nil {
			return nil, backupErr(err)
		}
		s.audit(ctx, "backup.check", "")
		return &struct{ Body backup.Check }{Body: c}, nil
	})

	huma.Register(s.API, huma.Operation{
		OperationID: "deleteBackup", Method: http.MethodDelete, Path: "/api/servers/{id}/backups/{backup}", Tags: []string{tagBackups},
		Summary: "Supprimer une sauvegarde", DefaultStatus: http.StatusNoContent,
	}, func(ctx context.Context, in *BackupPath) (*struct{}, error) {
		sv, err := s.backupAccess(ctx, in.ID, auth.PermAdmin)
		if err != nil {
			return nil, err
		}
		ref := s.backupRef(ctx, sv, in.Backup)
		if err := s.backups.Delete(ctx, sv.ID, in.Backup); err != nil {
			return nil, backupErr(err)
		}
		s.audit(ctx, "backup.delete", ref)
		return nil, nil
	})

	huma.Register(s.API, huma.Operation{
		OperationID: "exportBackup", Method: http.MethodGet, Path: "/api/servers/{id}/backups/{backup}/export", Tags: []string{tagBackups},
		Summary: "Télécharger une sauvegarde en ZIP (générée en flux)",
	}, func(ctx context.Context, in *BackupPath) (*huma.StreamResponse, error) {
		// l'archive contient tout le dossier, secrets du serveur compris : administrateurs seulement
		sv, err := s.backupAccess(ctx, in.ID, auth.PermAdmin)
		if err != nil {
			return nil, err
		}
		b, err := s.store.BackupByID(ctx, sv.ID, in.Backup)
		if err != nil {
			return nil, huma.Error404NotFound("Sauvegarde introuvable.")
		}
		name := sv.Slug + "-" + time.UnixMilli(b.CreatedAt).UTC().Format("2006-01-02-1504") + ".zip"
		s.audit(ctx, "backup.export", backupTarget(sv.Slug, b.CreatedAt))
		return &huma.StreamResponse{Body: func(hc huma.Context) {
			hc.SetHeader("Content-Type", "application/zip")
			hc.SetHeader("Content-Disposition", `attachment; filename="`+name+`"`)
			hc.SetHeader("Cache-Control", "no-store")
			if err := s.backups.Export(hc.Context(), sv.ID, in.Backup, hc.BodyWriter()); err != nil {
				s.log.Warn("export de sauvegarde", "serveur", sv.ID, "err", err)
			}
		}}, nil
	})

	huma.Register(s.API, huma.Operation{
		OperationID: "setBackupPolicy", Method: http.MethodPut, Path: "/api/servers/{id}/backups/policy", Tags: []string{tagBackups},
		Summary: "Fréquence et rétention des sauvegardes",
	}, func(ctx context.Context, in *struct {
		ServerID
		Body PolicyDTO
	}) (*struct{ Body PolicyDTO }, error) {
		sv, err := s.backupAccess(ctx, in.ID, auth.PermSettings)
		if err != nil {
			return nil, err
		}
		if err := s.store.SetPolicy(ctx, sv.ID, store.BackupPolicy(in.Body)); err != nil {
			return nil, err
		}
		s.audit(ctx, "backup.policy", sv.Slug)
		return &struct{ Body PolicyDTO }{Body: in.Body}, nil
	})
}
