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
	Media    MediaConfig    `yaml:"media"`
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

type MediaConfig struct {
	Enabled                  bool     `yaml:"enabled"`
	MaxDownloadBytes         int64    `yaml:"max_download_bytes"`
	AllowedMIMETypes         []string `yaml:"allowed_mime_types"`
	AllowDiskWrite           bool     `yaml:"allow_disk_write"`
	MaxExplicitDownloadBytes int64    `yaml:"max_explicit_download_bytes"`
	AllowedDownloadDirs      []string `yaml:"allowed_download_dirs"`
}

const HardMaxDownloadBytes int64 = 25 * 1024 * 1024
const HardMaxExplicitDownloadBytes int64 = 4 * 1024 * 1024 * 1024

var DefaultAllowedMIMETypes = []string{
	"image/jpeg",
	"image/png",
	"image/webp",
	"image/gif",
	"image/heic",
	"application/pdf",
	"text/plain",
	"text/csv",
	"application/json",
	"application/zip",
	"application/x-7z-compressed",
	"application/vnd.rar",
	"application/msword",
	"application/vnd.ms-excel",
	"application/vnd.ms-powerpoint",
	"application/vnd.openxmlformats-officedocument.wordprocessingml.document",
	"application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
	"application/vnd.openxmlformats-officedocument.presentationml.presentation",
	"audio/mpeg",
	"audio/ogg",
	"audio/mp4",
	"audio/wav",
	"video/mp4",
	"video/webm",
	"video/quicktime",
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
	if cfg.Media.Enabled {
		if cfg.Media.MaxDownloadBytes == 0 {
			cfg.Media.MaxDownloadBytes = 10 * 1024 * 1024
		}
		if len(cfg.Media.AllowedMIMETypes) == 0 {
			cfg.Media.AllowedMIMETypes = append([]string(nil), DefaultAllowedMIMETypes...)
		}
		if cfg.Media.AllowDiskWrite && cfg.Media.MaxExplicitDownloadBytes == 0 {
			cfg.Media.MaxExplicitDownloadBytes = 2 * 1024 * 1024 * 1024
		}
		for i, dir := range cfg.Media.AllowedDownloadDirs {
			cfg.Media.AllowedDownloadDirs[i] = expandTilde(dir)
		}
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
	if cfg.Media.Enabled {
		if cfg.Media.MaxDownloadBytes <= 0 || cfg.Media.MaxDownloadBytes > HardMaxDownloadBytes {
			return fmt.Errorf("media.max_download_bytes must be between 1 and %d", HardMaxDownloadBytes)
		}
		if len(cfg.Media.AllowedMIMETypes) == 0 {
			return fmt.Errorf("media.allowed_mime_types must not be empty")
		}
		for i, mimeType := range cfg.Media.AllowedMIMETypes {
			if !isSafeMIMEPattern(mimeType) {
				return fmt.Errorf("media.allowed_mime_types[%d] %q is not an exact lowercase MIME type", i, mimeType)
			}
		}
		if cfg.Media.AllowDiskWrite {
			if cfg.Media.MaxExplicitDownloadBytes < cfg.Media.MaxDownloadBytes || cfg.Media.MaxExplicitDownloadBytes > HardMaxExplicitDownloadBytes {
				return fmt.Errorf("media.max_explicit_download_bytes must be between max_download_bytes and %d", HardMaxExplicitDownloadBytes)
			}
			if len(cfg.Media.AllowedDownloadDirs) == 0 {
				return fmt.Errorf("media.allowed_download_dirs must not be empty when disk writes are enabled")
			}
			home, _ := os.UserHomeDir()
			for i, dir := range cfg.Media.AllowedDownloadDirs {
				clean := filepath.Clean(dir)
				if !filepath.IsAbs(clean) || clean == string(filepath.Separator) || clean == filepath.Clean(home) {
					return fmt.Errorf("media.allowed_download_dirs[%d] must be an absolute narrow subdirectory, not root or the home directory", i)
				}
			}
		}
	}
	return nil
}

func isSafeMIMEPattern(value string) bool {
	if value == "" || value != strings.ToLower(value) || strings.Count(value, "/") != 1 {
		return false
	}
	for _, r := range value {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || strings.ContainsRune("!#$&^_.+-/", r) {
			continue
		}
		return false
	}
	return true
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
