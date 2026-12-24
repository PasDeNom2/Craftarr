package qr

import (
	"image"
	"image/color"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// Le décodage est vérifié par zbarimg quand il est installé (conteneur de test Alpine : apk add zbar).
func TestEncodeDecodes(t *testing.T) {
	texts := []string{
		"A",
		"otpauth://totp/Craftarr:alix?algorithm=SHA1&digits=6&issuer=Craftarr&period=30&secret=JBSWY3DPEHPK3PXPJBSWY3DPEHPK3PXP",
		"otpauth://totp/Craftarr%3Aun-compte-au-nom-assez-long.pour-tester?algorithm=SHA1&digits=6&issuer=Craftarr&period=30&secret=GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ",
		strings.Repeat("x", 200),
	}
	zbar, _ := exec.LookPath("zbarimg")
	for _, s := range texts {
		m, err := Encode(s)
		if err != nil {
			t.Fatalf("%q : %v", s[:min(20, len(s))], err)
		}
		if (len(m)-17)%4 != 0 {
			t.Fatalf("taille %d", len(m))
		}
		if zbar == "" {
			continue
		}
		p := filepath.Join(t.TempDir(), "q.pgm")
		writePGM(t, p, m)
		out, err := exec.Command(zbar, "-q", "--raw", p).Output()
		if err != nil {
			msg := ""
			if ee, ok := err.(*exec.ExitError); ok {
				msg = string(ee.Stderr)
			}
			t.Fatalf("illisible (%d modules) : %v %s", len(m), err, msg)
		}
		if got := strings.TrimRight(string(out), "\n"); got != s {
			t.Fatalf("décodé %q, attendu %q", got, s)
		}
	}
	if zbar == "" {
		t.Log("zbarimg absent : décodage non vérifié")
	}
	if _, err := Encode(strings.Repeat("x", 400)); err != ErrTooLong {
		t.Fatal("texte trop long accepté")
	}
}

func writePGM(t *testing.T, p string, m [][]bool) {
	const scale, quiet = 8, 4
	n := (len(m) + 2*quiet) * scale
	img := image.NewGray(image.Rect(0, 0, n, n))
	for y := 0; y < n; y++ {
		for x := 0; x < n; x++ {
			my, mx := y/scale-quiet, x/scale-quiet
			c := color.Gray{255}
			if my >= 0 && mx >= 0 && my < len(m) && mx < len(m) && m[my][mx] {
				c = color.Gray{0}
			}
			img.SetGray(x, y, c)
		}
	}
	// PGM binaire (P5) : lu par zbarimg sans module d'image
	hdr := []byte("P5\n" + strconv.Itoa(n) + " " + strconv.Itoa(n) + "\n255\n")
	if err := os.WriteFile(p, append(hdr, img.Pix...), 0o644); err != nil {
		t.Fatal(err)
	}
}
