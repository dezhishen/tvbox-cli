// Package adb provides the small subset of Android Debug Bridge control that
// tvctl needs: discover a device, dump the UI hierarchy, tap/tap keys, and
// download platform-tools when the host has no adb binary.
package adb

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

const DefaultPort = 5555

var (
	// ErrNotFound means the adb executable could not be located.
	ErrNotFound = errors.New("adb: executable not found")
	// ErrUnavailable means adb exists but no matching device is connected.
	ErrUnavailable = errors.New("adb: no device available")
)

// Config is the adb configuration group from config.yaml.
type Config struct {
	Enabled bool
	Path    string
	Host    string
	Port    int
	Serial  string
	Timeout time.Duration
	Wait    time.Duration
}

// WithDefaults fills the values that are safe to default.
func (c Config) WithDefaults() Config {
	if strings.TrimSpace(c.Path) == "" {
		c.Path = "adb"
	}
	if c.Port == 0 {
		c.Port = DefaultPort
	}
	if c.Timeout <= 0 {
		c.Timeout = 10 * time.Second
	}
	if c.Wait <= 0 {
		c.Wait = 800 * time.Millisecond
	}
	return c
}

// Target returns the device selector: the explicit serial, otherwise
// host:port.
func (c Config) Target() string {
	if serial := strings.TrimSpace(c.Serial); serial != "" {
		return serial
	}
	return c.NetworkTarget()
}

// NetworkTarget returns host:port without treating an explicit serial as an
// address. Hosts that already contain a port are kept as-is.
func (c Config) NetworkTarget() string {
	host := strings.TrimSpace(c.Host)
	if host == "" {
		return ""
	}
	if _, _, err := net.SplitHostPort(host); err == nil {
		return host
	}
	return net.JoinHostPort(host, strconv.Itoa(c.Port))
}

// Device is one line from `adb devices`.
type Device struct {
	Serial string `json:"serial"`
	State  string `json:"state"`
}

// Status describes the local adb installation and its currently selected
// device.
type Status struct {
	Enabled   bool     `json:"enabled"`
	Path      string   `json:"path"`
	Version   string   `json:"version"`
	Target    string   `json:"target"`
	Connected bool     `json:"connected"`
	Devices   []Device `json:"devices"`
	Note      string   `json:"note"`
}

// Runner makes the adb package testable without a real Android device.
type Runner interface {
	Run(ctx context.Context, name string, args ...string) (stdout, stderr []byte, err error)
}

type execRunner struct{}

func (execRunner) Run(ctx context.Context, name string, args ...string) ([]byte, []byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	stdout, err := cmd.Output()
	return stdout, []byte(stderr.String()), err
}

// ExecError wraps a non-zero adb exit.
type ExecError struct {
	Args   []string
	Stderr string
	Err    error
}

func (e *ExecError) Error() string {
	detail := strings.TrimSpace(e.Stderr)
	if detail == "" {
		detail = e.Err.Error()
	}
	return fmt.Sprintf("adb %s: %s", strings.Join(e.Args, " "), detail)
}

func (e *ExecError) Unwrap() error { return e.Err }

// Client runs adb commands for one configured target.
type Client struct {
	cfg    Config
	runner Runner
	binary string
}

// New creates a client. It does not touch the network or execute adb; use
// Ready to check whether the configured binary/device is actually usable.
func New(cfg Config, runners ...Runner) *Client {
	cfg = cfg.WithDefaults()
	runner := Runner(execRunner{})
	if len(runners) > 0 && runners[0] != nil {
		runner = runners[0]
	}
	return &Client{cfg: cfg, runner: runner}
}

func (c *Client) Config() Config { return c.cfg }
func (c *Client) Target() string { return c.cfg.Target() }

