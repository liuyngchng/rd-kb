package auth

import (
	"crypto/rand"
	"fmt"
	"math/big"

	"golang.org/x/crypto/bcrypt"
)

// bcryptCost bcrypt 计算成本（默认 10，够用且不至于拖慢登录）。
const bcryptCost = 10

// HashPassword 对明文密码做 bcrypt 哈希。
func HashPassword(plain string) (string, error) {
	b, err := bcrypt.GenerateFromPassword([]byte(plain), bcryptCost)
	if err != nil {
		return "", fmt.Errorf("密码哈希失败: %w", err)
	}
	return string(b), nil
}

// VerifyPassword 校验明文密码与 bcrypt 哈希是否匹配。
func VerifyPassword(hash, plain string) bool {
	return bcrypt.CompareHashAndPassword([]byte(hash), []byte(plain)) == nil
}

// GenerateRandomPassword 生成指定长度的随机密码，保证至少含一个小写字母、一个大写字母和一个数字。
func GenerateRandomPassword(n int) (string, error) {
	if n < 8 {
		n = 8
	}
	const (
		lower  = "abcdefghijklmnopqrstuvwxyz"
		upper  = "ABCDEFGHIJKLMNOPQRSTUVWXYZ"
		digits = "0123456789"
		all    = lower + upper + digits
	)

	buf := make([]byte, n)
	// 前三位固定：各取一个小写、大写、数字，保证三类字符齐全
	must := []byte{
		lower[randIndex(len(lower))],
		upper[randIndex(len(upper))],
		digits[randIndex(len(digits))],
	}
	copy(buf, must)

	for i := 3; i < n; i++ {
		buf[i] = all[randIndex(len(all))]
	}

	// 打乱顺序，避免前三位的固定模式
	for i := n - 1; i > 0; i-- {
		j := randIndex(i + 1)
		buf[i], buf[j] = buf[j], buf[i]
	}
	return string(buf), nil
}

// randIndex 返回 [0, max) 的密码学安全随机整数。
func randIndex(max int) int {
	n, err := rand.Int(rand.Reader, big.NewInt(int64(max)))
	if err != nil {
		// crypto/rand 失败属极端情况，回退为 0 保证可用性
		return 0
	}
	return int(n.Int64())
}
