package config

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

type Config struct {
	Telegram TelegramConfig `yaml:"telegram"`
	ACL      ACLConfig      `yaml:"acl"`
	Limits   LimitsConfig   `yaml:"limits"`
	Logging  LoggingConfig  `yaml:"logging"`
}

type TelegramConfig struct {
	AppID       int    `yaml:"app_id"`
	APIHash     string `yaml:"api_hash"`
	SessionPath string `yaml:"session_path"`
}

type ACLConfig struct {
	FolderIDs []int      `yaml:"folder_ids"`
	Chats     []ChatRule `yaml:"chats"`
}

type ChatRule struct {
	Match       string       `yaml:"match"`
	Permissions []Permission `yaml:"permissions"`
}

type Permission string

const (
	PermRead Permission = "read"
)

type LimitsConfig struct {
	MaxMessagesPerRequest int        `yaml:"max_messages_per_request"`
	MaxDialogsPerRequest  int        `yaml:"max_dialogs_per_request"`
	Rate                  RateConfig `yaml:"rate"`
}

type RateConfig struct {
	RequestsPerSecond float64 `yaml:"requests_per_second"`
	Burst             int     `yaml:"burst"`
}

type LoggingConfig struct {
	Level string `yaml:"level"`
	File  string `yaml:"file"`
}

// LoadTelegram loads only the telegram section from config.
// Used by the auth command which doesn't need ACL or other settings.
func LoadTelegram(path string) (*TelegramConfig, error) {
	data, err := readPrivateConfig(path)
	if err != nil {
		return nil, fmt.Errorf("read config: %w", err)
	}

	expanded := os.ExpandEnv(string(data))

	var cfg Config
	if err := decodeStrict([]byte(expanded), &cfg); err != nil {
		return nil, fmt.Errorf("parse config: %w", err)
	}

	if cfg.Telegram.SessionPath == "" {
		home, _ := os.UserHomeDir()
		cfg.Telegram.SessionPath = home + "/.config/mcp-telegram/session.json"
	} else {
		cfg.Telegram.SessionPath = expandTilde(cfg.Telegram.SessionPath)
	}

	if cfg.Telegram.AppID == 0 {
		return nil, fmt.Errorf("telegram.app_id is required")
	}
	if cfg.Telegram.APIHash == "" {
		return nil, fmt.Errorf("telegram.api_hash is required")
	}

	return &cfg.Telegram, nil
}

func Load(path string) (*Config, error) {
	data, err := readPrivateConfig(path)
	if err != nil {
		return nil, fmt.Errorf("read config: %w", err)
	}

	expanded := os.ExpandEnv(string(data))

	var cfg Config
	if err := decodeStrict([]byte(expanded), &cfg); err != nil {
		return nil, fmt.Errorf("parse config: %w", err)
	}

	applyDefaults(&cfg)

	if err := validate(&cfg); err != nil {
		return nil, fmt.Errorf("validate config: %w", err)
	}

	return &cfg, nil
}

func applyDefaults(cfg *Config) {
	if cfg.Telegram.SessionPath == "" {
		home, _ := os.UserHomeDir()
		cfg.Telegram.SessionPath = home + "/.config/mcp-telegram/session.json"
	} else {
		cfg.Telegram.SessionPath = expandTilde(cfg.Telegram.SessionPath)
	}
	if cfg.Limits.MaxMessagesPerRequest == 0 {
		cfg.Limits.MaxMessagesPerRequest = 50
	}
	if cfg.Limits.MaxDialogsPerRequest == 0 {
		cfg.Limits.MaxDialogsPerRequest = 100
	}
	if cfg.Limits.Rate.RequestsPerSecond == 0 {
		cfg.Limits.Rate.RequestsPerSecond = 2.0
	}
	if cfg.Limits.Rate.Burst == 0 {
		cfg.Limits.Rate.Burst = 3
	}
	if cfg.Logging.Level == "" {
		cfg.Logging.Level = "info"
	}
}

var validPermissions = map[Permission]bool{
	PermRead: true,
}

var validLogLevels = map[string]bool{
	"debug": true,
	"info":  true,
	"warn":  true,
	"error": true,
}

