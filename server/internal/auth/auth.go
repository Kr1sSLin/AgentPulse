package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/agentpulse/server/internal/model"
	"github.com/golang-jwt/jwt/v5"
	"github.com/oklog/ulid/v2"
	"golang.org/x/crypto/argon2"
)

const (
	DeviceTokenPrefix  = "ap_dev_"
	RefreshTokenPrefix = "ap_ref_"

	DefaultAccessTTL  = 1 * time.Hour
	DefaultRefreshTTL = 30 * 24 * time.Hour

	argonTime    uint32 = 1
	argonMemory  uint32 = 64 * 1024
	argonThreads uint8  = 4
	argonKeyLen  uint32 = 32
	argonSaltLen        = 16
)

var (
	ErrInvalidToken = errors.New("invalid or expired token")
)

// AccessClaims are the JWT claims embedded in Admin access tokens.
type AccessClaims struct {
	UserID   string `json:"uid"`
	Username string `json:"username"`
	Role     string `json:"role"`
	Type     string `json:"typ"`
	jwt.RegisteredClaims
}

// Manager issues and verifies Argon2id passwords, JWT access tokens, refresh tokens, and device tokens.
type Manager struct {
	jwtSecret  []byte
	accessTTL  time.Duration
	refreshTTL time.Duration
}

func NewManager(jwtSecret []byte, accessTTL, refreshTTL time.Duration) *Manager {
	if accessTTL <= 0 {
		accessTTL = DefaultAccessTTL
	}
	if refreshTTL <= 0 {
		refreshTTL = DefaultRefreshTTL
	}
	secretCopy := make([]byte, len(jwtSecret))
	copy(secretCopy, jwtSecret)
	return &Manager{
		jwtSecret:  secretCopy,
		accessTTL:  accessTTL,
		refreshTTL: refreshTTL,
	}
}

// LoadOrCreateKey returns a 32-byte secret key from envValue if set, or loads/generates it at keyPath.
func LoadOrCreateKey(keyPath string, envValue string) ([]byte, error) {
	if v := strings.TrimSpace(envValue); v != "" {
		if len(v) == 64 {
			if decoded, err := hex.DecodeString(v); err == nil && len(decoded) == 32 {
				return decoded, nil
			}
		}
		sum := sha256.Sum256([]byte(v))
		return sum[:], nil
	}

	if data, err := os.ReadFile(keyPath); err == nil {
		trimmed := strings.TrimSpace(string(data))
		if len(trimmed) == 64 {
			if decoded, err := hex.DecodeString(trimmed); err == nil && len(decoded) == 32 {
				return decoded, nil
			}
		}
		if len(data) == 32 {
			return data, nil
		}
		if len(trimmed) > 0 {
			sum := sha256.Sum256([]byte(trimmed))
			return sum[:], nil
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("read key file %s: %w", keyPath, err)
	}

	if err := os.MkdirAll(filepath.Dir(keyPath), 0o700); err != nil {
		return nil, fmt.Errorf("mkdir for key %s: %w", keyPath, err)
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return nil, fmt.Errorf("generate random key: %w", err)
	}
	encoded := hex.EncodeToString(raw) + "\n"
	if err := os.WriteFile(keyPath, []byte(encoded), 0o600); err != nil {
		return nil, fmt.Errorf("write key file %s: %w", keyPath, err)
	}
	return raw, nil
}

// HashPassword hashes a plaintext password with Argon2id in PHC format.
func HashPassword(password string) (string, error) {
	if password == "" {
		return "", errors.New("password cannot be empty")
	}
	salt := make([]byte, argonSaltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", fmt.Errorf("generate salt: %w", err)
	}
	hash := argon2.IDKey([]byte(password), salt, argonTime, argonMemory, argonThreads, argonKeyLen)
	b64Salt := base64.RawStdEncoding.EncodeToString(salt)
	b64Hash := base64.RawStdEncoding.EncodeToString(hash)
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version, argonMemory, argonTime, argonThreads, b64Salt, b64Hash), nil
}

