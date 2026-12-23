package api

import (
	"context"
	"errors"
	"io"
	"mime"
	"net/http"
	"path"
	"path/filepath"
	"strconv"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/craftarr/craftarr/v2/internal/auth"
	"github.com/craftarr/craftarr/v2/internal/files"
	"github.com/craftarr/craftarr/v2/internal/store"
)

const tagFiles = "Fichiers"

const maxUpload = 512 << 20

func filesErr(err error) error {
	switch {
	case errors.Is(err, files.ErrBadPath), errors.Is(err, files.ErrNotText), errors.Is(err, files.ErrBadNBT), errors.Is(err, files.ErrIsDir):
		return huma.Error422UnprocessableEntity(err.Error())
	case errors.Is(err, files.ErrNotFound):
		return huma.Error404NotFound(err.Error())
	case errors.Is(err, files.ErrConflict), errors.Is(err, files.ErrExists):
		return huma.Error409Conflict(err.Error())
	}
	return huma.Error500InternalServerError(err.Error())
}

type FilePath struct {
	ServerID
	Path string `query:"path" maxLength:"1024" doc:"Chemin relatif au dossier du serveur"`
}

func (s *Server) fsOf(ctx context.Context, id string, write bool) (*files.FS, *store.Server, error) {
	if s.mgr == nil {
		return nil, nil, errNoDocker
	}
	need := auth.PermFilesRead
	if write {
		need = auth.PermFilesWrite
	}
	sv, err := s.access(ctx, id, need)
	if err != nil {
		return nil, nil, err
	}
	dir := s.mgr.ServerDir(sv.ID)
	return files.New(dir, filepath.Join(filepath.Dir(dir), "history")), sv, nil
}

