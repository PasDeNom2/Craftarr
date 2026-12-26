package api

import (
	"context"
	"errors"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"github.com/craftarr/craftarr/v2/internal/selfupdate"
)

// Mise à jour de Craftarr lui-même, réservée aux administrateurs.

type updateOutput struct{ Body selfupdate.AppUpdate }

func (s *Server) registerUpdate() {
	need := func(ctx context.Context) error {
		if err := requireAdmin(ctx); err != nil {
			return err
		}
		if s.updater == nil {
			return huma.Error503ServiceUnavailable("Mise à jour indisponible.")
		}
		return nil
	}
	huma.Register(s.API, huma.Operation{
		OperationID: "getUpdate", Method: http.MethodGet, Path: "/api/update", Tags: []string{"Instance"},
		Summary: "Version en service, dernière version publiée et mise à jour en cours",
	}, func(ctx context.Context, _ *struct{}) (*updateOutput, error) {
		if err := need(ctx); err != nil {
			return nil, err
		}
		return &updateOutput{s.updater.Status(ctx)}, nil
	})
	huma.Register(s.API, huma.Operation{
		OperationID: "checkUpdate", Method: http.MethodPost, Path: "/api/update/check", Tags: []string{"Instance"},
		Summary: "Chercher une nouvelle version maintenant",
	}, func(ctx context.Context, _ *struct{}) (*updateOutput, error) {
		if err := need(ctx); err != nil {
			return nil, err
		}
		s.updater.Check(context.WithoutCancel(ctx))
		return &updateOutput{s.updater.Status(ctx)}, nil
	})
	huma.Register(s.API, huma.Operation{
		OperationID: "startUpdate", Method: http.MethodPost, Path: "/api/update", Tags: []string{"Instance"},
		Summary: "Installer la dernière version", DefaultStatus: http.StatusAccepted,
		Description: "Les serveurs Minecraft continuent de tourner. En cas d'échec, l'ancienne version est remise en service.",
		Metadata:    map[string]any{metaNoKey: true},
	}, func(ctx context.Context, _ *struct{}) (*struct{ Body selfupdate.UpdateJob }, error) {
		if err := need(ctx); err != nil {
			return nil, err
		}
		if s.tasks != nil && len(s.tasks.Active()) > 0 { // le redémarrage couperait une installation ou une sauvegarde
			return nil, huma.Error409Conflict("Une opération est en cours sur un serveur : attendez qu'elle se termine.")
		}
		j, err := s.updater.Start(context.WithoutCancel(ctx))
		var un *selfupdate.Unsupported
		switch {
		case errors.Is(err, selfupdate.ErrOffline):
			return nil, huma.Error502BadGateway(err.Error())
		case errors.Is(err, selfupdate.ErrRunning), errors.Is(err, selfupdate.ErrUpToDate), errors.As(err, &un):
			return nil, huma.Error409Conflict(err.Error())
		case err != nil:
			return nil, err
		}
		s.audit(ctx, "instance.update", j.To)
		return &struct{ Body selfupdate.UpdateJob }{*j}, nil
	})
}
