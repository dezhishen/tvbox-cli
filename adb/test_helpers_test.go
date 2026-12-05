package adb

import (
	"archive/zip"
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

type fakeRunner struct {
	outputs map[string]string
	calls   []string
}

func (f *fakeRunner) Run(_ context.Context, name string, args ...string) ([]byte, []byte, error) {
	if len(args) >= 2 && args[0] == "-s" {
		args = args[2:]
	}
	key := strings.Join(args, " ")
	f.calls = append(f.calls, key)
	if output, ok := f.outputs[key]; ok {
		return []byte(output), nil, nil
	}
	return nil, nil, nil
}

func writeFakeADB(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), binaryName())
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestDownload(t *testing.T) {
	var archive bytes.Buffer
	writer := zip.NewWriter(&archive)
	entry, err := writer.Create("platform-tools/adb")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := entry.Write([]byte("fake adb")); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(archive.Bytes())
	}))
	defer server.Close()

	dir := filepath.Join(t.TempDir(), "adb")
	path, err := Download(context.Background(), dir, DownloadOptions{
		GOOS:   "linux",
		Client: server.Client(),
		URL:    server.URL + "/platform-tools.zip",
	})
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "fake adb" {
		t.Fatalf("downloaded adb = %q", data)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && info.Mode()&0o111 == 0 {
		t.Fatal("downloaded adb is not executable")
	}
}
