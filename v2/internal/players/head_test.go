package players

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestHead(t *testing.T) {
	s, _, _, _ := setup(t)
	s.HeadDir = filepath.Join(t.TempDir(), "heads")
	red, blue := color.NRGBA{255, 0, 0, 255}, color.NRGBA{0, 0, 255, 255}
	img := image.NewNRGBA(image.Rect(0, 0, 64, 64))
	for y := 8; y < 16; y++ {
		for x := 8; x < 16; x++ {
			img.Set(x, y, red)
		}
	}
	img.Set(40, 8, blue) // un pixel de chapeau, en haut à gauche
	var skin bytes.Buffer
	png.Encode(&skin, img)

	calls, down := 0, false
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		switch {
		case down:
			w.WriteHeader(http.StatusTooManyRequests)
		case r.URL.Path == "/name/Notch":
			w.Write([]byte(`{"id":"069a79f444e94726a5befca90e38aaf5","name":"Notch"}`))
		case r.URL.Path == "/name/Piege":
			w.Write([]byte(`{"id":"169a79f444e94726a5befca90e38aaf5","name":"Piege"}`))
		case strings.HasPrefix(r.URL.Path, "/profile/"):
			u := srv.URL + "/skin"
			if strings.HasPrefix(r.URL.Path, "/profile/1") {
				u = "http://192.168.1.1/skin"
			}
			v := base64.StdEncoding.EncodeToString([]byte(`{"textures":{"SKIN":{"url":"` + u + `"}}}`))
			w.Write([]byte(`{"properties":[{"name":"textures","value":"` + v + `"}]}`))
		case r.URL.Path == "/skin":
			w.Write(skin.Bytes())
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	s.MojangURL, s.SessionURL = srv.URL+"/name/", srv.URL+"/profile/"
	s.skinAllowed = func(u *url.URL) bool { return "http://"+u.Host == srv.URL }

	ctx := context.Background()
	b, err := s.Head(ctx, "Notch")
	if err != nil {
		t.Fatal(err)
	}
	got, err := png.Decode(bytes.NewReader(b))
	if err != nil || got.Bounds().Dx() != 8 || color.NRGBAModel.Convert(got.At(0, 0)) != blue || color.NRGBAModel.Convert(got.At(5, 5)) != red {
		t.Fatalf("visage : %v", err)
	}
	n := calls
	if _, err := s.Head(ctx, "notch"); err != nil || calls != n {
		t.Fatalf("cache : %v, %d appels", err, calls-n)
	}
	for _, name := range []string{"inconnu", "Piege"} { // inconnu de Mojang ; adresse de skin étrangère
		if _, err := s.Head(ctx, name); !errors.Is(err, ErrNoSkin) {
			t.Fatalf("%s : %v", name, err)
		}
	}
	if _, err := s.Head(ctx, "../x"); err != ErrBadName {
		t.Fatalf("nom : %v", err)
	}
	// Mojang en panne : l'ancienne tête reste servie, et une absence n'est pas retenue
	down = true
	old := time.Now().Add(-headTTL * 2)
	os.Chtimes(filepath.Join(s.HeadDir, "notch.png"), old, old)
	if b2, err := s.Head(ctx, "Notch"); err != nil || !bytes.Equal(b, b2) {
		t.Fatalf("panne : %v", err)
	}
	if _, err := s.Head(ctx, "autre"); err == nil || errors.Is(err, ErrNoSkin) {
		t.Fatalf("panne, sans cache : %v", err)
	}
}

func TestHeadLive(t *testing.T) {
	if os.Getenv("CRAFTARR_LIVE") == "" {
		t.Skip("CRAFTARR_LIVE non défini")
	}
	s, _, _, _ := setup(t)
	s.HeadDir = t.TempDir()
	if b, err := s.Head(context.Background(), "Notch"); err != nil || len(b) < 60 {
		t.Fatalf("%d octets, %v", len(b), err)
	}
}
