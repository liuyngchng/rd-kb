// Command admin 提供 rd-kb 的运维命令：签发 / 吊销 / 列出用户 API Key。
//
// 它直接打开与主服务相同的元数据存储（cfg.yml 的 store 配置），因此本地 SQLite
// 与云端 MySQL 均可使用。API Key 明文只在签发时输出一次，数据库只存 sha256 哈希。
//
// 用法:
//
//	rd-kb-admin keygen  -uid alice -name workbuddy
//	rd-kb-admin list    -uid alice
//	rd-kb-admin revoke  -id 1 -uid alice
//
// 配置文件路径由 RD_KB_CFG 指定，默认 data/cfg.yml。
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"time"

	"rd-kb/internal/auth"
	"rd-kb/internal/config"
	"rd-kb/internal/model"
	"rd-kb/internal/store"
)

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(1)
	}

	cfgPath := os.Getenv("RD_KB_CFG")
	if cfgPath == "" {
		cfgPath = "data/cfg.yml"
	}

	metaStore, encKey, err := openStore(cfgPath)
	if err != nil {
		fatal("打开存储失败", err)
	}
	defer metaStore.Close()

	cmd := os.Args[1]
	args := parseArgs(os.Args[2:])

	switch cmd {
	case "keygen":
		runKeygen(metaStore, encKey, args)
	case "list":
		runList(metaStore, args)
	case "revoke":
		runRevoke(metaStore, args)
	case "user":
		runUser(metaStore, args)
	case "-h", "--help", "help":
		usage()
	default:
		fmt.Fprintf(os.Stderr, "未知命令: %s\n\n", cmd)
		usage()
		os.Exit(1)
	}
}

func usage() {
	fmt.Print(`rd-kb-admin 运维命令

用法:
  rd-kb-admin keygen  -uid <uid> [-name <备注>] [-admin]
  rd-kb-admin list    -uid <uid>
  rd-kb-admin revoke  -id <key_id> -uid <uid>
  rd-kb-admin user reset -username <用户名> [-password <新密码>]

说明:
  -admin   签发管理员 key（可建库/删库/上传）；默认签发普通 key（只能检索）
  user reset  重置用户密码并重新要求首次登录改密；不指定 -password 则自动生成随机密码

配置:
  通过 RD_KB_CFG 指定 cfg.yml（默认 ./data/cfg.yml），
  直接读写与主服务相同的元数据存储。
`)
}

// openStore 根据 cfg.yml 打开元数据存储，并返回 API Key 加密密钥。
func openStore(cfgPath string) (store.MetaStore, []byte, error) {
	cfg, err := config.Load(cfgPath)
	if err != nil {
		return nil, nil, err
	}

	// 解析加密密钥：优先用配置，没有则自动生成（仅本次进程有效）。
	encKey, err := resolveEncKey(cfg.Auth.EncryptionKey)
	if err != nil {
		return nil, nil, err
	}

	switch cfg.Store.Backend {
	case "mysql":
		if cfg.MySQL.DSN == "" {
			return nil, nil, fmt.Errorf("store.backend=mysql 但 mysql.dsn 为空")
		}
		ms, err := store.NewMySQLStore(cfg.MySQL.DSN)
		if err != nil {
			return nil, nil, err
		}
		return ms, encKey, nil
	default:
		ss, err := store.NewSQLiteStore("data/cfg.db")
		if err != nil {
			return nil, nil, err
		}
		return ss, encKey, nil
	}
}

// resolveEncKey 从配置解析加密密钥；为空则生成临时密钥（会警告，仅本次进程有效）。
func resolveEncKey(hexKey string) ([]byte, error) {
	if hexKey != "" {
		return auth.DecodeEncryptionKey(hexKey)
	}
	k, err := auth.NewEncryptionKey()
	if err != nil {
		return nil, err
	}
	fmt.Fprintln(os.Stderr, "警告: 未配置 auth.encryption_key，本次使用临时密钥；请写入 cfg.yml 持久化")
	return auth.DecodeEncryptionKey(k)
}

// parseArgs 将 -flag value 形式的参数解析为 map。
func parseArgs(argv []string) map[string]string {
	m := map[string]string{}
	for i := 0; i < len(argv); i++ {
		a := argv[i]
		if len(a) > 2 && a[0] == '-' {
			key := a[1:]
			if i+1 < len(argv) {
				m[key] = argv[i+1]
				i++
			} else {
				m[key] = "true"
			}
		}
	}
	return m
}

