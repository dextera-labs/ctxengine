// Package config provides configuration loading from TOML.
package config

import (
	"fmt"
	"os"

	"github.com/BurntSushi/toml"
)

// Config is the root configuration structure.
type Config struct {
	Server  ServerConfig  `toml:"server"`
	FAISS   FAISSConfig   `toml:"faiss"`
	Index   IndexConfig   `toml:"index"`
	Logging LoggingConfig `toml:"logging"`
	Metrics MetricsConfig `toml:"metrics"`
}

// ServerConfig defines the main HTTP server settings.
type ServerConfig struct {
	Host                  string `toml:"host"`
	Port                  int    `toml:"port"`
	ReadTimeoutMs         int    `toml:"read_timeout_ms"`
	WriteTimeoutMs        int    `toml:"write_timeout_ms"`
	MaxConcurrentRequests int    `toml:"max_concurrent_requests"`
}

// FAISSConfig defines connection settings for the FAISS service.
type FAISSConfig struct {
	Host             string `toml:"host"`
	Port             int    `toml:"port"`
	ConnectTimeoutMs int    `toml:"connect_timeout_ms"`
	RequestTimeoutMs int    `toml:"request_timeout_ms"`
	MaxRetries       int    `toml:"max_retries"`
	RetryBackoffMs   int    `toml:"retry_backoff_ms"`
}

// IndexConfig defines FAISS index parameters.
type IndexConfig struct {
	Dimension int    `toml:"dimension"`
	Metric    string `toml:"metric"`
	NList     int    `toml:"nlist"`
	NProbe    int    `toml:"nprobe"`
	UseGPU    bool   `toml:"use_gpu"`
	GPUDevice int    `toml:"gpu_device"`
}

// LoggingConfig defines logging settings.
type LoggingConfig struct {
	Level  string `toml:"level"`
	Format string `toml:"format"`
}

// MetricsConfig defines Prometheus metrics settings.
type MetricsConfig struct {
	Enabled bool   `toml:"enabled"`
	Port    int    `toml:"port"`
	Path    string `toml:"path"`
}

// Addr returns the server address in host:port format.
func (c *ServerConfig) Addr() string {
	return fmt.Sprintf("%s:%d", c.Host, c.Port)
}

// Addr returns the FAISS service address in host:port format.
func (c *FAISSConfig) Addr() string {
	return fmt.Sprintf("http://%s:%d", c.Host, c.Port)
}

// Load reads configuration from the specified TOML file.
func Load(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read config file: %w", err)
	}

	var cfg Config
	if err := toml.Unmarshal(data, &cfg); err != nil {
		return nil, fmt.Errorf("parse config: %w", err)
	}

	return &cfg, nil
}

// MustLoad loads configuration or panics.
func MustLoad(path string) *Config {
	cfg, err := Load(path)
	if err != nil {
		panic(fmt.Sprintf("failed to load config: %v", err))
	}
	return cfg
}