// Binary resolves the adb executable path. A configured directory means
// "<dir>/adb" (or adb.exe on Windows).
func (c *Client) Binary() (string, error) {
	if c.binary != "" {
		return c.binary, nil
	}
	raw := strings.TrimSpace(c.cfg.Path)
	if raw == "" {
		raw = "adb"
	}

	if info, err := os.Stat(raw); err == nil && info.IsDir() {
		raw = filepath.Join(raw, binaryName())
	}
	if strings.ContainsAny(raw, `/\`) || strings.HasPrefix(raw, ".") {
		if info, err := os.Stat(raw); err == nil && !info.IsDir() {
			c.binary = raw
			return raw, nil
		}
		return "", fmt.Errorf("%w: %s", ErrNotFound, raw)
	}
	found, err := exec.LookPath(raw)
	if err != nil {
		return "", fmt.Errorf("%w: %s (configure adb.path or run `tvctl adb download`)", ErrNotFound, raw)
	}
	c.binary = found
	return found, nil
}

func binaryName() string {
	if runtime.GOOS == "windows" {
		return "adb.exe"
	}
	return "adb"
}

func (c *Client) withTimeout(ctx context.Context) (context.Context, context.CancelFunc) {
	if c.cfg.Timeout <= 0 {
		return ctx, func() {}
	}
	return context.WithTimeout(ctx, c.cfg.Timeout)
}

// Run executes adb with the configured device selector.
func (c *Client) Run(ctx context.Context, args ...string) (string, error) {
	binary, err := c.Binary()
	if err != nil {
		return "", err
	}
	ctx, cancel := c.withTimeout(ctx)
	defer cancel()
	full := c.withSerial(args)
	stdout, stderr, err := c.runner.Run(ctx, binary, full...)
	if err != nil {
		return "", &ExecError{Args: full, Stderr: string(stderr), Err: err}
	}
	return strings.TrimSpace(string(stdout)), nil
}

func (c *Client) withSerial(args []string) []string {
	serial := c.Target()
	if serial == "" {
		return args
	}
	return append([]string{"-s", serial}, args...)
}

// runGlobal executes an adb server-level command that must not carry -s.
func (c *Client) runGlobal(ctx context.Context, args ...string) (string, error) {
	binary, err := c.Binary()
	if err != nil {
		return "", err
	}
	ctx, cancel := c.withTimeout(ctx)
	defer cancel()
	stdout, stderr, err := c.runner.Run(ctx, binary, args...)
	if err != nil {
		return "", &ExecError{Args: args, Stderr: string(stderr), Err: err}
	}
	return strings.TrimSpace(string(stdout)), nil
}

// Version returns the first line of `adb version`.
func (c *Client) Version(ctx context.Context) (string, error) {
	out, err := c.runGlobal(ctx, "version")
	if err != nil {
		return "", err
	}
	line, _, _ := strings.Cut(out, "\n")
	return strings.TrimSpace(line), nil
}

// StartServer starts the local adb server.
func (c *Client) StartServer(ctx context.Context) error {
	_, err := c.runGlobal(ctx, "start-server")
	return err
}

// Connect connects to the configured host:port.
func (c *Client) Connect(ctx context.Context) (string, error) {
	target := c.cfg.NetworkTarget()
	if target == "" {
		return "", &InvalidConfigError{Reason: "adb.host is empty; set adb.host or use a USB device"}
	}
	return c.runGlobal(ctx, "connect", target)
}

// Devices lists devices known to the adb server.
func (c *Client) Devices(ctx context.Context) ([]Device, error) {
	out, err := c.runGlobal(ctx, "devices")
	if err != nil {
		return nil, err
	}
	devices := make([]Device, 0)
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "List of devices") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		devices = append(devices, Device{Serial: fields[0], State: fields[1]})
	}
	return devices, nil
}

// Ready verifies that the binary and a connected device are both available.
// When adb.host is set and the device is not listed yet, it calls `adb connect`
// once.
func (c *Client) Ready(ctx context.Context) (Status, error) {
	if !c.cfg.Enabled {
		return Status{Enabled: false, Path: c.cfg.Path, Target: c.cfg.Target(), Note: "adb disabled in config"}, nil
	}
	status := Status{Enabled: true, Target: c.cfg.Target()}
	binary, err := c.Binary()
	if err != nil {
		return status, err
	}
	status.Path = binary
	if version, err := c.Version(ctx); err == nil {
		status.Version = version
	}

	devices, err := c.Devices(ctx)
	if err != nil {
		return status, err
	}
	if c.cfg.Serial == "" && c.cfg.Host != "" && !hasConnected(devices, status.Target) {
		// A stale offline entry or a fresh host: try connecting once.
		if _, connectErr := c.Connect(ctx); connectErr == nil {
			devices, err = c.Devices(ctx)
			if err != nil {
				return status, err
			}
		}
	}
	status.Devices = devices

	if status.Target != "" {
		for _, device := range devices {
			if device.Serial == status.Target && device.State == "device" {
				status.Connected = true
				return status, nil
			}
		}
		status.Note = fmt.Sprintf("%s is not connected (state may be offline/unauthorized)", status.Target)
		return status, fmt.Errorf("%w: %s", ErrUnavailable, status.Note)
	}
	for _, device := range devices {
		if device.State == "device" {
			status.Connected = true
			status.Target = device.Serial
			return status, nil
		}
	}
	status.Note = "no device in state 'device'"
	return status, ErrUnavailable
}

func hasConnected(devices []Device, target string) bool {
	for _, device := range devices {
		if device.Serial == target && device.State == "device" {
			return true
		}
	}
	return false
}

// InvalidConfigError reports a missing adb setting.
type InvalidConfigError struct{ Reason string }

func (e *InvalidConfigError) Error() string { return "adb config: " + e.Reason }

// Shell runs `adb shell ...`.
func (c *Client) Shell(ctx context.Context, args ...string) (string, error) {
	return c.Run(ctx, append([]string{"shell"}, args...)...)
}

// ExecOut runs `adb exec-out ...` and returns raw stdout (used for UI XML).
func (c *Client) ExecOut(ctx context.Context, args ...string) ([]byte, error) {
	binary, err := c.Binary()
	if err != nil {
		return nil, err
	}
	ctx, cancel := c.withTimeout(ctx)
	defer cancel()
	full := c.withSerial(append([]string{"exec-out"}, args...))
	stdout, stderr, err := c.runner.Run(ctx, binary, full...)
	if err != nil {
		return nil, &ExecError{Args: full, Stderr: string(stderr), Err: err}
	}
	return stdout, nil
}

// Tap taps the center of bounds.
func (c *Client) Tap(ctx context.Context, bounds Bounds) error {
	x, y := bounds.Center()
	_, err := c.Shell(ctx, "input", "tap", strconv.Itoa(x), strconv.Itoa(y))
	return err
}

// KeyEvent sends an Android input key event.
func (c *Client) KeyEvent(ctx context.Context, keycode int) error {
	_, err := c.Shell(ctx, "input", "keyevent", strconv.Itoa(keycode))
	return err
}

// DumpUI reads and parses the current UI hierarchy.
func (c *Client) DumpUI(ctx context.Context) (*UI, error) {
	const remote = "/sdcard/tvctl-window.xml"
	if _, err := c.Shell(ctx, "uiautomator", "dump", remote); err != nil {
		return nil, err
	}
	data, err := c.ExecOut(ctx, "cat", remote)
	if err != nil || len(strings.TrimSpace(string(data))) == 0 {
		text, shellErr := c.Shell(ctx, "cat", remote)
		if shellErr == nil {
			data = []byte(text)
			err = nil
		} else if err == nil {
			err = shellErr
		}
	}
	if err != nil {
		return nil, err
	}
	return ParseUI(data)
}
