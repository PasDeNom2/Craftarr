package auth

import (
	"encoding/base32"
	"testing"
	"time"
)

func TestTOTP(t *testing.T) {
	// RFC 6238, annexe B (SHA-1) : secret ASCII « 12345678901234567890 », 8 chiffres → on garde les 6 derniers
	secret := base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString([]byte("12345678901234567890"))
	vectors := map[int64]string{59: "287082", 1111111109: "081804", 1234567890: "005924", 2000000000: "279037"}
	for ts, want := range vectors {
		if got, _ := TOTPCode(secret, time.Unix(ts, 0)); got != want {
			t.Errorf("t=%d : %s, attendu %s", ts, got, want)
		}
	}
	now := time.Unix(1_800_000_000, 0)
	code, _ := TOTPCode(secret, now)
	step, ok := VerifyTOTP(secret, code, now, 0)
	if !ok {
		t.Fatal("code courant refusé")
	}
	if _, ok := VerifyTOTP(secret, code, now, step); ok {
		t.Fatal("code rejoué accepté")
	}
	prev, _ := TOTPCode(secret, now.Add(-30*time.Second))
	if _, ok := VerifyTOTP(secret, prev, now, 0); !ok {
		t.Fatal("pas précédent refusé")
	}
	old, _ := TOTPCode(secret, now.Add(-90*time.Second))
	if _, ok := VerifyTOTP(secret, old, now, 0); ok && old != code {
		t.Fatal("code trop ancien accepté")
	}
	if _, ok := VerifyTOTP(secret, "12345", now, 0); ok {
		t.Fatal("code court accepté")
	}
	if _, ok := VerifyTOTP("!!", "123456", now, 0); ok {
		t.Fatal("secret invalide accepté")
	}
	if s := NewTOTPSecret(); len(s) != 32 {
		t.Fatalf("secret %q", s)
	}
}

func TestRecoveryCodes(t *testing.T) {
	codes, hashes := NewRecoveryCodes()
	if len(codes) != RecoveryCodeCount || len(hashes) != RecoveryCodeCount || len(codes[0]) != 19 {
		t.Fatalf("codes = %v", codes)
	}
	c := codes[0]
	if HashRecoveryCode(c) != hashes[0] || HashRecoveryCode(" "+c[:4]+c[5:9]+" "+c[10:]) != hashes[0] {
		t.Fatal("normalisation")
	}
	if !LooksLikeRecoveryCode(c) || LooksLikeRecoveryCode("123456") {
		t.Fatal("reconnaissance")
	}
	// compatible v1 : SHA-256 du code sans tirets, en majuscules
	if HashRecoveryCode("abcd-ef01-2345-6789") != HashRecoveryCode("ABCDEF0123456789") {
		t.Fatal("casse")
	}
}