// VerifyPassword verifies a plaintext password against a PHC-formatted Argon2id hash.
func VerifyPassword(password, encodedHash string) (bool, error) {
	parts := strings.Split(encodedHash, "$")
	if len(parts) != 6 || parts[1] != "argon2id" {
		return false, errors.New("invalid argon2id hash format")
	}

	var version int
	if _, err := fmt.Sscanf(parts[2], "v=%d", &version); err != nil || version != argon2.Version {
		return false, errors.New("unsupported argon2id version")
	}

	var memory, iterations uint32
	var parallelism uint8
	params := strings.Split(parts[3], ",")
	if len(params) != 3 {
		return false, errors.New("invalid argon2id parameters")
	}
	for _, p := range params {
		kv := strings.SplitN(p, "=", 2)
		if len(kv) != 2 {
			return false, errors.New("invalid argon2id parameter pair")
		}
		v, err := strconv.ParseUint(kv[1], 10, 32)
		if err != nil {
			return false, errors.New("invalid argon2id parameter value")
		}
		switch kv[0] {
		case "m":
			memory = uint32(v)
		case "t":
			iterations = uint32(v)
		case "p":
			parallelism = uint8(v)
		}
	}

	salt, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil {
		return false, fmt.Errorf("decode salt: %w", err)
	}
	expectedHash, err := base64.RawStdEncoding.DecodeString(parts[5])
	if err != nil {
		return false, fmt.Errorf("decode hash: %w", err)
	}

	computed := argon2.IDKey([]byte(password), salt, iterations, memory, parallelism, uint32(len(expectedHash)))
	if subtle.ConstantTimeCompare(computed, expectedHash) == 1 {
		return true, nil
	}
	return false, nil
}

// IssueAccessToken creates a signed HS256 JWT access token for an admin user.
func (m *Manager) IssueAccessToken(user *model.User) (string, time.Time, error) {
	now := time.Now().UTC()
	exp := now.Add(m.accessTTL)
	jti := ulid.MustNew(ulid.Timestamp(now), rand.Reader).String()

	claims := AccessClaims{
		UserID:   user.ID,
		Username: user.Username,
		Role:     "admin",
		Type:     "access",
		RegisteredClaims: jwt.RegisteredClaims{
			Subject:   user.ID,
			ID:        jti,
			IssuedAt:  jwt.NewNumericDate(now),
			NotBefore: jwt.NewNumericDate(now.Add(-5 * time.Second)),
			ExpiresAt: jwt.NewNumericDate(exp),
		},
	}

	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	signed, err := token.SignedString(m.jwtSecret)
	if err != nil {
		return "", time.Time{}, fmt.Errorf("sign access jwt: %w", err)
	}
	return signed, exp, nil
}

// VerifyAccessToken validates an HS256 JWT access token and returns its claims.
func (m *Manager) VerifyAccessToken(tokenStr string) (*AccessClaims, error) {
	if strings.TrimSpace(tokenStr) == "" {
		return nil, ErrInvalidToken
	}
	claims := &AccessClaims{}
	parsed, err := jwt.ParseWithClaims(tokenStr, claims, func(token *jwt.Token) (any, error) {
		if _, ok := token.Method.(*jwt.SigningMethodHMAC); !ok || token.Method.Alg() != jwt.SigningMethodHS256.Alg() {
			return nil, ErrInvalidToken
		}
		return m.jwtSecret, nil
	})
	if err != nil || !parsed.Valid {
		return nil, ErrInvalidToken
	}
	if claims.Type != "access" || claims.UserID == "" {
		return nil, ErrInvalidToken
	}
	return claims, nil
}

// GenerateRefreshToken creates a new opaque refresh token and its SHA-256 hash.
func (m *Manager) GenerateRefreshToken() (plaintext string, hash string, expiresAt time.Time, err error) {
	raw := make([]byte, 32)
	if _, err = rand.Read(raw); err != nil {
		return "", "", time.Time{}, fmt.Errorf("generate refresh token: %w", err)
	}
	plaintext = RefreshTokenPrefix + hex.EncodeToString(raw)
	hash = HashToken(plaintext)
	expiresAt = time.Now().UTC().Add(m.refreshTTL)
	return plaintext, hash, expiresAt, nil
}

// GenerateDeviceToken creates a new ap_dev_<random> device token and returns plaintext, SHA-256 hash, and display prefix.
func GenerateDeviceToken() (plaintext string, hash string, prefix string, err error) {
	raw := make([]byte, 32)
	if _, err = rand.Read(raw); err != nil {
		return "", "", "", fmt.Errorf("generate device token: %w", err)
	}
	plaintext = DeviceTokenPrefix + hex.EncodeToString(raw)
	hash = HashToken(plaintext)
	prefix = plaintext[:15] // e.g. "ap_dev_1a2b3c4d"
	return plaintext, hash, prefix, nil
}

// HashToken returns the hex-encoded SHA-256 digest of a bearer/refresh token.
func HashToken(plaintext string) string {
	sum := sha256.Sum256([]byte(plaintext))
	return hex.EncodeToString(sum[:])
}

// IsDeviceToken reports whether a token has the device token prefix.
func IsDeviceToken(token string) bool {
	return strings.HasPrefix(token, DeviceTokenPrefix)
}