func validate(cfg *Config) error {
	if cfg.Telegram.AppID == 0 {
		return fmt.Errorf("telegram.app_id is required")
	}
	if cfg.Telegram.APIHash == "" {
		return fmt.Errorf("telegram.api_hash is required")
	}
	if len(cfg.ACL.Chats) == 0 && len(cfg.ACL.FolderIDs) == 0 {
		return fmt.Errorf("acl must contain at least one numeric chat rule or folder ID")
	}
	seenFolders := make(map[int]struct{}, len(cfg.ACL.FolderIDs))
	for i, id := range cfg.ACL.FolderIDs {
		if id <= 0 {
			return fmt.Errorf("acl.folder_ids[%d] must be a positive Telegram folder ID", i)
		}
		if _, exists := seenFolders[id]; exists {
			return fmt.Errorf("acl.folder_ids[%d]: duplicate folder ID %d", i, id)
		}
		seenFolders[id] = struct{}{}
	}
	for i, rule := range cfg.ACL.Chats {
		if rule.Match == "" {
			return fmt.Errorf("acl.chats[%d].match is required", i)
		}
		if !isValidMatch(rule.Match) {
			return fmt.Errorf("acl.chats[%d].match %q: must be user:/chat:/channel: followed by a positive numeric ID", i, rule.Match)
		}
		if len(rule.Permissions) == 0 {
			return fmt.Errorf("acl.chats[%d].permissions must not be empty", i)
		}
		for _, p := range rule.Permissions {
			if !validPermissions[p] {
				return fmt.Errorf("acl.chats[%d].permissions: unknown permission %q", i, p)
			}
		}
	}
	if !validLogLevels[cfg.Logging.Level] {
		return fmt.Errorf("logging.level %q is invalid, must be one of: debug, info, warn, error", cfg.Logging.Level)
	}
	if cfg.Limits.MaxMessagesPerRequest < 0 {
		return fmt.Errorf("limits.max_messages_per_request must be positive")
	}
	if cfg.Limits.MaxDialogsPerRequest < 0 {
		return fmt.Errorf("limits.max_dialogs_per_request must be positive")
	}
	if cfg.Limits.Rate.RequestsPerSecond <= 0 {
		return fmt.Errorf("limits.rate.requests_per_second must be positive")
	}
	if cfg.Limits.Rate.Burst <= 0 {
		return fmt.Errorf("limits.rate.burst must be positive")
	}
	return nil
}

func expandTilde(path string) string {
	if strings.HasPrefix(path, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return path
		}
		return home + path[1:]
	}
	return path
}

func isValidMatch(m string) bool {
	for _, prefix := range []string{"user:", "chat:", "channel:"} {
		if strings.HasPrefix(m, prefix) {
			id, err := strconv.ParseInt(m[len(prefix):], 10, 64)
			return err == nil && id > 0
		}
	}
	return false
}

func readPrivateConfig(path string) ([]byte, error) {
	parent, err := os.Lstat(filepath.Dir(path))
	if err != nil {
		return nil, fmt.Errorf("inspect config directory: %w", err)
	}
	if parent.Mode()&os.ModeSymlink != 0 || !parent.IsDir() {
		return nil, fmt.Errorf("config directory must be a real directory, not a symlink")
	}
	if parent.Mode().Perm()&0077 != 0 {
		return nil, fmt.Errorf("config directory permissions must be 0700 or stricter (current: %04o)", parent.Mode().Perm())
	}
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return nil, fmt.Errorf("config must be a regular file, not a symlink")
	}
	if info.Mode().Perm()&0077 != 0 {
		return nil, fmt.Errorf("config permissions must be 0600 or stricter (current: %04o)", info.Mode().Perm())
	}
	// #nosec G304 -- the operator explicitly selects this path; the private
	// parent directory, regular-file type, mode, and symlink status are checked.
	return os.ReadFile(path)
}

// PrepareSessionPath creates or tightens the dedicated session directory and
// rejects symlinks or non-regular existing session files.
func PrepareSessionPath(path string) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return fmt.Errorf("create session directory: %w", err)
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return fmt.Errorf("inspect session directory: %w", err)
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return fmt.Errorf("session directory must be a real directory, not a symlink")
	}
	// #nosec G302 -- 0700 is the required owner-only directory mode.
	if err := os.Chmod(dir, 0700); err != nil {
		return fmt.Errorf("secure session directory: %w", err)
	}
	info, err = os.Lstat(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("inspect session file: %w", err)
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return fmt.Errorf("session path must be a regular file, not a symlink")
	}
	if err := os.Chmod(path, 0600); err != nil {
		return fmt.Errorf("secure session file: %w", err)
	}
	return nil
}

func decodeStrict(data []byte, dst any) error {
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	decoder.KnownFields(true)
	return decoder.Decode(dst)
}
