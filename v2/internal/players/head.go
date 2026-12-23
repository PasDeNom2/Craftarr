package players

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"image/png"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Têtes des joueurs : le navigateur ne parle jamais à Mojang (CSP), Craftarr lit le skin officiel, en découpe
// le visage et le garde sur le disque.

const (
	headTTL  = 6 * time.Hour // un skin changé apparaît dans ce délai
	headKeep = 60 * 24 * time.Hour
	maxSkin  = 1 << 20
)

// ErrNoSkin : joueur sans skin personnel, ou inconnu de Mojang (serveur hors ligne).
var ErrNoSkin = errors.New("pas de skin")

func skinHost(u *url.URL) bool { return u.Scheme == "https" && u.Host == "textures.minecraft.net" }

// Head : visage du joueur (PNG de 8 × 8 pixels).
func (s *Service) Head(ctx context.Context, name string) ([]byte, error) {
	if !validName.MatchString(name) {
		return nil, ErrBadName
	}
	file := filepath.Join(s.HeadDir, strings.ToLower(name)+".png")
	cached := func() (b []byte, fresh bool) {
		fi, err := os.Stat(file)
		if err != nil {
			return nil, false
		}
		b, err = os.ReadFile(file)
		return b, err == nil && time.Since(fi.ModTime()) < headTTL
	}
	result := func(b []byte) ([]byte, error) {
		if len(b) == 0 { // un fichier vide retient l'absence de skin
			return nil, ErrNoSkin
		}
		return b, nil
	}
	if b, fresh := cached(); fresh {
		return result(b)
	}
	select {
	case s.headSlots <- struct{}{}:
		defer func() { <-s.headSlots }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	old, fresh := cached() // une autre demande a pu la rapporter entre-temps
	if fresh {
		return result(old)
	}
	b, err := s.fetchHead(ctx, name)
	if err != nil && !errors.Is(err, ErrNoSkin) && !errors.Is(err, ErrUnknown) {
		if len(old) > 0 { // Mojang injoignable : l'ancienne tête vaut mieux que rien
			return old, nil
		}
		return nil, err
	}
	s.saveHead(file, b)
	return result(b)
}

func (s *Service) fetchHead(ctx context.Context, name string) ([]byte, error) {
	id := s.st.PlayerUUID(ctx, name)
	if len(id) != 36 || id[14] != '4' { // absent, ou UUID « hors ligne » que Mojang ne connaît pas
		var err error
		if id, _, err = s.mojangUUID(ctx, name); err != nil {
			return nil, err
		}
	}
	raw, err := s.read(ctx, s.SessionURL+strings.ReplaceAll(id, "-", ""), 256<<10)
	if err != nil {
		return nil, err
	}
	var prof struct {
		Properties []struct{ Name, Value string }
	}
	if err := json.Unmarshal(raw, &prof); err != nil {
		return nil, err
	}
	for _, p := range prof.Properties {
		if p.Name != "textures" {
			continue
		}
		var t struct {
			Textures struct {
				Skin struct {
					URL string `json:"url"`
				} `json:"SKIN"`
			} `json:"textures"`
		}
		b, err := base64.StdEncoding.DecodeString(p.Value)
		if err != nil || json.Unmarshal(b, &t) != nil || t.Textures.Skin.URL == "" {
			return nil, ErrNoSkin
		}
		u, err := url.Parse(t.Textures.Skin.URL)
		if err != nil {
			return nil, ErrNoSkin
		}
		if u.Host == "textures.minecraft.net" { // Mojang donne encore des adresses en http
			u.Scheme = "https"
		}
		if !s.skinAllowed(u) {
			return nil, ErrNoSkin
		}
		skin, err := s.read(ctx, u.String(), maxSkin)
		if err != nil {
			return nil, err
		}
		return face(skin)
	}
	return nil, ErrNoSkin
}

func (s *Service) read(ctx context.Context, u string, limit int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	resp, err := s.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
		return io.ReadAll(io.LimitReader(resp.Body, limit))
	case http.StatusNoContent, http.StatusNotFound:
		return nil, ErrNoSkin
	}
	return nil, fmt.Errorf("Mojang : HTTP %d", resp.StatusCode)
}

// face découpe le visage d'un skin et y superpose sa seconde couche (cheveux, chapeau).
func face(skin []byte) ([]byte, error) {
	cfg, err := png.DecodeConfig(bytes.NewReader(skin))
	if err != nil || cfg.Width != 64 || (cfg.Height != 64 && cfg.Height != 32) {
		return nil, ErrNoSkin
	}
	img, err := png.Decode(bytes.NewReader(skin))
	if err != nil {
		return nil, ErrNoSkin
	}
	out := image.NewNRGBA(image.Rect(0, 0, 8, 8))
	draw.Draw(out, out.Bounds(), img, image.Pt(8, 8), draw.Src)
	clear := cfg.Height == 64 // ancien format : une seconde couche sans transparence est un fond, pas un chapeau
	for y := 8; y < 16 && !clear; y++ {
		for x := 40; x < 48; x++ {
			if _, _, _, a := img.At(x, y).RGBA(); a < 0x8000 {
				clear = true
			}
		}
	}
	if clear {
		draw.Draw(out, out.Bounds(), img, image.Pt(40, 8), draw.Over)
	}
	var b bytes.Buffer
	if err := png.Encode(&b, out); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

func (s *Service) saveHead(file string, b []byte) {
	if os.MkdirAll(s.HeadDir, 0o755) != nil {
		return
	}
	if ents, err := os.ReadDir(s.HeadDir); err == nil { // oublie les joueurs qu'on n'affiche plus
		for _, e := range ents {
			if fi, err := e.Info(); err == nil && time.Since(fi.ModTime()) > headKeep {
				os.Remove(filepath.Join(s.HeadDir, e.Name()))
			}
		}
	}
	tmp, err := os.CreateTemp(s.HeadDir, ".tmp-*")
	if err != nil {
		return
	}
	_, err = tmp.Write(b)
	if e := tmp.Close(); err == nil {
		err = e
	}
	if err != nil || os.Rename(tmp.Name(), file) != nil {
		os.Remove(tmp.Name())
	}
}
