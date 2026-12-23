package auth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base32"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"net/url"
	"strings"
	"time"
)

// TOTP (RFC 6238) : SHA-1, 6 chiffres, pas de 30 s, une fenêtre de tolérance de ±1 pas.
// Format compatible avec la v1 (secret base32 sans remplissage, codes de secours hachés en SHA-256).

const (
	TOTPDigits = 6
	TOTPStep   = 30 * time.Second
)

var b32 = base32.StdEncoding.WithPadding(base32.NoPadding)

// NewTOTPSecret : 160 bits aléatoires, en base32.
func NewTOTPSecret() string {
	b := make([]byte, 20)
	rand.Read(b)
	return b32.EncodeToString(b)
}

// TOTPURI : adresse otpauth:// pour les applications d'authentification.
func TOTPURI(secret, account, issuer string) string {
	label := url.PathEscape(issuer + ":" + account)
	q := url.Values{"secret": {secret}, "issuer": {issuer}, "algorithm": {"SHA1"}, "digits": {fmt.Sprint(TOTPDigits)}, "period": {"30"}}
	return "otpauth://totp/" + label + "?" + q.Encode()
}

func hotp(key []byte, counter uint64) string {
	var msg [8]byte
	binary.BigEndian.PutUint64(msg[:], counter)
	m := hmac.New(sha1.New, key)
	m.Write(msg[:])
	sum := m.Sum(nil)
	off := sum[len(sum)-1] & 0x0f
	v := binary.BigEndian.Uint32(sum[off:off+4]) & 0x7fffffff
	return fmt.Sprintf("%06d", v%1_000_000)
}

// TOTPStepAt : numéro du pas de temps.
func TOTPStepAt(t time.Time) int64 { return t.Unix() / int64(TOTPStep/time.Second) }

// TOTPCode : code attendu à l'instant t (tests, essais).
func TOTPCode(secret string, t time.Time) (string, error) {
	key, err := b32.DecodeString(normSecret(secret))
	if err != nil {
		return "", err
	}
	return hotp(key, uint64(TOTPStepAt(t))), nil
}

func normSecret(s string) string {
	return strings.TrimRight(strings.ToUpper(strings.ReplaceAll(s, " ", "")), "=")
}

// VerifyTOTP : vérifie un code. Renvoie le pas utilisé, qui doit être strictement supérieur à lastStep
// (un code déjà accepté ne peut pas resservir).
func VerifyTOTP(secret, code string, t time.Time, lastStep int64) (int64, bool) {
	code = strings.ReplaceAll(strings.TrimSpace(code), " ", "")
	if len(code) != TOTPDigits {
		return 0, false
	}
	key, err := b32.DecodeString(normSecret(secret))
	if err != nil || len(key) == 0 {
		return 0, false
	}
	now := TOTPStepAt(t)
	for _, step := range []int64{now, now - 1, now + 1} {
		if step <= lastStep {
			continue
		}
		if subtle.ConstantTimeCompare([]byte(hotp(key, uint64(step))), []byte(code)) == 1 {
			return step, true
		}
	}
	return 0, false
}

// RecoveryCodeCount : codes de secours générés à l'activation.
const RecoveryCodeCount = 10

// NewRecoveryCodes : codes XXXX-XXXX-XXXX-XXXX (64 bits chacun) et leurs empreintes.
func NewRecoveryCodes() (codes, hashes []string) {
	for range RecoveryCodeCount {
		b := make([]byte, 8)
		rand.Read(b)
		h := strings.ToUpper(hex.EncodeToString(b))
		c := h[0:4] + "-" + h[4:8] + "-" + h[8:12] + "-" + h[12:16]
		codes = append(codes, c)
		hashes = append(hashes, HashRecoveryCode(c))
	}
	return
}

// HashRecoveryCode : SHA-256 hexadécimal du code normalisé (sans tirets ni espaces, en majuscules).
func HashRecoveryCode(code string) string {
	n := strings.ToUpper(strings.NewReplacer("-", "", " ", "").Replace(strings.TrimSpace(code)))
	sum := sha256.Sum256([]byte(n))
	return hex.EncodeToString(sum[:])
}

// LooksLikeRecoveryCode : 16 caractères hexadécimaux une fois normalisé.
func LooksLikeRecoveryCode(code string) bool {
	n := strings.NewReplacer("-", "", " ", "").Replace(strings.TrimSpace(code))
	if len(n) != 16 {
		return false
	}
	_, err := hex.DecodeString(n)
	return err == nil
}
