package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/dezhishen/tvbox-cli/adb"
	tvbox "github.com/dezhishen/tvbox-cli/tvbox"
)

func registerADB(registry *tvbox.Registry) error {
	return registry.RegisterCommand(tvbox.Command{
		Name:     "adb",
		Usage:    "adb [status|setup|download|connect|devices|ui]",
		Summary:  "配置与检查 ADB（可选下载 platform-tools）",
		NoClient: true,
		Run:      runADB,
	})
}

func runADB(ctx context.Context, _ *tvbox.Client, args []string) (any, string, error) {
	settings := settingsFromContext(ctx)
	if len(args) == 0 {
		return adbStatus(ctx, settings)
	}
	switch args[0] {
	case "status":
		return adbStatus(ctx, settings)
	case "setup", "config", "init":
		return adbSetup(ctx, settings, args[1:])
	case "download":
		return adbDownload(ctx, settings, args[1:])
	case "connect":
		return adbConnect(ctx, settings)
	case "devices":
		return adbDevices(ctx, settings)
	case "ui":
		return adbUI(ctx, settings)
	case "-h", "--help", "help":
		return nil, adbUsage(), nil
	default:
		return nil, "", &tvbox.InvalidArgumentError{
			Field: "adb subcommand", Value: args[0], Reason: adbUsage(),
		}
	}
}

func adbUsage() string {
	return "usage: adb status | setup [--download] [--path PATH] [--host IP] [--port 5555] [--serial SERIAL] [--no-save] | download [--dir DIR] [--force] [--save] | connect | devices | ui"
}

func adbStatus(ctx context.Context, settings settings) (any, string, error) {
	_, status, err := adbReady(ctx, settings)
	data := newADBData(settings, status, "")
	if err != nil {
		return data, "", wrapADB("status", err)
	}
	text := fmt.Sprintf("adb enabled=%t connected=%t target=%s path=%s", data.Enabled, data.Connected, data.Target, data.Path)
	if data.Version != "" {
		text += " version=" + strconv.Quote(data.Version)
	}
	if data.Note != "" {
		text += "; " + data.Note
	}
	return data, text, nil
}

type adbSetupOptions struct {
	path     string
	host     string
	port     int
	serial   string
	dir      string
	download bool
	force    bool
	save     bool
	disable  bool
	timeout  time.Duration
	wait     time.Duration
}

