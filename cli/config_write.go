package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/dezhishen/tvbox-cli/adb"
)

// saveADBConfig updates the adb block in path while preserving unrelated lines.
// The parser accepts only a flat YAML subset, so this writer keeps the same
// shape and replaces the managed block as a unit.
func saveADBConfig(path string, cfg adb.Config) error {
	if strings.TrimSpace(path) == "" {
		return fmt.Errorf("config path is empty")
	}
	existing, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return err
	}

	lines := strings.Split(string(existing), "\n")
	kept := make([]string, 0, len(lines)+12)
	skipADB := false
	for _, raw := range lines {
		trimmed := strings.TrimSpace(stripYAMLComment(raw))
		indent := len(raw) - len(strings.TrimLeft(raw, " \t"))
		if trimmed != "" && indent == 0 {
			key, value, _ := strings.Cut(trimmed, ":")
			key = strings.ToLower(strings.TrimSpace(key))
			if !skipADB && key == "adb" && strings.TrimSpace(value) == "" {
				skipADB = true
				continue
			}
			if skipADB {
				skipADB = false
			}
			if strings.HasPrefix(key, "adb.") {
				continue
			}
		}
		if skipADB && indent > 0 {
			continue
		}
		if skipADB && trimmed == "" {
			continue
		}
		kept = append(kept, raw)
	}
	for len(kept) > 0 && strings.TrimSpace(kept[len(kept)-1]) == "" {
		kept = kept[:len(kept)-1]
	}

	block := []string{
		"adb:",
		"  enabled: " + strconv.FormatBool(cfg.Enabled),
		"  path: " + yamlValue(cfg.Path),
	}
	if cfg.Host != "" {
		block = append(block, "  host: "+yamlValue(cfg.Host))
	}
	if cfg.Port > 0 {
		block = append(block, "  port: "+strconv.Itoa(cfg.Port))
	}
	if cfg.Serial != "" {
		block = append(block, "  serial: "+yamlValue(cfg.Serial))
	}
	block = append(block,
		"  timeout: "+cfg.Timeout.String(),
		"  wait: "+cfg.Wait.String(),
	)

	output := strings.Join(append(kept, block...), "\n") + "\n"
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	temp, err := os.CreateTemp(filepath.Dir(path), ".config-*.yaml")
	if err != nil {
		return err
	}
	tempName := temp.Name()
	defer os.Remove(tempName)
	if _, err := temp.WriteString(output); err != nil {
		temp.Close()
		return err
	}
	if err := temp.Chmod(0o600); err != nil {
		temp.Close()
		return err
	}
	if err := temp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tempName, path); err != nil {
		// Windows cannot rename over an existing file.
		if removeErr := os.Remove(path); removeErr != nil && !os.IsNotExist(removeErr) {
			return err
		}
		return os.Rename(tempName, path)
	}
	return nil
}

func yamlValue(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return `""`
	}
	if strings.ContainsAny(value, " #:\t\"'") {
		return strconv.Quote(value)
	}
	return value
}
