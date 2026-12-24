package install

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/craftarr/craftarr/v2/internal/content"
	"github.com/craftarr/craftarr/v2/internal/store"
)

// installed : fichiers suivis du serveur. Un modpack repris de la v1 n'en a pas : ils sont retrouvés en comparant
// le disque à la version installée, avant la première mise à jour ou réparation. tg : version à poser.
func (s *Service) installed(ctx context.Context, srvID string, tg *content.Target) ([]store.InstalledFile, error) {
	inst, err := s.st.InstalledFiles(ctx, srvID)
	if err != nil {
		return nil, err
	}
	for _, f := range inst {
		if f.Origin == "pack" {
			return inst, nil
		}
	}
	srv, err := s.mgr.Server(srvID)
	if err != nil || srv.Pack.VersionID == "" {
		return inst, err
	}
	dir := s.mgr.ServerDir(srvID)
	var found []store.InstalledFile
	var old *content.Target // version installée, si elle a pu être relue
	if tg.ProjectID == srv.Pack.ProjectID && tg.VersionID == srv.Pack.VersionID {
		old = tg
	} else if src, err := s.Source(srv.Pack.Source); err == nil {
		old, err = src.ResolvePack(ctx, s.cas, srv.Pack.ProjectID, srv.Pack.VersionID)
		var he *content.HTTPError
		var manual *content.ErrManual
		switch {
		case err == nil:
		case errors.As(err, &manual), errors.As(err, &he) && (he.Status == http.StatusNotFound || he.Status == http.StatusBadRequest):
			old = nil
			// version retirée du catalogue, ou fichiers posés à la main : tous les mods sont tenus pour ceux du pack
		default: // catalogue injoignable : mieux vaut réessayer que deviner
			return nil, err
		}
	}
	known := map[string]bool{}
	for _, f := range inst {
		known[f.Path] = true
	}
	mods := false
	if old != nil {
		found = content.Adopt(dir, old)
		mods = !slices.ContainsFunc(old.Files, func(f content.TargetFile) bool { return strings.HasPrefix(f.Path, "mods/") })
	}
	mods = mods || slices.ContainsFunc(found, func(f store.InstalledFile) bool { return strings.HasPrefix(f.Path, "mods/") })
	if !mods { // aucun mod reconnu alors que le pack en a
		found = append(found, content.AdoptMods(dir)...)
	}
	put := found[:0]
	for _, f := range found {
		if !known[f.Path] { // un mod ajouté depuis la v2 reste à l'utilisateur
			put = append(put, f)
		}
	}
	if len(put) == 0 {
		return inst, nil
	}
	if err := s.st.ReplaceInstalled(ctx, srvID, nil, put); err != nil {
		return nil, err
	}
	s.log.Info("fichiers du modpack repris de la v1 reconnus", "serveur", srv.Name, "fichiers", len(put))
	return s.st.InstalledFiles(ctx, srvID)
}
