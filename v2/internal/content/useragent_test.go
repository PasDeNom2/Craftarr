package content

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
)

func TestUserAgentASCII(t *testing.T) {
	for _, r := range UserAgent {
		if r < ' ' || r > '~' {
			t.Fatalf("caractère %q refusé par CurseForge", r)
		}
	}
}

// Avec une fausse clé, les vraies routes de CurseForge doivent refuser la clé (403), pas la requête (400).
func TestCurseForgeRequestAccepted(t *testing.T) {
	if os.Getenv("CRAFTARR_LIVE") == "" {
		t.Skip("CRAFTARR_LIVE non défini")
	}
	cf := NewCurseForge(NewPool(), func(context.Context) string { return "invalide" })
	_, e1 := cf.Project(context.Background(), "925200")
	_, e2 := cf.Versions(context.Background(), "925200", "modpack", "", "")
	_, e3 := cf.file(context.Background(), "925200", "1")
	for _, err := range []error{e1, e2, e3} {
		var he *HTTPError
		if err == nil || errors.As(err, &he) || !strings.Contains(err.Error(), "403") {
			t.Errorf("= %v", err)
		}
	}
}
