package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"testing"

	"golang.org/x/crypto/bcrypt"

	"github.com/craftarr/craftarr/v2/internal/auth"
	"github.com/craftarr/craftarr/v2/internal/store"
)

// Comptes et clés importés de la v1 : bcrypt converti en argon2id à la connexion, clés « cra_ » acceptées.
func TestLegacyCredentials(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	hash, _ := bcrypt.GenerateFromPassword([]byte("ancien mot de passe"), 4)
	u := &store.User{Username: "vieux", PasswordHash: string(hash), Role: "admin"}
	if err := h.srv.store.CreateUser(ctx, u); err != nil {
		t.Fatal(err)
	}
	expect(t, h.do("POST", "/api/auth/login", `{"username":"vieux","password":"mauvais mot de passe"}`, true), 401)
	expect(t, h.do("POST", "/api/auth/login", `{"username":"vieux","password":"ancien mot de passe"}`, true), 200)
	got, _ := h.srv.store.UserByID(ctx, u.ID)
	if auth.IsLegacyHash(got.PasswordHash) {
		t.Fatal("empreinte bcrypt non convertie")
	}
	if ok, _ := auth.VerifyPassword(got.PasswordHash, "ancien mot de passe"); !ok {
		t.Fatal("mot de passe perdu à la conversion")
	}

	raw := "cra_0123456789abcdefghijABCDEFGHIJ0123456789"
	sum := sha256.Sum256([]byte(raw))
	if _, err := h.srv.store.DB.Exec(`INSERT INTO api_keys (id, user_id, name, prefix, key_hash, read_only, created_at) VALUES ('k', ?, 'v1', 'cra_0123', ?, 1, 0)`,
		u.ID, hex.EncodeToString(sum[:])); err != nil {
		t.Fatal(err)
	}
	h.cookie = nil
	expect(t, h.do("GET", "/api/me", "", false, "Authorization", "Bearer "+raw), 200)
	expect(t, h.do("GET", "/api/me", "", false, "Authorization", "Bearer cra_inconnue"), 401)
}
