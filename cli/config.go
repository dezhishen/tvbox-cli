package cli

import (
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/dezhishen/tvbox-cli/adb"
	tvbox "github.com/dezhishen/tvbox-cli/tvbox"
)

const defaultTimeout = 5 * time.Second

type settings struct {
	Host          string
	Port          int
	Version       string
	Timeout       time.Duration
	JSON          bool
	ConfigPath    string
	ConfigLoaded  bool
	ADB           adb.Config
	UpdateChannel string
}

type adbFileConfig struct {
	Enabled    bool
	EnabledSet bool
	Path       string
	Host       string
	Port       int
	Serial     string
	Timeout    time.Duration
	Wait       time.Duration
}

type fileConfig struct {
	Host          string
	Port          int
	Version       string
	Timeout       time.Duration
	JSON          bool
	JSONSet       bool
	ADB           adbFileConfig
	ADBSet        bool
	UpdateChannel string
}

func defaultADBConfig() adb.Config {
	return adb.Config{
		Path:    "adb",
		Port:    adb.DefaultPort,
		Timeout: 10 * time.Second,
		Wait:    800 * time.Millisecond,
	}
}

// resolveSettings applies, in increasing priority:
// defaults < config file < TVBOX_HOST < explicit CLI flags.
func resolveSettings(flags globals) (settings, error) {
	resolved := settings{Timeout: defaultTimeout, ADB: defaultADBConfig(), UpdateChannel: defaultUpdateChannel}

	path, explicit := configPath(flags)
	if explicit && path == "" {
		return resolved, &tvbox.InvalidArgumentError{Field: "config", Reason: "path must not be empty"}
	}
	resolved.ConfigPath = path
	if path != "" {
		cfg, err := loadConfig(path)
		if err != nil {
			if !explicit && errors.Is(err, os.ErrNotExist) {
				// The default config is optional; a missing file is fine.
			} else {
				return resolved, err
			}
		} else {
			resolved.ConfigLoaded = true
			if cfg.Host != "" {
				resolved.Host = cfg.Host
			}
			if cfg.Port != 0 {
				resolved.Port = cfg.Port
			}
			if cfg.Version != "" {
				resolved.Version = cfg.Version
			}
			if cfg.Timeout != 0 {
				resolved.Timeout = cfg.Timeout
			}
			if cfg.JSONSet {
				resolved.JSON = cfg.JSON
			}
			if cfg.ADBSet {
				mergeADBConfig(&resolved.ADB, cfg.ADB)
			}
			if cfg.UpdateChannel != "" {
				resolved.UpdateChannel = cfg.UpdateChannel
			}
		}
	}

	if envChannel := strings.TrimSpace(os.Getenv("TVCTL_UPDATE_CHANNEL")); envChannel != "" {
		channel, err := parseUpdateChannel(envChannel)
		if err != nil {
			return resolved, err
		}
		resolved.UpdateChannel = channel
	}
	if envHost := strings.TrimSpace(os.Getenv("TVBOX_HOST")); envHost != "" {
		resolved.Host = envHost
	}
	if flags.hostSet {
		resolved.Host = flags.Host
		if !flags.portSet && hostIncludesPort(flags.Host) {
			// Let tvbox.New parse the port embedded in -host.
			resolved.Port = 0
		}
	}
	if flags.portSet {
		resolved.Port = flags.Port
	}
	if flags.versionSet {
		resolved.Version = flags.Version
	}
	if flags.timeoutSet {
		resolved.Timeout = flags.Timeout
	}
	if flags.jsonSet {
		resolved.JSON = flags.JSON
	}
	return resolved, nil
}

func mergeADBConfig(dst *adb.Config, src adbFileConfig) {
	if src.EnabledSet {
		dst.Enabled = src.Enabled
	}
	if src.Path != "" {
		dst.Path = src.Path
	}
	if src.Host != "" {
		dst.Host = src.Host
	}
	if src.Port != 0 {
		dst.Port = src.Port
	}
	if src.Serial != "" {
		dst.Serial = src.Serial
	}
	if src.Timeout != 0 {
		dst.Timeout = src.Timeout
	}
	if src.Wait != 0 {
		dst.Wait = src.Wait
	}
}

func configPath(flags globals) (string, bool) {
	if flags.configSet {
		return expandHome(strings.TrimSpace(flags.ConfigPath)), true
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return "", false
	}
	return filepath.Join(home, "tvbox-cli", "config.yaml"), false
}

func hostIncludesPort(raw string) bool {
	s := strings.TrimSpace(raw)
	s = strings.TrimPrefix(s, "http://")
	s = strings.TrimPrefix(s, "https://")
	if index := strings.IndexAny(s, "/?#"); index >= 0 {
		s = s[:index]
	}
	_, port, err := net.SplitHostPort(s)
	return err == nil && port != ""
}

func expandHome(path string) string {
	if path == "" {
		return ""
	}
	if path == "~" {
		if home, err := os.UserHomeDir(); err == nil {
			return home
		}
		return path
	}
	if strings.HasPrefix(path, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, path[2:])
		}
	}
	if strings.HasPrefix(path, "$HOME/") {
		if home := os.Getenv("HOME"); home != "" {
			return filepath.Join(home, path[len("$HOME/"):])
		}
	}
	return path
}