func adbSetup(ctx context.Context, settings settings, args []string) (any, string, error) {
	opts := adbSetupOptions{
		path:    settings.ADB.Path,
		host:    settings.ADB.Host,
		port:    settings.ADB.Port,
		serial:  settings.ADB.Serial,
		timeout: settings.ADB.Timeout,
		wait:    settings.ADB.Wait,
		save:    true,
	}
	for index := 0; index < len(args); index++ {
		switch args[index] {
		case "--download":
			opts.download = true
		case "--force":
			opts.force = true
		case "--save":
			opts.save = true
		case "--no-save":
			opts.save = false
		case "--disable":
			opts.disable = true
		case "--path":
			value, err := nextCommandArg(args, &index, args[index])
			if err != nil {
				return nil, "", err
			}
			opts.path = value
		case "--host":
			value, err := nextCommandArg(args, &index, args[index])
			if err != nil {
				return nil, "", err
			}
			opts.host = value
		case "--port":
			value, err := nextCommandArg(args, &index, args[index])
			if err != nil {
				return nil, "", err
			}
			port, err := strconv.Atoi(value)
			if err != nil || port < 1 || port > 65535 {
				return nil, "", &tvbox.InvalidArgumentError{Field: "port", Value: value, Reason: "must be 1-65535"}
			}
			opts.port = port
		case "--serial":
			value, err := nextCommandArg(args, &index, args[index])
			if err != nil {
				return nil, "", err
			}
			opts.serial = value
		case "--dir":
			value, err := nextCommandArg(args, &index, args[index])
			if err != nil {
				return nil, "", err
			}
			opts.dir = value
		case "--timeout":
			value, err := nextCommandArg(args, &index, args[index])
			if err != nil {
				return nil, "", err
			}
			timeout, err := time.ParseDuration(value)
			if err != nil || timeout <= 0 {
				return nil, "", &tvbox.InvalidArgumentError{Field: "timeout", Value: value, Reason: "must be a positive duration"}
			}
			opts.timeout = timeout
		case "--wait":
			value, err := nextCommandArg(args, &index, args[index])
			if err != nil {
				return nil, "", err
			}
			wait, err := time.ParseDuration(value)
			if err != nil || wait <= 0 {
				return nil, "", &tvbox.InvalidArgumentError{Field: "wait", Value: value, Reason: "must be a positive duration"}
			}
			opts.wait = wait
		default:
			return nil, "", &tvbox.InvalidArgumentError{Field: "setup argument", Value: args[index], Reason: adbUsage()}
		}
	}

	cfg := adb.Config{
		Enabled: true,
		Path:    expandHome(opts.path),
		Host:    opts.host,
		Port:    opts.port,
		Serial:  opts.serial,
		Timeout: opts.timeout,
		Wait:    opts.wait,
	}.WithDefaults()
	if strings.TrimSpace(cfg.Host) == "" {
		cfg.Host = hostOnly(settings.Host)
	}
	if opts.disable {
		cfg.Enabled = false
		if opts.save {
			if err := saveADBConfig(settings.ConfigPath, cfg); err != nil {
				return nil, "", &tvbox.ADBError{Op: "save config", Err: err}
			}
		}
		status := adb.Status{Enabled: false, Path: cfg.Path, Target: cfg.Target(), Note: "adb disabled"}
		note := "adb disabled"
		text := "adb disabled"
		if opts.save {
			note += "; config saved"
			text += "; config saved"
		}
		return newADBData(settings, status, note), text, nil
	}

	client := adb.New(cfg)
	_, binaryErr := client.Binary()
	if binaryErr != nil || (opts.download && opts.force) {
		if binaryErr != nil && !opts.download {
			if !promptYesNo(ctx, "未找到 adb，是否下载 Android platform-tools") {
				return nil, "", &tvbox.ADBError{Op: "setup", Err: binaryErr}
			}
		}
		path, downloadErr := adb.Download(ctx, downloadDir(opts.dir), adb.DownloadOptions{Force: opts.force})
		if downloadErr != nil {
			return nil, "", &tvbox.ADBError{Op: "download", Err: downloadErr}
		}
		cfg.Path = path
		client = adb.New(cfg)
	}

	if err := client.StartServer(ctx); err != nil {
		return nil, "", wrapADB("start-server", err)
	}
	if cfg.Serial == "" && strings.TrimSpace(cfg.Host) != "" {
		if _, err := client.Connect(ctx); err != nil {
			return nil, "", wrapADB("connect", err)
		}
	}
	status, err := client.Ready(ctx)
	if err != nil {
		return nil, "", wrapADB("setup", err)
	}
	if opts.save {
		if err := saveADBConfig(settings.ConfigPath, cfg); err != nil {
			return nil, "", &tvbox.ADBError{Op: "save config", Err: err}
		}
	}
	note := "adb configured"
	if opts.save {
		note += "; saved to " + settings.ConfigPath
	}
	data := newADBData(settings, status, note)
	return data, fmt.Sprintf("adb configured: path=%s target=%s", data.Path, data.Target), nil
}

func adbDownload(ctx context.Context, settings settings, args []string) (any, string, error) {
	dir := ""
	force := false
	save := false
	for index := 0; index < len(args); index++ {
		switch args[index] {
		case "--dir":
			value, err := nextCommandArg(args, &index, args[index])
			if err != nil {
				return nil, "", err
			}
			dir = value
		case "--force":
			force = true
		case "--save":
			save = true
		default:
			return nil, "", &tvbox.InvalidArgumentError{Field: "download argument", Value: args[index], Reason: adbUsage()}
		}
	}
	path, err := adb.Download(ctx, downloadDir(dir), adb.DownloadOptions{Force: force})
	if err != nil {
		return nil, "", &tvbox.ADBError{Op: "download", Err: err}
	}
	cfg := settings.ADB.WithDefaults()
	cfg.Path = path
	cfg.Enabled = true
	note := "downloaded platform-tools adb"
	if save {
		if err := saveADBConfig(settings.ConfigPath, cfg); err != nil {
			return nil, "", &tvbox.ADBError{Op: "save config", Err: err}
		}
		note += "; config updated"
	}
	data := ADBData{
		Enabled: true,
		Path:    path,
		Host:    cfg.Host,
		Port:    cfg.Port,
		Devices: []ADBDeviceData{},
		Config:  settings.ConfigPath,
		Note:    note,
	}
	return data, "adb downloaded: " + path, nil
}

