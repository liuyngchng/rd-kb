package auth

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"fmt"
)

// EncryptKey 用 AES-256-GCM 加密 API Key 明文，返回 base64(nonce || ciphertext)。
// key 必须为 32 字节（AES-256）。
func EncryptKey(plaintext string, key []byte) (string, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", fmt.Errorf("创建 AES 加密器失败: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", fmt.Errorf("创建 GCM 失败: %w", err)
	}

	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", fmt.Errorf("生成 nonce 失败: %w", err)
	}

	sealed := gcm.Seal(nonce, nonce, []byte(plaintext), nil)
	return base64.RawStdEncoding.EncodeToString(sealed), nil
}

// DecryptKey 解密 EncryptKey 产生的密文，返回明文。
func DecryptKey(encoded string, key []byte) (string, error) {
	raw, err := base64.RawStdEncoding.DecodeString(encoded)
	if err != nil {
		return "", fmt.Errorf("密文 base64 解码失败: %w", err)
	}

	block, err := aes.NewCipher(key)
	if err != nil {
		return "", fmt.Errorf("创建 AES 解密器失败: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", fmt.Errorf("创建 GCM 失败: %w", err)
	}

	nonceSize := gcm.NonceSize()
	if len(raw) < nonceSize {
		return "", fmt.Errorf("密文长度非法")
	}
	nonce, ciphertext := raw[:nonceSize], raw[nonceSize:]

	plain, err := gcm.Open(nil, nonce, ciphertext, nil)
	if err != nil {
		return "", fmt.Errorf("解密失败（密钥不匹配或数据损坏）: %w", err)
	}
	return string(plain), nil
}

// NewEncryptionKey 生成 32 字节随机加密密钥（hex 编码，64 字符）。
func NewEncryptionKey() (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("生成加密密钥失败: %w", err)
	}
	return hex.EncodeToString(buf), nil
}

// DecodeEncryptionKey 将 cfg.yml 中的 hex 密钥解码为 32 字节，并校验长度。
func DecodeEncryptionKey(hexKey string) ([]byte, error) {
	raw, err := hex.DecodeString(hexKey)
	if err != nil {
		return nil, fmt.Errorf("auth.encryption_key 不是合法十六进制: %w", err)
	}
	if len(raw) != 32 {
		return nil, fmt.Errorf("auth.encryption_key 必须为 32 字节（64 位十六进制），当前 %d 字节", len(raw))
	}
	return raw, nil
}
