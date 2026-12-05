package adb

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

const (
	platformToolsBase = "https://dl.google.com/android/repository/platform-tools-latest-"
	maxDownloadBytes  = 200 << 20
)

// DefaultDir is where tvctl keeps a downloaded platform-tools adb.
func DefaultDir() string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return filepath.Join(".", "tvbox-cli", "adb")
	}
	return filepath.Join(home, "tvbox-cli", "adb")
}

// PlatformToolsURL returns Google's latest platform-tools archive for goos.
func PlatformToolsURL(goos string) (string, error) {
	switch goos {
	case "linux", "darwin", "windows":
		return platformToolsBase + goos + ".zip", nil
	default:
		return "", fmt.Errorf("adb: no platform-tools download for %s", goos)
	}
}

// DownloadOptions controls Download.
type DownloadOptions struct {
	GOOS   string
	Force  bool
	Client *http.Client
	URL    string // override for tests/private mirrors
}

// Download fetches platform-tools and installs adb into dir. It only extracts
// adb and its Windows helper DLLs, not the complete SDK.
func Download(ctx context.Context, dir string, opts DownloadOptions) (string, error) {
	if strings.TrimSpace(dir) == "" {
		dir = DefaultDir()
	}
	goos := opts.GOOS
	if goos == "" {
		goos = runtime.GOOS
	}
	target := filepath.Join(dir, binaryNameFor(goos))
	if !opts.Force {
		if info, err := os.Stat(target); err == nil && !info.IsDir() {
			return target, nil
		}
	}

	endpoint := opts.URL
	if endpoint == "" {
		var err error
		endpoint, err = PlatformToolsURL(goos)
		if err != nil {
			return "", err
		}
	}
	client := opts.Client
	if client == nil {
		client = &http.Client{Timeout: 5 * time.Minute}
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return "", err
	}
	response, err := client.Do(request)
	if err != nil {
		return "", fmt.Errorf("adb: download platform-tools: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return "", fmt.Errorf("adb: download platform-tools: status %d", response.StatusCode)
	}

	temp, err := os.CreateTemp("", "tvctl-platform-tools-*.zip")
	if err != nil {
		return "", err
	}
	tempName := temp.Name()
	defer os.Remove(tempName)
	if _, err := io.Copy(temp, io.LimitReader(response.Body, maxDownloadBytes)); err != nil {
		temp.Close()
		return "", err
	}
	if err := temp.Close(); err != nil {
		return "", err
	}

	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	if err := extractADB(tempName, dir, goos); err != nil {
		return "", err
	}
	if _, err := os.Stat(target); err != nil {
		return "", fmt.Errorf("adb: archive did not contain %s", filepath.Base(target))
	}
	if err := os.Chmod(target, 0o755); err != nil && !errors.Is(err, os.ErrPermission) {
		return "", err
	}
	return target, nil
}

func binaryNameFor(goos string) string {
	if goos == "windows" {
		return "adb.exe"
	}
	return "adb"
}

func extractADB(zipPath, dir, goos string) error {
	reader, err := zip.OpenReader(zipPath)
	if err != nil {
		return fmt.Errorf("adb: open platform-tools archive: %w", err)
	}
	defer reader.Close()

	wanted := map[string]bool{
		"platform-tools/adb":     true,
		"platform-tools/adb.exe": true,
	}
	if goos == "windows" {
		wanted["platform-tools/AdbWinApi.dll"] = true
		wanted["platform-tools/AdbWinUsbApi.dll"] = true
	}

	for _, file := range reader.File {
		name := strings.ReplaceAll(file.Name, "\\", "/")
		if !wanted[name] {
			continue
		}
		if err := writeZipFile(file, filepath.Join(dir, filepath.Base(name))); err != nil {
			return err
		}
	}
	return nil
}

func writeZipFile(file *zip.File, target string) error {
	reader, err := file.Open()
	if err != nil {
		return err
	}
	defer reader.Close()
	out, err := os.OpenFile(target, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o755)
	if err != nil {
		return err
	}
	defer out.Close()
	_, err = io.Copy(out, io.LimitReader(reader, maxDownloadBytes))
	return err
}
