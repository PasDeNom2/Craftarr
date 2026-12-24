package api

import (
	"context"
	"errors"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"github.com/craftarr/craftarr/v2/internal/auth"
	"github.com/craftarr/craftarr/v2/internal/players"
	"github.com/craftarr/craftarr/v2/internal/store"
)

const tagPlayers = "Joueurs"

func playersErr(err error) error {
	switch {
	case errors.Is(err, players.ErrBadName), errors.Is(err, players.ErrBadAction):
		return huma.Error422UnprocessableEntity(err.Error())
	case errors.Is(err, players.ErrUnknown), errors.Is(err, players.ErrNotSeen):
		return huma.Error404NotFound(err.Error())
	case errors.Is(err, players.ErrNotRunning), errors.Is(err, players.ErrFailed):
		return huma.Error409Conflict(err.Error())
	}
	return actionErr(err)
}

func (s *Server) registerPlayers() {
	huma.Register(s.API, huma.Operation{
		OperationID: "playerHead", Method: http.MethodGet, Path: "/api/players/{name}/head", Tags: []string{tagPlayers},
		Summary: "Visage du skin officiel d'un joueur, 8 × 8 pixels (204 : aucun)",
	}, func(ctx context.Context, in *struct {
		Name string `path:"name" minLength:"1" maxLength:"17" pattern:"^\\.?[A-Za-z0-9_]+$"`
	}) (*iconOutput, error) {
		if s.players == nil {
			return nil, errNoDocker
		}
		b, err := s.players.Head(ctx, in.Name)
		if errors.Is(err, players.ErrNoSkin) {
			return &iconOutput{Status: http.StatusNoContent, CacheControl: "private, max-age=3600"}, nil
		}
		if err != nil {
			return &iconOutput{Status: http.StatusNoContent, CacheControl: "no-store"}, nil
		}
		return &iconOutput{http.StatusOK, "image/png", "private, max-age=3600", b}, nil
	})

	huma.Register(s.API, huma.Operation{
		OperationID: "listPlayers", Method: http.MethodGet, Path: "/api/servers/{id}/players", Tags: []string{tagPlayers},
		Summary: "Joueurs vus, liste blanche, opérateurs et bannis",
	}, func(ctx context.Context, in *ServerID) (*struct {
		Body struct {
			Players   []players.Player `json:"players"`
			Whitelist bool             `json:"whitelist" doc:"Liste blanche active (server.properties)"`
		}
	}, error) {
		if s.players == nil {
			return nil, errNoDocker
		}
		sv, err := s.access(ctx, in.ID, auth.PermView)
		if err != nil {
			return nil, err
		}
		list, err := s.players.List(ctx, sv.ID)
		if err != nil {
			return nil, err
		}
		out := &struct {
			Body struct {
				Players   []players.Player `json:"players"`
				Whitelist bool             `json:"whitelist" doc:"Liste blanche active (server.properties)"`
			}
		}{}
		out.Body.Players, out.Body.Whitelist = list, players.WhitelistOn(s.mgr.ServerDir(sv.ID))
		return out, nil
	})

	huma.Register(s.API, huma.Operation{
		OperationID: "playerHistory", Method: http.MethodGet, Path: "/api/servers/{id}/players/{name}/history", Tags: []string{tagPlayers},
		Summary:     "Historique d'un joueur : sessions et leur bilan, chat, commandes, morts, succès, actions des administrateurs",
		Description: "Du plus récent au plus ancien. Page suivante : before et beforeId du dernier événement reçu.",
	}, func(ctx context.Context, in *struct {
		ServerID
		Name     string   `path:"name" minLength:"1" maxLength:"17" pattern:"^\\.?[A-Za-z0-9_]+$"`
		Types    []string `query:"types" enum:"join,leave,chat,me,command,result,advancement,death,kill,admin" doc:"Séparés par des virgules (vide : tous)"`
		Q        string   `query:"q" maxLength:"100" doc:"Texte recherché"`
		Until    int64    `query:"until" minimum:"0" doc:"Jusqu'à cette date (ms)"`
		Before   int64    `query:"before" minimum:"0"`
		BeforeID int64    `query:"beforeId" minimum:"0"`
		Limit    int      `query:"limit" minimum:"1" maximum:"200" default:"100"`
	}) (*struct{ Body *players.History }, error) {
		if s.players == nil {
			return nil, errNoDocker
		}
		sv, err := s.access(ctx, in.ID, auth.PermView)
		if err != nil {
			return nil, err
		}
		h, err := s.players.History(ctx, sv.ID, in.Name, store.PlayerEventFilter{Types: in.Types, Query: in.Q, Until: in.Until,
			Before: in.Before, BeforeID: in.BeforeID, Limit: in.Limit})
		if err != nil {
			return nil, playersErr(err)
		}
		if _, err := s.access(ctx, in.ID, auth.PermConsole); err != nil { // adresses IP : pas pour tout le monde
			for i := range h.Events {
				h.Events[i].Data.IP = ""
			}
		}
		return &struct{ Body *players.History }{h}, nil
	})

	huma.Register(s.API, huma.Operation{
		OperationID: "playerAction", Method: http.MethodPost, Path: "/api/servers/{id}/players/{name}/{action}", Tags: []string{tagPlayers},
		Summary:       "Agir sur un joueur",
		Description:   "Serveur en marche : commande RCON, effet immédiat. Serveur arrêté : modification des fichiers de listes (kick et msg exigent un serveur en marche).",
		DefaultStatus: http.StatusNoContent,
	}, func(ctx context.Context, in *struct {
		ServerID
		Name   string `path:"name" minLength:"1" maxLength:"17" pattern:"^\\.?[A-Za-z0-9_]+$"`
		Action string `path:"action" enum:"whitelist,unwhitelist,op,deop,ban,pardon,kick,msg"`
		Body   struct {
			Text string `json:"text,omitempty" maxLength:"200" doc:"Motif (ban, kick) ou message (msg)"`
		}
	}) (*struct{}, error) {
		if s.players == nil {
			return nil, errNoDocker
		}
		// opérateurs et bannissements : administrateurs (droits fins par serveur à venir)
		need := auth.PermPlayers
		if in.Action == "op" || in.Action == "deop" { // un opérateur a toutes les commandes du jeu
			need = auth.PermConsole
		}
		sv, err := s.access(ctx, in.ID, need)
		if err != nil {
			return nil, err
		}
		if err := s.players.Act(ctx, sv.ID, principal(ctx).User.Username, in.Name, in.Action, in.Body.Text); err != nil {
			return nil, playersErr(err)
		}
		if in.Action != "msg" {
			s.audit(ctx, "player."+in.Action, sv.Slug+" "+in.Name)
		}
		return nil, nil
	})
}
