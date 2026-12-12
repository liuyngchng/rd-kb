package config

import (
	"fmt"
	"os"

	"rd-kb/internal/model"

	"gopkg.in/yaml.v3"
)

// Load 从 YAML 文件加载配置并填充默认值。
func Load(path string) (*model.Config, error) {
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
