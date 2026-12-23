package api

import (
	"context"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"
)

type healthOutput struct {
	Body struct {
		Status   string `json:"status" enum:"ok"`
		Version  string `json:"version"`
		UptimeMs int64  `json:"uptimeMs"`
		DBSchema int64  `json:"schema" doc:"Version du schéma de base appliqué"`
	}
}

func (s *Server) registerSystem() {
	huma.Register(s.API, huma.Operation{
		OperationID: "healthz", Method: http.MethodGet, Path: "/api/healthz", Tags: []string{"Système"},
		Summary: "État de santé (sonde Docker)", Metadata: map[string]any{metaPublic: true},
	}, func(ctx context.Context, _ *struct{}) (*healthOutput, error) {
		ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		v, err := s.store.Version(ctx)
		if err != nil {
			return nil, huma.Error503ServiceUnavailable("Base de données indisponible.")
		}
		out := &healthOutput{}
		out.Body.Status, out.Body.Version, out.Body.UptimeMs, out.Body.DBSchema = "ok", Version, time.Since(s.started).Milliseconds(), v
		return out, nil
	})
}