func (s *Server) registerFiles() {
	huma.Register(s.API, huma.Operation{
		OperationID: "listFiles", Method: http.MethodGet, Path: "/api/servers/{id}/files", Tags: []string{tagFiles},
		Summary: "Contenu d'un dossier",
	}, func(ctx context.Context, in *FilePath) (*struct {
		Body struct {
			Path    string        `json:"path"`
			Entries []files.Entry `json:"entries"`
		}
	}, error) {
		fs, _, err := s.fsOf(ctx, in.ID, false)
		if err != nil {
			return nil, err
		}
		es, err := fs.List(in.Path)
		if err != nil {
			return nil, filesErr(err)
		}
		c, _ := files.Clean(in.Path)
		out := &struct {
			Body struct {
				Path    string        `json:"path"`
				Entries []files.Entry `json:"entries"`
			}
		}{}
		out.Body.Path, out.Body.Entries = c, es
		return out, nil
	})

	huma.Register(s.API, huma.Operation{
		OperationID: "readFile", Method: http.MethodGet, Path: "/api/servers/{id}/files/text", Tags: []string{tagFiles},
		Summary: "Lire un fichier texte (2 Mio au plus)",
	}, func(ctx context.Context, in *FilePath) (*struct{ Body files.Text }, error) {
		fs, _, err := s.fsOf(ctx, in.ID, false)
		if err != nil {
			return nil, err
		}
		t, err := fs.Read(in.Path)
		if err != nil {
			return nil, filesErr(err)
		}
		return &struct{ Body files.Text }{Body: *t}, nil
	})

	huma.Register(s.API, huma.Operation{
		OperationID: "writeFile", Method: http.MethodPut, Path: "/api/servers/{id}/files/text", Tags: []string{tagFiles},
		Summary:     "Enregistrer un fichier texte",
		Description: "sha256 : empreinte lue à l'ouverture (vide pour un nouveau fichier). 409 si le fichier a changé entre-temps. L'ancienne version est gardée dans l'historique.",
	}, func(ctx context.Context, in *struct {
		ServerID
		Body struct {
			Path    string `json:"path" minLength:"1" maxLength:"1024"`
			Content string `json:"content" maxLength:"2097152"`
			SHA256  string `json:"sha256" maxLength:"64"`
		}
	}) (*struct{ Body files.Text }, error) {
		fs, sv, err := s.fsOf(ctx, in.ID, true)
		if err != nil {
			return nil, err
		}
		if files.IsNBT(in.Body.Path) {
			if err := s.nbtLocked(sv.ID); err != nil {
				return nil, err
			}
		}
		t, err := fs.Write(in.Body.Path, in.Body.Content, in.Body.SHA256)
		if err != nil {
			return nil, filesErr(err)
		}
		act := "file.write"
		if files.IsNBT(t.Path) { // forme relue rendue à l'éditeur
			act = "world.nbt"
		} else {
			t.Content = ""
		}
		s.audit(ctx, act, sv.Slug+" "+t.Path)
		return &struct{ Body files.Text }{Body: *t}, nil
	})

	huma.Register(s.API, huma.Operation{
		OperationID: "fileHistory", Method: http.MethodGet, Path: "/api/servers/{id}/files/history", Tags: []string{tagFiles},
		Summary: "Versions précédentes d'un fichier (20 dernières écritures)",
	}, func(ctx context.Context, in *struct {
		FilePath
		Version string `query:"version" maxLength:"24" pattern:"^[0-9]*$" doc:"Vide = liste des versions"`
	}) (*struct {
		Body struct {
			Versions []files.FileVersion `json:"versions"`
			Content  string              `json:"content,omitempty"`
		}
	}, error) {
		fs, _, err := s.fsOf(ctx, in.ID, false)
		if err != nil {
			return nil, err
		}
		out := &struct {
			Body struct {
				Versions []files.FileVersion `json:"versions"`
				Content  string              `json:"content,omitempty"`
			}
		}{}
		if out.Body.Versions, err = fs.History(in.Path); err != nil {
			return nil, filesErr(err)
		}
		if in.Version != "" {
			if out.Body.Content, err = fs.ReadVersion(in.Path, in.Version); err != nil {
				return nil, filesErr(err)
			}
		}
		return out, nil
	})

	huma.Register(s.API, huma.Operation{
		OperationID: "downloadFile", Method: http.MethodGet, Path: "/api/servers/{id}/files/download", Tags: []string{tagFiles},
		Summary: "Télécharger un fichier",
	}, func(ctx context.Context, in *FilePath) (*huma.StreamResponse, error) {
		fs, _, err := s.fsOf(ctx, in.ID, false)
		if err != nil {
			return nil, err
		}
		fh, size, name, err := fs.Open(in.Path)
		if err != nil {
			return nil, filesErr(err)
		}
		return &huma.StreamResponse{Body: func(hc huma.Context) {
			defer fh.Close()
			name := path.Base(name)
			hc.SetHeader("Content-Type", "application/octet-stream")
			hc.SetHeader("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
			hc.SetHeader("Content-Length", strconv.FormatInt(size, 10))
			hc.SetHeader("X-Content-Type-Options", "nosniff")
			io.Copy(hc.BodyWriter(), fh)
		}}, nil
	})

	huma.Register(s.API, huma.Operation{
		OperationID: "uploadFile", Method: http.MethodPut, Path: "/api/servers/{id}/files/upload", Tags: []string{tagFiles},
		Summary: "Déposer un fichier (512 Mio au plus)", MaxBodyBytes: maxUpload, BodyReadTimeout: time.Hour,
	}, func(ctx context.Context, in *struct {
		FilePath
		RawBody huma.MultipartFormFiles[struct {
			File huma.FormFile `form:"file" required:"true"`
		}]
	}) (*struct {
		Body struct {
			Size int64 `json:"size"`
		}
	}, error) {
		fs, sv, err := s.fsOf(ctx, in.ID, true)
		if err != nil {
			return nil, err
		}
		defer in.RawBody.Form.RemoveAll() // fichiers temporaires du formulaire
		f := in.RawBody.Data().File
		defer f.Close()
		n, err := fs.Upload(in.Path, f, maxUpload)
		if err != nil {
			return nil, filesErr(err)
		}
		s.audit(ctx, "file.upload", sv.Slug+" "+in.Path)
		out := &struct {
			Body struct {
				Size int64 `json:"size"`
			}
		}{}
		out.Body.Size = n
		return out, nil
	})

	huma.Register(s.API, huma.Operation{
		OperationID: "fileOp", Method: http.MethodPost, Path: "/api/servers/{id}/files/op", Tags: []string{tagFiles},
		Summary: "Créer un dossier, renommer ou supprimer", DefaultStatus: http.StatusNoContent,
	}, func(ctx context.Context, in *struct {
		ServerID
		Body struct {
			Op   string `json:"op" enum:"mkdir,rename,delete"`
			Path string `json:"path" minLength:"1" maxLength:"1024"`
			To   string `json:"to,omitempty" maxLength:"1024"`
		}
	}) (*struct{}, error) {
		fs, sv, err := s.fsOf(ctx, in.ID, true)
		if err != nil {
			return nil, err
		}
		b := in.Body
		switch b.Op {
		case "mkdir":
			err = fs.Mkdir(b.Path)
		case "rename":
			err = fs.Rename(b.Path, b.To)
		case "delete":
			err = fs.Delete(b.Path)
		}
		if err != nil {
			return nil, filesErr(err)
		}
		s.audit(ctx, "file."+b.Op, sv.Slug+" "+b.Path)
		return nil, nil
	})
}
