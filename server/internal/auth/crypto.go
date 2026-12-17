package auth

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"strings"
)

// SecretBox encrypts and decrypts sensitive credentials (BYOK LLM API keys and Webhook secrets)
// at rest using AES-256-GCM keyed by the server's 32-byte master key.
type SecretBox struct {
	key [32]byte
}

// NewSecretBox constructs a SecretBox from a 32-byte master key (or SHA-256 derives 32 bytes if non-32 len).
func NewSecretBox(masterKey []byte) *SecretBox {
	var k [32]byte
	if len(masterKey) == 32 {
		copy(k[:], masterKey)
	} else {
		k = sha256.Sum256(masterKey)
	}
	return &SecretBox{key: k}
}

// Encrypt encrypts plaintext using AES-256-GCM with a random 12-byte nonce and returns base64(nonce || ciphertext).
// Empty plaintext returns an empty string.
func (b *SecretBox) Encrypt(plaintext string) (string, error) {
	if plaintext == "" {
		return "", nil
	}
	if b == nil {
		return "", errors.New("secret box is nil")
	}
	block, err := aes.NewCipher(b.key[:])
	if err != nil {
		return "", fmt.Errorf("aes cipher: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", fmt.Errorf("aes gcm: %w", err)
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", fmt.Errorf("generate gcm nonce: %w", err)
	}
	sealed := gcm.Seal(nonce, nonce, []byte(plaintext), nil)
	return base64.StdEncoding.EncodeToString(sealed), nil
}

// Decrypt decrypts a base64(nonce || ciphertext) string produced by Encrypt.
// Empty ciphertext returns an empty string.
func (b *SecretBox) Decrypt(encoded string) (string, error) {
	encoded = strings.TrimSpace(encoded)
	if encoded == "" {
		return "", nil
	}
	if b == nil {
		return "", errors.New("secret box is nil")
	}
	raw, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return "", fmt.Errorf("decode secret base64: %w", err)
	}
	block, err := aes.NewCipher(b.key[:])
	if err != nil {
		return "", fmt.Errorf("aes cipher: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", fmt.Errorf("aes gcm: %w", err)
	}
	nonceSize := gcm.NonceSize()
	if len(raw) < nonceSize {
		return "", errors.New("ciphertext too short")
	}
	nonce, ciphertext := raw[:nonceSize], raw[nonceSize:]
	plain, err := gcm.Open(nil, nonce, ciphertext, nil)
	if err != nil {
		return "", fmt.Errorf("decrypt secret: %w", err)
	}
	return string(plain), nil
}

// MaskSecret generates a non-reversible display mask for stored API keys and webhook secrets.
func MaskSecret(secret string) string {
	s := strings.TrimSpace(secret)
	if s == "" {
		return ""
	}
	runes := []rune(s)
	if len(runes) <= 8 {
		return "••••••••"
	}
	return string(runes[:4]) + "••••" + string(runes[len(runes)-4:])
}