func adbConnect(ctx context.Context, settings settings) (any, string, error) {
	if !settings.ADB.Enabled {
		return nil, "", &tvbox.ADBError{Op: "connect", Err: errors.New("adb is disabled; run `tvctl adb setup`")}
	}
	client := newADBClient(settings)
	if err := client.StartServer(ctx); err != nil {
		return nil, "", wrapADB("start-server", err)
	}
	if strings.TrimSpace(settings.ADB.Serial) == "" {
		if _, err := client.Connect(ctx); err != nil {
			return nil, "", wrapADB("connect", err)
		}
	}
	status, err := client.Ready(ctx)
	if err != nil {
		return newADBData(settings, status, ""), "", wrapADB("connect", err)
	}
	data := newADBData(settings, status, "")
	return data, fmt.Sprintf("adb connected: target=%s", data.Target), nil
}

func adbDevices(ctx context.Context, settings settings) (any, string, error) {
	client := newADBClient(settings)
	devices, err := client.Devices(ctx)
	if err != nil {
		return nil, "", wrapADB("devices", err)
	}
	data := ADBData{
		Enabled: settings.ADB.Enabled,
		Path:    settings.ADB.Path,
		Host:    settings.ADB.Host,
		Port:    settings.ADB.Port,
		Config:  settings.ConfigPath,
		Devices: make([]ADBDeviceData, 0, len(devices)),
	}
	lines := make([]string, 0, len(devices))
	for _, device := range devices {
		data.Devices = append(data.Devices, ADBDeviceData{Serial: device.Serial, State: device.State})
		lines = append(lines, device.Serial+"\t"+device.State)
	}
	return data, strings.Join(lines, "\n"), nil
}

func adbUI(ctx context.Context, settings settings) (any, string, error) {
	client, status, err := adbReady(ctx, settings)
	if err != nil {
		return nil, "", wrapADB("ready", err)
	}
	if !status.Connected {
		return nil, "", wrapADB("ui", errors.New("no connected device"))
	}
	ui, err := client.DumpUI(ctx)
	if err != nil {
		return nil, "", wrapADB("dump ui", err)
	}
	items := searchItems(uiElements(ui))
	data := ADBUIData{Elements: searchResultData(items)}
	if len(items) == 0 {
		data.Note = "no clickable text elements found; make sure the target screen is visible"
	}
	return data, formatSearchResultData(data.Elements), nil
}

func newADBData(settings settings, status adb.Status, note string) ADBData {
	cfg := settings.ADB
	host := cfg.Host
	if host == "" {
		host = hostOnly(settings.Host)
	}
	data := ADBData{
		Enabled:   status.Enabled,
		Path:      status.Path,
		Version:   status.Version,
		Host:      host,
		Port:      cfg.Port,
		Target:    status.Target,
		Connected: status.Connected,
		Devices:   []ADBDeviceData{},
		Config:    settings.ConfigPath,
		Note:      joinNotes(status.Note, note),
	}
	for _, device := range status.Devices {
		data.Devices = append(data.Devices, ADBDeviceData{Serial: device.Serial, State: device.State})
	}
	return data
}

func downloadDir(dir string) string {
	if strings.TrimSpace(dir) == "" {
		return adb.DefaultDir()
	}
	return expandHome(dir)
}

func promptYesNo(ctx context.Context, question string) bool {
	env := commandEnvFrom(ctx)
	if env == nil || !env.Interactive {
		return false
	}
	fmt.Fprintf(env.Err, "%s [y/N]: ", question)
	reader := bufio.NewReader(env.In)
	line, err := reader.ReadString('\n')
	if err != nil && strings.TrimSpace(line) == "" {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(line)) {
	case "y", "yes", "是":
		return true
	default:
		return false
	}
}
