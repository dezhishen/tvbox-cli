package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dezhishen/tvbox-cli/adb"
)

func TestParseADBConfigGroup(t *testing.T) {
	cfg, err := parseConfig("host: 192.168.1.10\njson: true\nadb:\n  enabled: true\n  path: /opt/adb\n  host: 192.168.1.10\n  port: 5556\n  serial: tv-1\n  timeout: 15s\n  wait: 1s\nversion: 5.9.0\n")
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.ADBSet || !cfg.ADB.EnabledSet || !cfg.ADB.Enabled {
		t.Fatalf("adb enabled not parsed: %+v", cfg.ADB)
	}
	if cfg.ADB.Path != "/opt/adb" || cfg.ADB.Host != "192.168.1.10" || cfg.ADB.Port != 5556 {
		t.Fatalf("unexpected adb config: %+v", cfg.ADB)
	}
	if cfg.ADB.Serial != "tv-1" || cfg.ADB.Timeout != 15*time.Second || cfg.ADB.Wait != time.Second {
		t.Fatalf("unexpected adb config: %+v", cfg.ADB)
	}
	if cfg.Host != "192.168.1.10" || !cfg.JSONSet || !cfg.JSON || cfg.Version != "5.9.0" {
		t.Fatalf("top-level config lost after adb block: %+v", cfg)
	}
}

func TestParseADBFlatKeys(t *testing.T) {
	cfg, err := parseConfig("adb.enabled: true\nadb.path: ~/adb/adb\nadb.port: 5555\n")
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.ADBSet || !cfg.ADB.Enabled || cfg.ADB.Path != "~/adb/adb" {
		t.Fatalf("unexpected adb config: %+v", cfg.ADB)
	}
}

func TestParseADBUnknownKey(t *testing.T) {
	if _, err := parseConfig("adb:\n  enabled: true\n  nope: 1\n"); err == nil {
		t.Fatal("unknown adb key should fail")
	}
}

func TestUpdateChannelConfig(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("TVBOX_HOST", "")
	t.Setenv("TVCTL_UPDATE_CHANNEL", "")
	configDir := filepath.Join(home, "tvbox-cli")
	if err := os.MkdirAll(configDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(configDir, "config.yaml"), []byte("update_channel: preview\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	resolved, err := resolveSettings(globals{})
	if err != nil {
		t.Fatal(err)
	}
	if resolved.UpdateChannel != updateChannelPreview {
		t.Fatalf("channel = %q, want preview", resolved.UpdateChannel)
	}

	t.Setenv("TVCTL_UPDATE_CHANNEL", "stable")
	resolved, err = resolveSettings(globals{})
	if err != nil {
		t.Fatal(err)
	}
	if resolved.UpdateChannel != updateChannelStable {
		t.Fatalf("env channel = %q, want stable", resolved.UpdateChannel)
	}
}

func TestSaveADBConfigPreservesTopLevel(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	initial := "host: 192.168.1.10\njson: true\n\nadb:\n  enabled: false\n  path: old\n\nversion: 5.9.0\n"
	if err := os.WriteFile(path, []byte(initial), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := adb.Config{
		Enabled: true,
		Path:    "/opt/adb",
		Host:    "192.168.1.10",
		Port:    5555,
		Serial:  "",
		Timeout: 10 * time.Second,
		Wait:    800 * time.Millisecond,
	}
	if err := saveADBConfig(path, cfg); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	content := string(data)
	if !strings.Contains(content, "host: 192.168.1.10") || !strings.Contains(content, "version: 5.9.0") {
		t.Fatalf("top-level keys lost:\n%s", content)
	}
	if strings.Contains(content, "path: old") {
		t.Fatalf("old adb block was not replaced:\n%s", content)
	}

	loaded, err := loadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	if !loaded.ADB.Enabled || loaded.ADB.Path != "/opt/adb" || loaded.ADB.Port != 5555 {
		t.Fatalf("saved adb config did not round-trip: %+v", loaded.ADB)
	}
	if loaded.Host != "192.168.1.10" || loaded.Version != "5.9.0" {
		t.Fatalf("top-level config did not round-trip: %+v", loaded)
	}
}
