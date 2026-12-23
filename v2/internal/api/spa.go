package api

import (
	"io/fs"
	"mime"
	"net/http"
	"path"
	"strings"
)

// SPA sert l'interface embarquée :
//   - fichiers hachés sous /assets/ : cache immuable d'un an ;
//   - variantes pré-compressées .br / .gz servies si le client les accepte ;
//   - deux interfaces compilées, index.html (français) et index.en.html (anglais), selon le cookie craftarr_lang
//     ou, à défaut, la langue du navigateur ;
//   - toute autre route inconnue (hors /api) renvoie index.html, non mis en cache (routage côté client).
func SPA(files fs.FS) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "méthode non autorisée", http.StatusMethodNotAllowed)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/api/") || r.URL.Path == "/api" {
			writeProblem(w, http.StatusNotFound, "Route d'API inconnue.")
			return
		}
		name := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
		if name == "" {
			name = "index.html"
		}
		if st, err := fs.Stat(files, name); err != nil || st.IsDir() {
			// un fichier statique manquant (avec extension) reste un 404 ; une route renvoie l'app
			if path.Ext(name) != "" && name != "index.html" {
				http.NotFound(w, r)
				return
			}
			name = "index.html"
		}
		h := w.Header()
		if name == "index.html" {
			h.Add("Vary", "Cookie, Accept-Language")
			if english(r) {
				if _, err := fs.Stat(files, "index.en.html"); err == nil {
					name = "index.en.html"
				}
			}
		}
		if strings.HasPrefix(name, "assets/") {
			h.Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			h.Set("Cache-Control", "no-cache")
		}
		ct := mime.TypeByExtension(path.Ext(name))
		if ct == "" {
			ct = "application/octet-stream"
		}
		h.Set("Content-Type", ct)
		h.Add("Vary", "Accept-Encoding")
		ae := r.Header.Get("Accept-Encoding")
		for _, enc := range []struct{ ext, name string }{{".br", "br"}, {".gz", "gzip"}} {
			if !strings.Contains(ae, enc.name) {
				continue
			}
			if b, err := fs.ReadFile(files, name+enc.ext); err == nil {
				h.Set("Content-Encoding", enc.name)
				w.Write(b)
				return
			}
		}
		b, err := fs.ReadFile(files, name)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		w.Write(b)
	})
}

// english dit si le visiteur préfère l'anglais : choix explicite, sinon première langue du navigateur autre que le français.
func english(r *http.Request) bool {
	if c, err := r.Cookie("craftarr_lang"); err == nil && (c.Value == "fr" || c.Value == "en") {
		return c.Value == "en"
	}
	al := strings.ToLower(strings.TrimSpace(r.Header.Get("Accept-Language")))
	return al != "" && !strings.HasPrefix(al, "fr")
}
