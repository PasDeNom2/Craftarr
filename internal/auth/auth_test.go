package auth

import (
	"strings"
	"testing"
	"time"
)

func TestHashVerify(t *testing.T) {
	h, err := HashPassword("correct horse battery")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(h, "$argon2id$v=19$m=19456,t=2,p=1$") {
		t.Fatalf("format PHC inattendu : %s", h)
	}
	if ok, err := VerifyPassword(h, "correct horse battery"); err != nil || !ok {
		t.Fatalf("le bon mot de passe doit passer (ok=%v err=%v)", ok, err)
	}
	if ok, _ := VerifyPassword(h, "correct horse batterY"); ok {
		t.Fatal("un mauvais mot de passe ne doit pas passer")
	}
	h2, _ := HashPassword("correct horse battery")
	if h == h2 {
		t.Fatal("deux empreintes du même mot de passe doivent différer (sel)")
	}
	for _, bad := range []string{"", "$argon2i$v=19$m=1,t=1,p=1$a$b", "$argon2id$v=19$m=x$a$b", "plaintext"} {
		if _, err := VerifyPassword(bad, "x"); err == nil {
			t.Fatalf("empreinte %q acceptée", bad)
		}
	}
}

func TestValidatePassword(t *testing.T) {
	if ValidatePassword("court") == nil {
		t.Fatal("mot de passe trop court accepté")
	}
	if ValidatePassword("éééééééééé") != nil {
		t.Fatal("10 caractères accentués doivent suffire (compte en caractères, pas en octets)")
	}
	if ValidatePassword(strings.Repeat("a", 257)) == nil {
		t.Fatal("mot de passe trop long accepté")
	}
}

func TestToken(t *testing.T) {
	tok, h := NewToken()
	if len(tok) != 43 || HashToken(tok) != h || len(h) != 64 {
		t.Fatalf("jeton %q / empreinte %q incohérents", tok, h)
	}
	if tok2, _ := NewToken(); tok2 == tok {
		t.Fatal("deux jetons identiques")
	}
}

func TestLimiter(t *testing.T) {
	now := time.Unix(1000, 0)
	l := NewLimiter(3, time.Minute)
	l.now = func() time.Time { return now }
	for i := 0; i < 3; i++ {
		if b, _ := l.Blocked("k"); b {
			t.Fatalf("bloqué trop tôt (essai %d)", i)
		}
		l.Fail("K") // insensible à la casse
	}
	b, wait := l.Blocked("k")
	if !b || wait != time.Minute {
		t.Fatalf("attendu bloqué 1 min, obtenu %v %v", b, wait)
	}
	now = now.Add(61 * time.Second)
	if b, _ := l.Blocked("k"); b {
		t.Fatal("la fenêtre glissante doit libérer la clé")
	}
	l.Fail("k")
	l.Reset("k")
	if b, _ := l.Blocked("k"); b {
		t.Fatal("Reset doit effacer l'historique")
	}
}
