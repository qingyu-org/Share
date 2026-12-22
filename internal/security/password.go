package security

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/scrypt"
)

const (
	ScryptN      = 1 << 14
	ScryptR      = 8
	ScryptP      = 1
	scryptMaxMem = 64 * 1024 * 1024
	JWTSecretMin = 32
	// LegacyDefaultAdminToken is the upstream default that must never remain valid.
	LegacyDefaultAdminToken = "FileCodeBox2023"
)

// HashPassword creates the scrypt$n$r$p$salt$hash format compatible with Python.
func HashPassword(password string) string {
	saltBytes := make([]byte, 16)
	_, _ = rand.Read(saltBytes)
	salt := hex.EncodeToString(saltBytes)
	key, err := scrypt.Key([]byte(password), []byte(salt), ScryptN, ScryptR, ScryptP, 64)
	if err != nil {
		// Parameters are constants and valid; this cannot happen.
		panic(err)
	}
	return fmt.Sprintf("scrypt$%d$%d$%d$%s$%s", ScryptN, ScryptR, ScryptP, salt, hex.EncodeToString(key))
}

// VerifyPassword supports scrypt, legacy sha256$salt$hash and legacy plaintext.
func VerifyPassword(password, hashed string) bool {
	if hashed == "" {
		return false
	}
	if strings.HasPrefix(hashed, "scrypt$") {
		parts := strings.Split(hashed, "$")
		if len(parts) != 6 {
			return false
		}
		n, err1 := strconv.Atoi(parts[1])
		r, err2 := strconv.Atoi(parts[2])
		p, err3 := strconv.Atoi(parts[3])
		if err1 != nil || err2 != nil || err3 != nil {
			return false
		}
		// Bound parameters to the same memory envelope as Python's maxmem=64MB
		// so a corrupted stored hash cannot exhaust memory or CPU.
		if n < 2 || n > 1<<20 || n&(n-1) != 0 || r < 1 || r > 64 || p < 1 || p > 16 {
			return false
		}
		if int64(128)*int64(n)*int64(r) > scryptMaxMem {
			return false
		}
		key, err := scrypt.Key([]byte(password), []byte(parts[4]), n, r, p, 64)
		if err != nil {
			return false
		}
		return hmac.Equal([]byte(hex.EncodeToString(key)), []byte(parts[5]))
	}
	if strings.HasPrefix(hashed, "sha256$") {
		parts := strings.Split(hashed, "$")
		if len(parts) != 3 {
			return false
		}
		sum := sha256.Sum256([]byte(parts[1] + password))
		return hmac.Equal([]byte(hex.EncodeToString(sum[:])), []byte(parts[2]))
	}
	return hmac.Equal([]byte(password), []byte(hashed))
}

func IsPasswordHashed(value string) bool {
	if strings.HasPrefix(value, "scrypt$") && len(strings.Split(value, "$")) == 6 {
		return true
	}
	return strings.HasPrefix(value, "sha256$") && len(strings.Split(value, "$")) == 3
}

func PasswordNeedsRehash(hashed string) bool {
	return hashed != "" && !strings.HasPrefix(hashed, "scrypt$")
}

func GenerateJWTSecret() string {
	b := make([]byte, 48)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

func IsValidJWTSecret(secret string) bool { return len(secret) >= JWTSecretMin }

// IsConfigInitialized mirrors Python's cheap initialization probe.
func IsConfigInitialized(adminToken string) bool {
	if adminToken == "" {
		return false
	}
	if IsPasswordHashed(adminToken) && strings.HasPrefix(adminToken, "scrypt$") {
		return true
	}
	return !VerifyPassword(LegacyDefaultAdminToken, adminToken)
}

// RandomToken returns a URL-safe random token encoding n random bytes.
func RandomToken(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

func RandomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

const codeAlphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"

func RandomSecretCode() string {
	b := make([]byte, 5)
	_, _ = rand.Read(b)
	out := make([]byte, 5)
	for i, v := range b {
		out[i] = codeAlphabet[int(v)%len(codeAlphabet)]
	}
	return string(out)
}

func RandomNumberCode() string {
	b := make([]byte, 4)
	_, _ = rand.Read(b)
	n := (int(b[0])<<24 | int(b[1])<<16 | int(b[2])<<8 | int(b[3])) & 0x7fffffff
	return strconv.Itoa(10000 + n%90000)
}

func RandomSixDigit() string {
	b := make([]byte, 4)
	_, _ = rand.Read(b)
	n := (int(b[0])<<24 | int(b[1])<<16 | int(b[2])<<8 | int(b[3])) & 0x7fffffff
	return fmt.Sprintf("%06d", n%1000000)
}

// JWT ------------------------------------------------------------------------

type TokenClaims map[string]any

func b64url(data []byte) string { return base64.RawURLEncoding.EncodeToString(data) }

// CreateToken builds an HS256 JWT with an `exp` claim added.
func CreateToken(secret string, data map[string]any, expiresIn int64, now time.Time) (string, error) {
	if secret == "" {
		return "", fmt.Errorf("JWT签名密钥未初始化")
	}
	payload := make(map[string]any, len(data)+1)
	for k, v := range data {
		payload[k] = v
	}
	payload["exp"] = now.Unix() + expiresIn
	if _, exists := payload["iat"]; !exists {
		payload["iat"] = now.Unix()
	}
	header := b64url([]byte(`{"alg":"HS256","typ":"JWT"}`))
	body, err := jsonMarshal(payload)
	if err != nil {
		return "", err
	}
	payloadB64 := b64url(body)
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(header + "." + payloadB64))
	sig := b64url(mac.Sum(nil))
	return header + "." + payloadB64 + "." + sig, nil
}

// VerifyToken validates the signature and expiration; returns decoded claims.
func VerifyToken(secret, token string, now time.Time) (map[string]any, error) {
	if secret == "" {
		return nil, fmt.Errorf("JWT签名密钥未初始化")
	}
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return nil, fmt.Errorf("token验证失败: 无效格式")
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(parts[0] + "." + parts[1]))
	expected := b64url(mac.Sum(nil))
	if !hmac.Equal([]byte(parts[2]), []byte(expected)) {
		return nil, fmt.Errorf("token验证失败: 无效的签名")
	}
	payloadBytes, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(parts[1], "="))
	if err != nil {
		payloadBytes, err = base64.StdEncoding.DecodeString(parts[1])
		if err != nil {
			return nil, fmt.Errorf("token验证失败: %w", err)
		}
	}
	var payload map[string]any
	if err := jsonUnmarshal(payloadBytes, &payload); err != nil {
		return nil, fmt.Errorf("token验证失败: %w", err)
	}
	exp, _ := payload["exp"].(float64)
	if int64(exp) < now.Unix() {
		return nil, fmt.Errorf("token验证失败: token已过期")
	}
	return payload, nil
}