func runKeygen(metaStore store.MetaStore, encKey []byte, args map[string]string) {
	uid := args["uid"]
	if uid == "" {
		fatal("缺少 -uid", nil)
	}
	name := args["name"]
	isAdmin := args["admin"] == "true" || args["admin"] == "1"

	plain, hash, err := auth.GenerateKey()
	if err != nil {
		fatal("生成 key 失败", err)
	}

	encrypted, err := auth.EncryptKey(plain, encKey)
	if err != nil {
		fatal("加密 key 失败", err)
	}

	key := &model.APIKey{
		UID:          uid,
		Name:         name,
		KeyHash:      hash,
		KeyEncrypted: encrypted,
		KeyPrefix:    auth.Prefix(plain),
		IsAdmin:      isAdmin,
	}
	id, err := metaStore.CreateAPIKey(key)
	if err != nil {
		fatal("写入存储失败", err)
	}

	out := map[string]any{
		"id":         id,
		"uid":        uid,
		"name":       name,
		"is_admin":   isAdmin,
		"api_key":    plain,
		"note":       "已加密存储，可在网页控制台随时查看明文",
		"usage":      "Authorization: Bearer " + plain,
		"key_prefix": key.KeyPrefix,
	}
	printJSON(out)
}

func runList(metaStore store.MetaStore, args map[string]string) {
	uid := args["uid"]
	if uid == "" {
		fatal("缺少 -uid", nil)
	}
	keys, err := metaStore.ListAPIKeys(uid)
	if err != nil {
		fatal("查询失败", err)
	}
	if keys == nil {
		keys = []model.APIKey{}
	}
	printJSON(keys)
}

func runRevoke(metaStore store.MetaStore, args map[string]string) {
	uid := args["uid"]
	if uid == "" {
		fatal("缺少 -uid", nil)
	}
	id := parseInt(args["id"])
	if id == 0 {
		fatal("缺少有效的 -id", nil)
	}
	if err := metaStore.RevokeAPIKey(id, uid); err != nil {
		fatal("吊销失败", err)
	}
	fmt.Println("已吊销")
}

// runUser 处理 user 子命令。
func runUser(metaStore store.MetaStore, args map[string]string) {
	if len(os.Args) < 3 {
		fmt.Fprintln(os.Stderr, "用法: rd-kb-admin user reset -username <用户名> [-password <新密码>]")
		os.Exit(1)
	}
	sub := os.Args[2]
	switch sub {
	case "reset":
		runUserReset(metaStore, args)
	default:
		fmt.Fprintf(os.Stderr, "未知 user 子命令: %s\n", sub)
		os.Exit(1)
	}
}

// runUserReset 重置用户密码并重新要求首次登录改密。
func runUserReset(metaStore store.MetaStore, args map[string]string) {
	username := args["username"]
	if username == "" {
		fatal("缺少 -username", nil)
	}

	u, err := metaStore.GetUserByUsername(username)
	if err != nil {
		fatal("查询用户失败", err)
	}
	if u == nil {
		fatal("用户不存在: "+username, nil)
	}

	plain := args["password"]
	if plain == "" {
		plain, err = auth.GenerateRandomPassword(16)
		if err != nil {
			fatal("生成随机密码失败", err)
		}
	}

	hash, err := auth.HashPassword(plain)
	if err != nil {
		fatal("密码哈希失败", err)
	}
	now := time.Now()
	if err := metaStore.ResetUserPassword(u.ID, hash, now); err != nil {
		fatal("重置密码失败", err)
	}

	printJSON(map[string]any{
		"username":     username,
		"new_password": plain,
		"note":         "新密码仅显示这一次，用户下次登录需修改密码",
	})
}

func parseInt(s string) int64 {
	var n int64
	fmt.Sscanf(s, "%d", &n)
	return n
}

func fatal(msg string, err error) {
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s: %v\n", msg, err)
	} else {
		fmt.Fprintf(os.Stderr, "%s\n", msg)
	}
	os.Exit(1)
}

func printJSON(v any) {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		fatal("序列化失败", err)
	}
	fmt.Println(string(b))
}
