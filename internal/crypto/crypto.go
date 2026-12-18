// Package crypto 提供本地敏感字段 AES-256-GCM 加密与 Argon2id 管理员密码哈希能力。
package crypto

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"golang.org/x/crypto/argon2"
)

const (
	argonMemory      = 64 * 1024
	argonIterations  = 3
	argonParallelism = 2
	argonSaltLen     = 16
	argonKeyLen      = 32
)

// Cipher 封装 AES-256-GCM 加密器，用于持久化保护学习通会话与大模型密钥。
type Cipher struct {
	aead cipher.AEAD
}

// NewCipher 使用 32 字节原始密钥构造 AES-256-GCM 加密器。
func NewCipher(key []byte) (*Cipher, error) {
	if len(key) != 32 {
		return nil, errors.New("加密主密钥长度必须为 32 字节")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("初始化 AES 失败: %w", err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("初始化 GCM 失败: %w", err)
	}
	return &Cipher{aead: aead}, nil
}

// LoadOrCreateMasterKey 按环境变量 -> 密钥文件 -> 自动生成顺序准备 32 字节主密钥。
func LoadOrCreateMasterKey(path string) ([]byte, error) {
	if envKey := strings.TrimSpace(os.Getenv("BYEBYEOCS_MASTER_KEY")); envKey != "" {
		raw, err := hex.DecodeString(envKey)
		if err != nil || len(raw) != 32 {
			return nil, errors.New("环境变量 BYEBYEOCS_MASTER_KEY 必须是 64 位十六进制字符串")
		}
		return raw, nil
	}
	if strings.TrimSpace(path) == "" {
		return nil, errors.New("未指定主密钥路径")
	}
	if content, err := os.ReadFile(path); err == nil {
		raw, decodeErr := hex.DecodeString(strings.TrimSpace(string(content)))
		if decodeErr != nil || len(raw) != 32 {
			return nil, fmt.Errorf("主密钥文件 %s 格式无效", path)
		}
		return raw, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("读取主密钥文件失败: %w", err)
	}

	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, fmt.Errorf("创建密钥目录失败: %w", err)
	}
	key := make([]byte, 32)
	if _, err := io.ReadFull(rand.Reader, key); err != nil {
		return nil, fmt.Errorf("生成随机主密钥失败: %w", err)
	}
	encoded := hex.EncodeToString(key) + "\n"
	if err := os.WriteFile(path, []byte(encoded), 0o600); err != nil {
		return nil, fmt.Errorf("写入主密钥文件失败: %w", err)
	}
	return key, nil
}

// Encrypt 加密明文字节，输出 nonce || ciphertext。
func (c *Cipher) Encrypt(plaintext []byte, aad string) ([]byte, error) {
	nonce := make([]byte, c.aead.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, fmt.Errorf("生成加密随机数失败: %w", err)
	}
	return c.aead.Seal(nonce, nonce, plaintext, []byte(aad)), nil
}

// Decrypt 解密 nonce || ciphertext。
func (c *Cipher) Decrypt(ciphertext []byte, aad string) ([]byte, error) {
	nonceSize := c.aead.NonceSize()
	if len(ciphertext) < nonceSize {
		return nil, errors.New("密文数据损坏或长度不足")
	}
	nonce := ciphertext[:nonceSize]
	payload := ciphertext[nonceSize:]
	plaintext, err := c.aead.Open(nil, nonce, payload, []byte(aad))
	if err != nil {
		return nil, errors.New("密文解密失败，请检查主密钥是否一致")
	}
	return plaintext, nil
}

// HashPassword 使用 Argon2id 计算安全的密码哈希。
func HashPassword(password string) (string, error) {
	if len(password) < 8 {
		return "", errors.New("管理员密码长度不能少于 8 位")
	}
	if len(password) > 128 {
		return "", errors.New("管理员密码长度不能超过 128 位")
	}
	salt := make([]byte, argonSaltLen)
	if _, err := io.ReadFull(rand.Reader, salt); err != nil {
		return "", fmt.Errorf("生成密码盐失败: %w", err)
	}
	sum := argon2.IDKey([]byte(password), salt, argonIterations, argonMemory, argonParallelism, argonKeyLen)
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version,
		argonMemory,
		argonIterations,
		argonParallelism,
		base64.RawStdEncoding.EncodeToString(salt),
		base64.RawStdEncoding.EncodeToString(sum),
	), nil
}

// VerifyPassword 使用恒定时间比较校验明文密码与 Argon2id 哈希。
func VerifyPassword(password, encoded string) bool {
	parts := strings.Split(encoded, "$")
	if len(parts) != 6 || parts[1] != "argon2id" {
		return false
	}
	var memory uint32
	var iterations uint32
	var parallelism uint8
	for _, field := range strings.Split(parts[3], ",") {
		kv := strings.SplitN(field, "=", 2)
		if len(kv) != 2 {
			return false
		}
		val, err := strconv.ParseUint(kv[1], 10, 32)
		if err != nil {
			return false
		}
		switch kv[0] {
		case "m":
			memory = uint32(val)
		case "t":
			iterations = uint32(val)
		case "p":
			parallelism = uint8(val)
		}
	}
	if memory == 0 || iterations == 0 || parallelism == 0 {
		return false
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil {
		return false
	}
	expected, err := base64.RawStdEncoding.DecodeString(parts[5])
	if err != nil || len(expected) == 0 {
		return false
	}
	actual := argon2.IDKey([]byte(password), salt, iterations, memory, parallelism, uint32(len(expected)))
	return subtle.ConstantTimeCompare(actual, expected) == 1
}

// NewToken 生成 32 字节密码学随机十六进制令牌。
func NewToken() (string, error) {
	buf := make([]byte, 32)
	if _, err := io.ReadFull(rand.Reader, buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}

// NewID 生成 16 字节随机十六进制业务标识。
func NewID() string {
	buf := make([]byte, 16)
	if _, err := io.ReadFull(rand.Reader, buf); err != nil {
		panic("无法生成随机标识: " + err.Error())
	}
	return hex.EncodeToString(buf)
}

// SHA256Hex 返回输入字符串的十六进制 SHA-256 摘要。
func SHA256Hex(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

// MaskAccount 对手机号或账号做脱敏展示，不暴露完整账号信息。
func MaskAccount(raw string) string {
	s := strings.TrimSpace(raw)
	runes := []rune(s)
	n := len(runes)
	if n <= 3 {
		return strings.Repeat("*", n)
	}
	if n <= 6 {
		return string(runes[:1]) + strings.Repeat("*", n-2) + string(runes[n-1:])
	}
	return string(runes[:3]) + strings.Repeat("*", n-6) + string(runes[n-3:])
}
