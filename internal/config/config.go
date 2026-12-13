package config

import (
	"fmt"
	"os"
	"path/filepath"

	"rd-kb/internal/model"

	"gopkg.in/yaml.v3"
)

// Load 从 YAML 文件加载配置并填充默认值。
// 若 path 含父目录（如 data/cfg.yml），自动创建父目录，便于首次启动。
func Load(path string) (*model.Config, error) {
	if dir := filepath.Dir(path); dir != "." && dir != "" {
		if err := os.MkdirAll(dir, 0755); err != nil {
			return nil, fmt.Errorf("创建配置目录失败: %w", err)
		}
	}

	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("读取配置文件 %s 失败: %w", path, err)
	}

	var cfg model.Config
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return nil, fmt.Errorf("解析配置文件失败: %w", err)
	}

	if cfg.Server.Port == 0 {
		cfg.Server.Port = 20004
	}
	if cfg.KB.ChunkSize == 0 {
		cfg.KB.ChunkSize = 300
	}
	if cfg.KB.ChunkOverlap == 0 {
		cfg.KB.ChunkOverlap = 80
	}
	if cfg.KB.TopK == 0 {
		cfg.KB.TopK = 3
	}
	if cfg.KB.ScoreThreshold == 0 {
		cfg.KB.ScoreThreshold = 0.1
	}
	if cfg.Vector.Backend == "" {
		cfg.Vector.Backend = "local"
	}
	if cfg.Store.Backend == "" {
		cfg.Store.Backend = "sqlite"
	}

	return &cfg, nil
}
