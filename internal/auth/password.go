// Package auth : mots de passe (argon2id), jetons de session et limitation des tentatives.
package auth

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"sync"
	"unicode/utf8"

	"golang.org/x/crypto/argon2"
	"golang.org/x/crypto/bcrypt"
)

// Paramètres argon2id (recommandation OWASP : 19 Mio, 2 passes, 1 voie).
// Volontairement modestes : Craftarr vise ≤ 35 Mo de RAM au repos sur de petites machines.
const (
	argonMemory  = 19 * 1024
	argonTime    = 2
	argonThreads = 1
	argonKeyLen  = 32
	saltLen      = 16
)

var ErrBadHash = errors.New("empreinte de mot de passe illisible")

// MinPasswordLen : longueur minimale (en caractères) d'un mot de passe.
const MinPasswordLen = 10

// ValidatePassword vérifie les règles minimales d'un nouveau mot de passe.
func ValidatePassword(pw string) error {
	if utf8.RuneCountInString(pw) < MinPasswordLen {
		return fmt.Errorf("le mot de passe doit faire au moins %d caractères", MinPasswordLen)
	}
	if len(pw) > 256 {
		return errors.New("le mot de passe est trop long (256 octets maximum)")
	}
	return nil
}

// HashPassword renvoie une empreinte au format PHC : $argon2id$v=19$m=…,t=…,p=…$sel$hash
func HashPassword(pw string) (string, error) {
	salt := make([]byte, saltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	key := argon2.IDKey([]byte(pw), salt, argonTime, argonMemory, argonThreads, argonKeyLen)
	b64 := base64.RawStdEncoding
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s", argon2.Version, argonMemory, argonTime, argonThreads,
		b64.EncodeToString(salt), b64.EncodeToString(key)), nil
}

// VerifyPassword compare en temps constant. Les paramètres sont lus dans l'empreinte, ce qui permet
// de les renforcer plus tard sans invalider les comptes existants.
func VerifyPassword(hash, pw string) (bool, error) {
	if IsLegacyHash(hash) {
		// empreinte importée de Craftarr v1 : remplacée par argon2id à la première connexion réussie
		err := bcrypt.CompareHashAndPassword([]byte(hash), []byte(pw))
		if errors.Is(err, bcrypt.ErrMismatchedHashAndPassword) {
			return false, nil
		}
		return err == nil, err
	}
	parts := strings.Split(hash, "$")
	if len(parts) != 6 || parts[1] != "argon2id" {
		return false, ErrBadHash
	}
	var version int
	if _, err := fmt.Sscanf(parts[2], "v=%d", &version); err != nil || version != argon2.Version {
		return false, ErrBadHash
	}
	var mem uint32
	var t uint32
	var p uint8
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &mem, &t, &p); err != nil || mem == 0 || t == 0 || p == 0 {
		return false, ErrBadHash
	}
	b64 := base64.RawStdEncoding
	salt, err := b64.DecodeString(parts[4])
	if err != nil {
		return false, ErrBadHash
	}
	want, err := b64.DecodeString(parts[5])
	if err != nil || len(want) == 0 {
		return false, ErrBadHash
	}
	got := argon2.IDKey([]byte(pw), salt, t, mem, p, uint32(len(want)))
	return subtle.ConstantTimeCompare(got, want) == 1, nil
}

// dummyHash sert à égaliser le temps de réponse quand l'utilisateur n'existe pas
// (sinon la durée révèle quels noms de compte existent).
// Calculée à la première utilisation pour ne pas ralentir le démarrage.
var (
	dummyOnce sync.Once
	dummyHash string
)

// BurnVerify effectue une vérification factice de même coût qu'une vraie.
func BurnVerify(pw string) {
	dummyOnce.Do(func() { dummyHash, _ = HashPassword("craftarr-dummy-password") })
	VerifyPassword(dummyHash, pw)
}

// RandomPassword génère un mot de passe aléatoire lisible (pour reset-password).
func RandomPassword() string {
	const alphabet = "abcdefghijkmnpqrstuvwxyzABCDEFGHJKLMNPQRSTUVWXYZ23456789"
	b := make([]byte, 20)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	for i := range b {
		b[i] = alphabet[int(b[i])%len(alphabet)]
	}
	return string(b)
}

// IsLegacyHash : empreinte bcrypt de Craftarr v1 ($2a$, $2b$, $2y$), à convertir en argon2id.
func IsLegacyHash(hash string) bool {
	return len(hash) == 60 && (strings.HasPrefix(hash, "$2a$") || strings.HasPrefix(hash, "$2b$") || strings.HasPrefix(hash, "$2y$"))
}
