// Package secret gère la clé maîtresse de l'instance (/data/secret.key) et le chiffrement des secrets
// stockés en base (AES-256-GCM, clé dérivée par usage).
package secret

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"strings"
)

// LoadKey lit (ou crée) la clé maîtresse de 32 octets.
func LoadKey(p string) ([]byte, error) {
	if b, err := os.ReadFile(p); err == nil {
		k, err := hex.DecodeString(strings.TrimSpace(string(b)))
		if err != nil || len(k) != 32 {
			return nil, fmt.Errorf("%s : clé invalide", p)
		}
		return k, nil
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	k := make([]byte, 32)
	rand.Read(k)
	if err := os.WriteFile(p, []byte(hex.EncodeToString(k)+"\n"), 0o600); err != nil {
		return nil, fmt.Errorf("création de la clé : %w", err)
	}
	return k, nil
}

// Derive : sous-clé propre à un usage (une fuite d'un usage n'expose pas les autres).
func Derive(master []byte, purpose string) []byte {
	h := hmac.New(sha256.New, master)
	h.Write([]byte(purpose))
	return h.Sum(nil)
}

// Box chiffre et déchiffre les secrets stockés en base. owner/name sont liés au chiffré (données associées) :
// un chiffré recopié sur une autre ligne ne se déchiffre pas.
type Box struct{ aead cipher.AEAD }

func NewBox(master []byte) *Box {
	b, _ := aes.NewCipher(Derive(master, "secrets:v1"))
	a, _ := cipher.NewGCM(b)
	return &Box{aead: a}
}

func (b *Box) Seal(owner, name string, plain []byte) (nonce, ct []byte) {
	nonce = make([]byte, b.aead.NonceSize())
	rand.Read(nonce)
	return nonce, b.aead.Seal(nil, nonce, plain, []byte(owner+"\x00"+name))
}

var ErrCorrupt = errors.New("secret illisible (clé de l'instance différente ?)")

func (b *Box) Open(owner, name string, nonce, ct []byte) ([]byte, error) {
	p, err := b.aead.Open(nil, nonce, ct, []byte(owner+"\x00"+name))
	if err != nil {
		return nil, ErrCorrupt
	}
	return p, nil
}