func loadConfig(path string) (fileConfig, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return fileConfig{}, &tvbox.ConfigError{Path: path, Err: err}
	}
	cfg, err := parseConfig(string(data))
	if err != nil {
		return fileConfig{}, &tvbox.ConfigError{Path: path, Err: err}
	}
	return cfg, nil
}

// parseConfig accepts a deliberately small YAML subset: flat key/value pairs,
// comments, blank lines and optional quotes. Keeping it dependency-free makes
// the CLI easy to ship as a single binary.
func parseConfig(content string) (fileConfig, error) {
	var cfg fileConfig
	seen := make(map[string]int)
	inADB := false

	for index, raw := range strings.Split(content, "\n") {
		lineNumber := index + 1
		line := strings.TrimSpace(stripYAMLComment(raw))
		if line == "" || line == "---" {
			continue
		}

		indent := len(raw) - len(strings.TrimLeft(raw, " \t"))
		key, value, found := strings.Cut(line, ":")
		if !found {
			return cfg, fmt.Errorf("line %d: expected key: value", lineNumber)
		}
		key = strings.ToLower(strings.TrimSpace(key))
		value = unquoteYAML(strings.TrimSpace(value))
		if key == "" {
			return cfg, fmt.Errorf("line %d: empty key", lineNumber)
		}

		if !inADB && key == "adb" && strings.TrimSpace(value) == "" {
			inADB = true
			cfg.ADBSet = true
			continue
		}
		if inADB && indent == 0 {
			inADB = false
		}

		fullKey := key
		if inADB {
			fullKey = "adb." + key
		} else if strings.HasPrefix(key, "adb.") {
			cfg.ADBSet = true
		}

		if previous, duplicate := seen[fullKey]; duplicate {
			return cfg, fmt.Errorf("line %d: duplicate key %q (first at line %d)", lineNumber, fullKey, previous)
		}
		seen[fullKey] = lineNumber

		switch fullKey {
		case "host":
			cfg.Host = value
		case "port":
			port, err := parsePort(value, lineNumber)
			if err != nil {
				return cfg, err
			}
			cfg.Port = port
		case "version":
			cfg.Version = value
		case "timeout":
			timeout, err := parsePositiveDuration("timeout", value, lineNumber)
			if err != nil {
				return cfg, err
			}
			cfg.Timeout = timeout
		case "json":
			parsed, err := strconv.ParseBool(value)
			if err != nil {
				return cfg, fmt.Errorf("line %d: json %q must be true or false", lineNumber, value)
			}
			cfg.JSON = parsed
			cfg.JSONSet = true
		case "update_channel", "update.channel":
			channel, err := parseUpdateChannel(value)
			if err != nil {
				return cfg, fmt.Errorf("line %d: %v", lineNumber, err)
			}
			cfg.UpdateChannel = channel
		case "adb.enabled":
			parsed, err := strconv.ParseBool(value)
			if err != nil {
				return cfg, fmt.Errorf("line %d: adb.enabled %q must be true or false", lineNumber, value)
			}
			cfg.ADB.Enabled = parsed
			cfg.ADB.EnabledSet = true
		case "adb.path":
			cfg.ADB.Path = value
		case "adb.host":
			cfg.ADB.Host = value
		case "adb.port":
			port, err := parsePort(value, lineNumber)
			if err != nil {
				return cfg, err
			}
			cfg.ADB.Port = port
		case "adb.serial":
			cfg.ADB.Serial = value
		case "adb.timeout":
			timeout, err := parsePositiveDuration("adb.timeout", value, lineNumber)
			if err != nil {
				return cfg, err
			}
			cfg.ADB.Timeout = timeout
		case "adb.wait":
			wait, err := parsePositiveDuration("adb.wait", value, lineNumber)
			if err != nil {
				return cfg, err
			}
			cfg.ADB.Wait = wait
		default:
			return cfg, fmt.Errorf("line %d: unknown key %q", lineNumber, fullKey)
		}
	}
	return cfg, nil
}

func parsePort(value string, lineNumber int) (int, error) {
	port, err := strconv.Atoi(value)
	if err != nil {
		return 0, fmt.Errorf("line %d: port %q is not a number", lineNumber, value)
	}
	if port < 0 || port > 65535 {
		return 0, fmt.Errorf("line %d: port must be within 0-65535", lineNumber)
	}
	return port, nil
}

func parsePositiveDuration(field, value string, lineNumber int) (time.Duration, error) {
	duration, err := time.ParseDuration(value)
	if err != nil {
		return 0, fmt.Errorf("line %d: %s %q: %v", lineNumber, field, value, err)
	}
	if duration <= 0 {
		return 0, fmt.Errorf("line %d: %s must be greater than zero", lineNumber, field)
	}
	return duration, nil
}

func stripYAMLComment(line string) string {
	inSingle, inDouble := false, false
	for index := 0; index < len(line); index++ {
		switch line[index] {
		case '\'':
			if !inDouble {
				inSingle = !inSingle
			}
		case '"':
			if !inSingle {
				inDouble = !inDouble
			}
		case '#':
			if !inSingle && !inDouble && (index == 0 || line[index-1] == ' ' || line[index-1] == '\t') {
				return line[:index]
			}
		}
	}
	return line
}

func unquoteYAML(value string) string {
	if len(value) < 2 {
		return value
	}
	if (value[0] == '"' && value[len(value)-1] == '"') ||
		(value[0] == '\'' && value[len(value)-1] == '\'') {
		return value[1 : len(value)-1]
	}
	return value
}
