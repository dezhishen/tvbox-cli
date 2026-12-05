package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	v5x "github.com/dezhishen/tvbox-cli/adapters/v5x"
	"github.com/dezhishen/tvbox-cli/adb"
	tvbox "github.com/dezhishen/tvbox-cli/tvbox"
)

const adbSearchUI = `<?xml version="1.0" encoding="UTF-8"?>
<hierarchy rotation="0">
  <node index="0" text="" class="android.widget.FrameLayout" clickable="false" bounds="[0,0][1920,1080]">
    <node index="0" text="" class="android.widget.LinearLayout" clickable="true" bounds="[100,200][700,300]">
      <node index="0" text="犬夜叉" clickable="false" bounds="[120,210][500,250]" />
      <node index="1" text="小雅" clickable="false" bounds="[120,250][500,290]" />
    </node>
    <node index="1" text="" class="android.widget.LinearLayout" clickable="true" bounds="[100,320][700,420]">
      <node index="0" text="犬夜叉" clickable="false" bounds="[120,330][500,370]" />
      <node index="1" text="比特" clickable="false" bounds="[120,370][500,410]" />
    </node>
  </node>
</hierarchy>`

func writeFakeADB(t *testing.T) (script, logPath, xmlPath string) {
	t.Helper()
	dir := t.TempDir()
	logPath = filepath.Join(dir, "adb.log")
	xmlPath = filepath.Join(dir, "window.xml")
	if err := os.WriteFile(xmlPath, []byte(adbSearchUI), 0o600); err != nil {
		t.Fatal(err)
	}
	script = filepath.Join(dir, "adb")
	content := `#!/bin/sh
if [ "$1" = "-s" ]; then shift 2; fi
printf '%s\n' "$*" >> "$FAKE_ADB_LOG"
case "$1" in
  version) echo "Android Debug Bridge version 1.0.41" ;;
  devices) printf 'List of devices attached\n127.0.0.1:5555\tdevice\n' ;;
  start-server|connect) echo ok ;;
  shell)
    case "$2" in
      uiautomator) echo "UI hierchary dumped" ;;
      cat) cat "$FAKE_ADB_XML" ;;
      input) ;;
    esac ;;
  exec-out) cat "$FAKE_ADB_XML" ;;
esac
`
	if err := os.WriteFile(script, []byte(content), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FAKE_ADB_LOG", logPath)
	t.Setenv("FAKE_ADB_XML", xmlPath)
	return script, logPath, xmlPath
}

func newADBRegistry(t *testing.T) *tvbox.Registry {
	t.Helper()
	registry := tvbox.NewRegistry()
	if err := v5x.Register(registry); err != nil {
		t.Fatal(err)
	}
	if err := Register(registry); err != nil {
		t.Fatal(err)
	}
	return registry
}

func writeADBConfig(t *testing.T, script, host string, port int) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	content := fmt.Sprintf("host: %s\nport: %d\nversion: 5.9.0\nadb:\n  enabled: true\n  path: %s\n  host: %s\n  port: 5555\n  timeout: 2s\n  wait: 10ms\n",
		host, port, script, host)
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func newTVBoxHTTPServer(t *testing.T) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/action":
			_, _ = w.Write([]byte("OK"))
		case "/media":
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			_, _ = w.Write([]byte(`{"state":3,"speed":1,"duration":100000,"position":1000,"url":"http://example/x","title":"犬夜叉","artist":"第1集"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	return server
}

func TestCLIADBSearchAndIndexPlay(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake adb shell script is POSIX-only")
	}
	script, logPath, _ := writeFakeADB(t)
	server := newTVBoxHTTPServer(t)
	parsed, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(parsed.Port())
	if err != nil {
		t.Fatal(err)
	}
	configPath := writeADBConfig(t, script, parsed.Hostname(), port)
	registry := newADBRegistry(t)

	var stdout, stderr bytes.Buffer
	code := RunWithInput(context.Background(), []string{"-c", configPath, "-json", "search", "犬夜叉"}, registry, strings.NewReader(""), &stdout, &stderr)
	if code != 0 {
		t.Fatalf("search exit=%d stderr=%s", code, stderr.String())
	}
	var searchEnvelope struct {
		OK   bool       `json:"ok"`
		Data SearchData `json:"data"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &searchEnvelope); err != nil {
		t.Fatal(err)
	}
	if !searchEnvelope.OK || searchEnvelope.Data.Mode != "adb" || len(searchEnvelope.Data.Results) != 2 {
		t.Fatalf("unexpected search data: %+v", searchEnvelope.Data)
	}
	if !strings.Contains(searchEnvelope.Data.Results[1].Text, "比特") {
		t.Fatalf("second result = %+v", searchEnvelope.Data.Results[1])
	}

	stdout.Reset()
	stderr.Reset()
	code = RunWithInput(context.Background(), []string{"-c", configPath, "-json", "play-result", "index", "2", "--delay", "0"}, registry, strings.NewReader(""), &stdout, &stderr)
	if code != 0 {
		t.Fatalf("play-result exit=%d stderr=%s", code, stderr.String())
	}
	var playEnvelope struct {
		OK   bool           `json:"ok"`
		Data PlayResultData `json:"data"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &playEnvelope); err != nil {
		t.Fatal(err)
	}
	if !playEnvelope.OK || !playEnvelope.Data.PressedOK || !playEnvelope.Data.Verified {
		t.Fatalf("unexpected play data: %+v", playEnvelope.Data)
	}
	if playEnvelope.Data.Selected == nil || !strings.Contains(playEnvelope.Data.Selected.Text, "比特") {
		t.Fatalf("selected = %+v", playEnvelope.Data.Selected)
	}
	logData, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(logData), "input tap 400 370") {
		t.Fatalf("adb log missing tap:\n%s", logData)
	}
}

func TestPlayResultKeywordInteractiveChoice(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake adb shell script is POSIX-only")
	}
	script, logPath, _ := writeFakeADB(t)
	server := newTVBoxHTTPServer(t)
	parsed, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(parsed.Port())
	if err != nil {
		t.Fatal(err)
	}
	registry := newADBRegistry(t)
	client, err := tvbox.New(tvbox.Options{Host: parsed.Hostname(), Port: port, Version: "5.9.0"}, registry)
	if err != nil {
		t.Fatal(err)
	}
	settings := settings{
		Host: parsed.Hostname(),
		Port: port,
		ADB: adb.Config{
			Enabled: true, Path: script, Host: parsed.Hostname(), Port: 5555,
			Timeout: 2 * time.Second, Wait: 10 * time.Millisecond,
		},
		ConfigPath: filepath.Join(t.TempDir(), "config.yaml"),
	}
	var stderr bytes.Buffer
	ctx := withCommandEnv(context.Background(), &commandEnv{
		Settings: settings, In: strings.NewReader("2\n"), Err: &stderr, Interactive: true,
	})
	data, _, err := playResultByKeyword(ctx, client, settings, playResultOptions{
		mode: playResultKeyword, keyword: "犬夜叉", delay: 0,
	})
	if err != nil {
		t.Fatal(err)
	}
	result := data.(PlayResultData)
	if result.Selected == nil || !strings.Contains(result.Selected.Text, "比特") || !result.Verified {
		t.Fatalf("unexpected result: %+v", result)
	}
	if !strings.Contains(stderr.String(), "选择序号") {
		t.Fatalf("missing prompt: %q", stderr.String())
	}
	logData, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(logData), "input tap 400 370") {
		t.Fatalf("adb log missing tap:\n%s", logData)
	}
}

func TestCLIADBKeywordNeedsChoice(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake adb shell script is POSIX-only")
	}
	script, logPath, _ := writeFakeADB(t)
	server := newTVBoxHTTPServer(t)
	parsed, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(parsed.Port())
	if err != nil {
		t.Fatal(err)
	}
	configPath := writeADBConfig(t, script, parsed.Hostname(), port)
	registry := newADBRegistry(t)

	var stdout, stderr bytes.Buffer
	code := RunWithInput(context.Background(), []string{"-c", configPath, "-json", "play-result", "keyword", "犬夜叉"}, registry, strings.NewReader(""), &stdout, &stderr)
	if code != 0 {
		t.Fatalf("exit=%d stderr=%s", code, stderr.String())
	}
	var envelope struct {
		OK   bool           `json:"ok"`
		Data PlayResultData `json:"data"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &envelope); err != nil {
		t.Fatal(err)
	}
	if !envelope.Data.NeedsChoice || len(envelope.Data.Results) != 2 || envelope.Data.PressedOK {
		t.Fatalf("unexpected keyword data: %+v", envelope.Data)
	}
	logData, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(logData), "input tap") {
		t.Fatalf("should not tap before choosing:\n%s", logData)
	}
}
