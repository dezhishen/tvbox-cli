package cli

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tvbox "github.com/dezhishen/tvbox-cli/tvbox"
)

type releaseSpec struct {
	Tag        string
	Prerelease bool
	Draft      bool
}

type updateServer struct {
	server    *httptest.Server
	tag       string
	latestTag string
	releases  []releaseSpec
	assetName string
	asset     []byte
	checksum  string
	downloads int
}

func newUpdateServer(t *testing.T, tag, assetName string, asset []byte, checksum string) *updateServer {
	t.Helper()
	fixture := &updateServer{
		tag: tag, latestTag: tag, releases: []releaseSpec{{Tag: tag}},
		assetName: assetName, asset: asset, checksum: checksum,
	}
	assets := func() []map[string]any {
		return []map[string]any{
			{
				"name":                 assetName,
				"browser_download_url": fixture.server.URL + "/download/" + assetName,
			},
			{
				"name":                 "checksums.txt",
				"browser_download_url": fixture.server.URL + "/download/checksums.txt",
			},
		}
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/repos/dezhishen/tvbox-cli/releases/latest", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"tag_name": fixture.latestTag,
			"html_url": "https://github.com/dezhishen/tvbox-cli/releases/tag/" + fixture.latestTag,
			"assets":   assets(),
		})
	})
	mux.HandleFunc("/repos/dezhishen/tvbox-cli/releases", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		list := make([]map[string]any, 0, len(fixture.releases))
		for _, release := range fixture.releases {
			list = append(list, map[string]any{
				"tag_name":   release.Tag,
				"prerelease": release.Prerelease,
				"draft":      release.Draft,
				"html_url":   "https://github.com/dezhishen/tvbox-cli/releases/tag/" + release.Tag,
				"assets":     assets(),
			})
		}
		_ = json.NewEncoder(w).Encode(list)
	})
	mux.HandleFunc("/download/checksums.txt", func(w http.ResponseWriter, r *http.Request) {
		_, _ = fmt.Fprintf(w, "%s  %s\n", fixture.checksum, assetName)
	})
	mux.HandleFunc("/download/"+assetName, func(w http.ResponseWriter, r *http.Request) {
		fixture.downloads++
		_, _ = w.Write(asset)
	})
	fixture.server = httptest.NewServer(mux)
	t.Cleanup(fixture.server.Close)
	return fixture
}

func (f *updateServer) updater(t *testing.T, executable string) *updater {
	t.Helper()
	parsed, err := url.Parse(f.server.URL)
	if err != nil {
		t.Fatal(err)
	}
	return &updater{
		owner:          updateOwner,
		repo:           updateRepo,
		apiBase:        f.server.URL,
		downloadHost:   parsed.Host,
		currentVersion: "0.1.0",
		goos:           "linux",
		goarch:         "amd64",
		client:         f.server.Client(),
		executable:     func() (string, error) { return executable, nil },
		allowHTTP:      true,
	}
}

