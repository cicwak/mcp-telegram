package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeConfig(t *testing.T, body string, mode os.FileMode) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(path, []byte(body), mode); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestLoadNumericAndFolderACL(t *testing.T) {
	path := writeConfig(t, `
telegram:
  app_id: 12345
  api_hash: abc123
acl:
  folder_ids: [2]
  chats:
    - match: "channel:42"
      permissions: [read]
`, 0600)
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.ACL.FolderIDs) != 1 || cfg.ACL.FolderIDs[0] != 2 || cfg.ACL.Chats[0].Match != "channel:42" {
		t.Fatalf("unexpected ACL: %+v", cfg.ACL)
	}
	if cfg.Limits.MaxMessagesPerRequest != 50 || cfg.Limits.MaxDialogsPerRequest != 100 {
		t.Fatal("defaults were not applied")
	}
}

func TestLoadFolderOnlyACL(t *testing.T) {
	path := writeConfig(t, "telegram:\n  app_id: 1\n  api_hash: x\nacl:\n  folder_ids: [3]\n", 0600)
	if _, err := Load(path); err != nil {
		t.Fatal(err)
	}
}

func TestLoadRejectsUnsafeACLAndRemovedMedia(t *testing.T) {
	for name, body := range map[string]string{
		"username":         "acl:\n  chats:\n    - match: '@alice'\n      permissions: [read]\n",
		"write permission": "acl:\n  chats:\n    - match: 'user:1'\n      permissions: [send]\n",
		"media":            "acl:\n  folder_ids: [1]\nmedia:\n  download: [photo]\n",
		"empty ACL":        "acl: {}\n",
	} {
		t.Run(name, func(t *testing.T) {
			path := writeConfig(t, "telegram:\n  app_id: 1\n  api_hash: x\n"+body, 0600)
			if _, err := Load(path); err == nil {
				t.Fatal("expected rejection")
			}
		})
	}
}

func TestLoadRejectsLoosePermissionsAndSymlink(t *testing.T) {
	path := writeConfig(t, "telegram:\n  app_id: 1\n  api_hash: x\nacl:\n  folder_ids: [1]\n", 0644)
	if _, err := Load(path); err == nil || !strings.Contains(err.Error(), "0600") {
		t.Fatalf("expected file mode rejection, got %v", err)
	}
	if err := os.Chmod(path, 0600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(filepath.Dir(path), "link.yaml")
	if err := os.Symlink(path, link); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(link); err == nil {
		t.Fatal("expected symlink rejection")
	}
}

func TestPrepareSessionPath(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "private")
	path := filepath.Join(dir, "session.json")
	if err := PrepareSessionPath(path); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(dir)
	if err != nil || info.Mode().Perm() != 0700 {
		t.Fatalf("session dir mode: %v %v", info, err)
	}
	if err := os.WriteFile(path, []byte("{}"), 0666); err != nil {
		t.Fatal(err)
	}
	if err := PrepareSessionPath(path); err != nil {
		t.Fatal(err)
	}
	info, err = os.Stat(path)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("session file mode: %v %v", info, err)
	}
}

func TestLoadMediaDefaultsAndDiskWritePolicy(t *testing.T) {
	allowed := filepath.Join(t.TempDir(), "projects")
	path := writeConfig(t, "telegram:\n  app_id: 1\n  api_hash: x\nacl:\n  folder_ids: [1]\nmedia:\n  enabled: true\n  allow_disk_write: true\n  allowed_download_dirs:\n    - "+allowed+"\n", 0600)
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Media.MaxDownloadBytes != 10*1024*1024 {
		t.Fatalf("unexpected default download limit: %d", cfg.Media.MaxDownloadBytes)
	}
	if cfg.Media.MaxExplicitDownloadBytes != 2*1024*1024*1024 {
		t.Fatalf("unexpected explicit limit: %d", cfg.Media.MaxExplicitDownloadBytes)
	}
	if len(cfg.Media.AllowedMIMETypes) == 0 {
		t.Fatal("default MIME allowlist was not applied")
	}
}

func TestLoadRejectsBroadOrUnboundedMediaPolicy(t *testing.T) {
	for name, media := range map[string]string{
		"root directory":          "enabled: true\n  allow_disk_write: true\n  allowed_download_dirs: ['/']\n",
		"wildcard mime":           "enabled: true\n  allowed_mime_types: ['image/*']\n",
		"memory limit too high":   "enabled: true\n  max_download_bytes: 26214401\n",
		"explicit limit too high": "enabled: true\n  allow_disk_write: true\n  max_explicit_download_bytes: 4294967297\n  allowed_download_dirs: ['/tmp/project']\n",
	} {
		t.Run(name, func(t *testing.T) {
			body := "telegram:\n  app_id: 1\n  api_hash: x\nacl:\n  folder_ids: [1]\nmedia:\n  " + media
			if _, err := Load(writeConfig(t, body, 0600)); err == nil {
				t.Fatal("expected policy rejection")
			}
		})
	}
}
