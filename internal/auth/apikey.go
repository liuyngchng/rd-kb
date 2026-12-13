// Package auth 提供 API Key 的生成、哈希、校验，以及连接层身份（uid）的上下文传递。
//
// API Key 只在签发时返回一次明文，数据库只存 sha256 哈希；校验用恒定时间比较，
// 防止时序侧信道。身份（uid）由中间件解析后写入请求上下文，下游 handler 读取，
// 不暴露给模型层。
package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
)

// KeyPrefix API Key 明文前缀，便于人工识别（sk- 风格，与常见 API key 一致）。
const KeyPrefix = "sk-"

// uidContextKey 在请求上下文中携带连接层身份的 key。
const uidContextKey = "auth.uid"

// GenerateKey 生成一个新的 API Key 明文（如 sk-xxxx），返回 (明文, sha256 十六进制哈希)。
func GenerateKey() (plaintext, hash string, err error) {
	buf := make([]byte, 24)
	if _, err := rand.Read(buf); err != nil {
		return "", "", fmt.Errorf("生成随机 key 失败: %w", err)
	}
	plaintext = KeyPrefix + hex.EncodeToString(buf)
	return plaintext, Hash(plaintext), nil
}

// Hash 计算 API Key 明文的 sha256 十六进制哈希。
func Hash(plaintext string) string {
	sum := sha256.Sum256([]byte(plaintext))
	return hex.EncodeToString(sum[:])
}

// Equal 恒定时间比较明文 key 与存储的哈希。
func Equal(plaintext, hash string) bool {
	if plaintext == "" || hash == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(Hash(plaintext)), []byte(hash)) == 1
}

// Prefix 返回明文 key 的展示前缀（前 12 个字符），用于列表展示。
func Prefix(plaintext string) string {
	if len(plaintext) <= 12 {
		return plaintext
	}
	return plaintext[:12]
}