func testChecksum(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func tarGzWithBinary(t *testing.T, binary []byte) []byte {
	t.Helper()
	var buffer bytes.Buffer
	gzipWriter := gzip.NewWriter(&buffer)
	tarWriter := tar.NewWriter(gzipWriter)
	for name, content := range map[string][]byte{
		"tvctl":    binary,
		"SKILL.md": []byte("skill"),
		"LICENSE":  []byte("license"),
	} {
		header := &tar.Header{Name: name, Mode: 0o755, Size: int64(len(content))}
		if err := tarWriter.WriteHeader(header); err != nil {
			t.Fatal(err)
		}
		if _, err := tarWriter.Write(content); err != nil {
			t.Fatal(err)
		}
	}
	if err := tarWriter.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gzipWriter.Close(); err != nil {
		t.Fatal(err)
	}
	return buffer.Bytes()
}

func zipWithBinary(t *testing.T, name string, binary []byte) []byte {
	t.Helper()
	var buffer bytes.Buffer
	zipWriter := zip.NewWriter(&buffer)
	writer, err := zipWriter.Create(name)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := writer.Write(binary); err != nil {
		t.Fatal(err)
	}
	if err := zipWriter.Close(); err != nil {
		t.Fatal(err)
	}
	return buffer.Bytes()
}

func TestUpdateCheckOnly(t *testing.T) {
	asset := tarGzWithBinary(t, []byte("new-binary"))
	fixture := newUpdateServer(t, "v0.2.0", "tvctl_linux_amd64.tar.gz", asset, testChecksum(asset))
	executable := filepath.Join(t.TempDir(), "tvctl")
	if err := os.WriteFile(executable, []byte("old-binary"), 0o755); err != nil {
		t.Fatal(err)
	}

	data, text, err := runUpdateWith(context.Background(), []string{"--check"}, fixture.updater(t, executable))
	if err != nil {
		t.Fatal(err)
	}
	update := data.(UpdateData)
	if update.UpToDate || update.Updated {
		t.Fatalf("unexpected update data: %+v", update)
	}
	if !strings.Contains(text, "update available") {
		t.Fatalf("unexpected text: %s", text)
	}
	if fixture.downloads != 0 {
		t.Fatalf("downloads = %d, want 0 for --check", fixture.downloads)
	}
	content, _ := os.ReadFile(executable)
	if string(content) != "old-binary" {
		t.Fatalf("executable was modified during --check: %q", content)
	}
}

func TestCompareVersionsPrerelease(t *testing.T) {
	tests := []struct {
		left, right string
		want        int
	}{
		{"0.2.0-preview.2", "0.2.0-preview.1", 1},
		{"0.2.0-preview.10", "0.2.0-preview.2", 1},
		{"0.2.0", "0.2.0-preview.1", 1},
		{"0.1.0", "0.2.0-preview.1", -1},
		{"0.2.0-preview.1", "0.2.0-preview.1", 0},
	}
	for _, test := range tests {
		if got := compareVersions(test.left, test.right); got != test.want {
			t.Fatalf("compareVersions(%q, %q) = %d, want %d", test.left, test.right, got, test.want)
		}
	}
}

func TestUpdatePreviewChannel(t *testing.T) {
	asset := tarGzWithBinary(t, []byte("preview-binary"))
	fixture := newUpdateServer(t, "v0.1.0", "tvctl_linux_amd64.tar.gz", asset, testChecksum(asset))
	fixture.releases = []releaseSpec{
		{Tag: "v0.2.0-preview.1", Prerelease: true},
		{Tag: "v0.2.0-preview.2", Prerelease: true},
		{Tag: "v0.1.0"},
		{Tag: "v0.3.0-preview.1", Prerelease: true, Draft: true},
	}
	executable := filepath.Join(t.TempDir(), "tvctl")
	if err := os.WriteFile(executable, []byte("old-binary"), 0o755); err != nil {
		t.Fatal(err)
	}

	u := fixture.updater(t, executable)
	u.currentVersion = "0.1.0"
	u.channel = updateChannelStable
	data, text, err := runUpdateWith(context.Background(), []string{"--check", "--channel", "preview"}, u)
	if err != nil {
		t.Fatal(err)
	}
	update := data.(UpdateData)
	if update.Channel != updateChannelPreview || update.LatestVersion != "0.2.0-preview.2" {
		t.Fatalf("unexpected preview update data: %+v", update)
	}
	if update.UpToDate || update.Updated {
		t.Fatalf("unexpected preview update data: %+v", update)
	}
	if !strings.Contains(text, "0.2.0-preview.2") {
		t.Fatalf("unexpected text: %s", text)
	}
	if fixture.downloads != 0 {
		t.Fatalf("downloads = %d, want 0 for --check", fixture.downloads)
	}
}

func TestUpdatePreviewChannelInstalls(t *testing.T) {
	asset := tarGzWithBinary(t, []byte("preview-binary"))
	fixture := newUpdateServer(t, "v0.1.0", "tvctl_linux_amd64.tar.gz", asset, testChecksum(asset))
	fixture.releases = []releaseSpec{
		{Tag: "v0.1.0"},
		{Tag: "v0.2.0-preview.1", Prerelease: true},
	}
	executable := filepath.Join(t.TempDir(), "tvctl")
	if err := os.WriteFile(executable, []byte("old-binary"), 0o755); err != nil {
		t.Fatal(err)
	}

	u := fixture.updater(t, executable)
	u.currentVersion = "0.1.0"
	data, _, err := runUpdateWith(context.Background(), []string{"--channel", "preview"}, u)
	if err != nil {
		t.Fatal(err)
	}
	update := data.(UpdateData)
	if !update.Updated || update.Channel != updateChannelPreview || update.LatestVersion != "0.2.0-preview.1" {
		t.Fatalf("unexpected preview update data: %+v", update)
	}
	content, err := os.ReadFile(executable)
	if err != nil {
		t.Fatal(err)
	}
	if string(content) != "preview-binary" {
		t.Fatalf("executable = %q, want preview-binary", content)
	}
}

func TestUpdatePreviewChannelFromUpdaterDefault(t *testing.T) {
	asset := tarGzWithBinary(t, []byte("preview-binary"))
	fixture := newUpdateServer(t, "v0.1.0", "tvctl_linux_amd64.tar.gz", asset, testChecksum(asset))
	fixture.releases = []releaseSpec{
		{Tag: "v0.1.0"},
		{Tag: "v0.2.0-preview.1", Prerelease: true},
	}
	executable := filepath.Join(t.TempDir(), "tvctl")
	if err := os.WriteFile(executable, []byte("old-binary"), 0o755); err != nil {
		t.Fatal(err)
	}

	u := fixture.updater(t, executable)
	u.currentVersion = "0.1.0"
	u.channel = updateChannelPreview
	data, _, err := runUpdateWith(context.Background(), []string{"--check"}, u)
	if err != nil {
		t.Fatal(err)
	}
	update := data.(UpdateData)
	if update.Channel != updateChannelPreview || update.LatestVersion != "0.2.0-preview.1" {
		t.Fatalf("unexpected preview update data: %+v", update)
	}
}

func TestParseUpdateChannel(t *testing.T) {
	if _, _, channel, err := parseUpdateArgs([]string{"--preview"}); err != nil || channel != updateChannelPreview {
		t.Fatalf("channel=%q err=%v", channel, err)
	}
	if _, _, channel, err := parseUpdateArgs([]string{"--channel=stable"}); err != nil || channel != updateChannelStable {
		t.Fatalf("channel=%q err=%v", channel, err)
	}
	if _, _, _, err := parseUpdateArgs([]string{"--channel", "nope"}); err == nil {
		t.Fatal("invalid channel should fail")
	}
}

func TestUpdateUpToDate(t *testing.T) {
	asset := tarGzWithBinary(t, []byte("new-binary"))
	fixture := newUpdateServer(t, "v0.1.0", "tvctl_linux_amd64.tar.gz", asset, testChecksum(asset))
	executable := filepath.Join(t.TempDir(), "tvctl")
	if err := os.WriteFile(executable, []byte("old-binary"), 0o755); err != nil {
		t.Fatal(err)
	}

	data, text, err := runUpdateWith(context.Background(), nil, fixture.updater(t, executable))
	if err != nil {
		t.Fatal(err)
	}
	update := data.(UpdateData)
	if !update.UpToDate || update.Updated {
		t.Fatalf("unexpected update data: %+v", update)
	}
	if !strings.Contains(text, "up to date") {
		t.Fatalf("unexpected text: %s", text)
	}
	if fixture.downloads != 0 {
		t.Fatalf("downloads = %d, want 0", fixture.downloads)
	}
}

func TestUpdateInstallsVerifiedAsset(t *testing.T) {
	asset := tarGzWithBinary(t, []byte("new-binary"))
	fixture := newUpdateServer(t, "v0.2.0", "tvctl_linux_amd64.tar.gz", asset, testChecksum(asset))
	executable := filepath.Join(t.TempDir(), "tvctl")
	if err := os.WriteFile(executable, []byte("old-binary"), 0o700); err != nil {
		t.Fatal(err)
	}

	data, text, err := runUpdateWith(context.Background(), nil, fixture.updater(t, executable))
	if err != nil {
		t.Fatal(err)
	}
	update := data.(UpdateData)
	if !update.Updated || update.UpToDate || update.Asset != "tvctl_linux_amd64.tar.gz" {
		t.Fatalf("unexpected update data: %+v", update)
	}
	if !strings.Contains(text, "updated:") {
		t.Fatalf("unexpected text: %s", text)
	}

	content, err := os.ReadFile(executable)
	if err != nil {
		t.Fatal(err)
	}
	if string(content) != "new-binary" {
		t.Fatalf("executable = %q, want new-binary", content)
	}
	info, err := os.Stat(executable)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o700 {
		t.Fatalf("mode = %o, want 700", info.Mode().Perm())
	}
}

func TestUpdateInstallsZipOnWindows(t *testing.T) {
	asset := zipWithBinary(t, "tvctl.exe", []byte("new-windows-binary"))
	fixture := newUpdateServer(t, "v0.2.0", "tvctl_windows_amd64.zip", asset, testChecksum(asset))
	executable := filepath.Join(t.TempDir(), "tvctl.exe")
	if err := os.WriteFile(executable, []byte("old-binary"), 0o755); err != nil {
		t.Fatal(err)
	}

	u := fixture.updater(t, executable)
	u.goos = "windows"
	u.goarch = "amd64"
	data, _, err := runUpdateWith(context.Background(), nil, u)
	if err != nil {
		t.Fatal(err)
	}
	update := data.(UpdateData)
	if !update.Updated || update.Asset != "tvctl_windows_amd64.zip" {
		t.Fatalf("unexpected update data: %+v", update)
	}

	content, err := os.ReadFile(executable + ".new")
	if err != nil {
		t.Fatal(err)
	}
	if string(content) != "new-windows-binary" {
		t.Fatalf("new executable = %q", content)
	}
	if !strings.Contains(update.Note, ".new") {
		t.Fatalf("note = %q, want .new replacement hint", update.Note)
	}
}

func TestUpdateRejectsChecksumMismatch(t *testing.T) {
	asset := tarGzWithBinary(t, []byte("new-binary"))
	fixture := newUpdateServer(t, "v0.2.0", "tvctl_linux_amd64.tar.gz", asset, strings.Repeat("0", 64))
	executable := filepath.Join(t.TempDir(), "tvctl")
	if err := os.WriteFile(executable, []byte("old-binary"), 0o755); err != nil {
		t.Fatal(err)
	}

	_, _, err := runUpdateWith(context.Background(), nil, fixture.updater(t, executable))
	if !errors.Is(err, tvbox.ErrUpdate) {
		t.Fatalf("err = %v, want ErrUpdate", err)
	}
	content, _ := os.ReadFile(executable)
	if string(content) != "old-binary" {
		t.Fatalf("executable was replaced despite checksum mismatch: %q", content)
	}
}

func TestLocalCommandDoesNotRequireHost(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("TVBOX_HOST", "")

	registry := tvbox.NewRegistry()
	if err := registry.RegisterCommand(tvbox.Command{
		Name:    "local",
		Usage:   "local",
		Summary: "local command",
		Local:   true,
		Run: func(_ context.Context, client *tvbox.Client, _ []string) (any, string, error) {
			if client != nil {
				t.Fatal("local command unexpectedly received a client")
			}
			return map[string]bool{"ok": true}, "ok", nil
		},
	}); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	code := Run(context.Background(), []string{"-json", "local"}, registry, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("exit=%d stderr=%s", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), `"ok": true`) {
		t.Fatalf("unexpected output: %s", stdout.String())
	}
}
