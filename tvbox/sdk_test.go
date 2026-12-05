package tvbox_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/dezhishen/tvbox-cli/adapters/v5x"
	"github.com/dezhishen/tvbox-cli/cli"
	tvbox "github.com/dezhishen/tvbox-cli/tvbox"
)

type fakeBox struct {
	mu            sync.Mutex
	state         int
	position      int64
	duration      int64
	html          string
	versionHeader string
	noopControl   bool
	keyStatus     int
	actions       []url.Values
	keys          []url.Values
}

func newFakeBox() *fakeBox {
	return &fakeBox{
		state:    int(tvbox.StatePlaying),
		position: 1000,
		duration: 4000,
		html:     `<html><head><title>影視</title></head><body>TVBox</body></html>`,
	}
}

func (f *fakeBox) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/":
		if f.versionHeader != "" {
			w.Header().Set("X-TVBox-Version", f.versionHeader)
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = io.WriteString(w, f.html)
	case "/media":
		f.mu.Lock()
		state, position, duration := f.state, f.position, f.duration
		f.mu.Unlock()

		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		if state == int(tvbox.StateIdle) {
			_, _ = io.WriteString(w, "{}")
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"state":    state,
			"speed":    1.0,
			"duration": duration,
			"position": position,
			"url":      "http://example.test/video.mp4",
			"title":    "Doctor X",
			"artist":   "S01E09.mp4",
			"artwork":  "http://example.test/cover.jpg",
		})
	case "/action":
		_ = r.ParseForm()
		f.mu.Lock()
		form := cloneValues(r.Form)
		f.actions = append(f.actions, form)
		if !f.noopControl {
			switch form.Get("do") {
			case "control":
				switch form.Get("type") {
				case "play":
					f.state = int(tvbox.StatePlaying)
				case "pause":
					f.state = int(tvbox.StatePaused)
				case "stop":
					f.state = int(tvbox.StateIdle)
				}
			}
		}
		f.mu.Unlock()
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = io.WriteString(w, "OK")
	case "/remote/key":
		if f.keyStatus != 0 {
			http.Error(w, "not found", f.keyStatus)
			return
		}
		_ = r.ParseForm()
		f.mu.Lock()
		f.keys = append(f.keys, cloneValues(r.Form))
		f.mu.Unlock()
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_, _ = io.WriteString(w, `{"accepted":true,"holding":false}`)
	default:
		http.NotFound(w, r)
	}
}

func cloneValues(values url.Values) url.Values {
	out := make(url.Values, len(values))
	for key, vals := range values {
		out[key] = append([]string(nil), vals...)
	}
	return out
}

func (f *fakeBox) setState(state int) {
	f.mu.Lock()
	f.state = state
	f.mu.Unlock()
}

func (f *fakeBox) lastAction() url.Values {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.actions) == 0 {
		return nil
	}
	return cloneValues(f.actions[len(f.actions)-1])
}

func (f *fakeBox) actionCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.actions)
}

func (f *fakeBox) lastKey() url.Values {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.keys) == 0 {
		return nil
	}
	return cloneValues(f.keys[len(f.keys)-1])
}

func newTestClient(t *testing.T, box *fakeBox, mutate func(*tvbox.Options)) (*tvbox.Client, *tvbox.Registry) {
	t.Helper()
	server := httptest.NewServer(box)
	t.Cleanup(server.Close)

	parsed, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(parsed.Port())
	if err != nil {
		t.Fatal(err)
	}

	registry := tvbox.NewRegistry()
	if err := v5x.Register(registry); err != nil {
		t.Fatal(err)
	}

	opts := tvbox.Options{
		Host:           parsed.Hostname(),
		Port:           port,
		Timeout:        2 * time.Second,
		VersionTTL:     time.Minute,
		VerifyAttempts: 3,
		VerifyInterval: 20 * time.Millisecond,
	}
	if mutate != nil {
		mutate(&opts)
	}

	client, err := tvbox.New(opts, registry)
	if err != nil {
		t.Fatal(err)
	}
	return client, registry
}

func TestStatus(t *testing.T) {
	box := newFakeBox()
	client, _ := newTestClient(t, box, nil)
	ctx := context.Background()

	session, err := client.Status(ctx)
	if err != nil {
		t.Fatalf("status: %v", err)
	}
	if session == nil {
		t.Fatal("expected a playing session")
	}
	if session.State != tvbox.StatePlaying || !session.Playing || session.StateCode != 3 {
		t.Fatalf("unexpected state: %+v", session)
	}
	if session.Progress != 0.25 {
		t.Fatalf("progress = %v, want 0.25", session.Progress)
	}
	if session.Episode != "S01E09.mp4" || session.Title != "Doctor X" {
		t.Fatalf("unexpected normalized fields: %+v", session)
	}

	box.setState(int(tvbox.StateIdle))
	session, err = client.Status(ctx)
	if err != nil {
		t.Fatalf("idle status: %v", err)
	}
	if session != nil {
		t.Fatalf("idle session = %+v, want nil", session)
	}
}

func TestControlAndVerifyPause(t *testing.T) {
	box := newFakeBox()
	client, _ := newTestClient(t, box, nil)

	result, err := client.ControlAndVerify(context.Background(), tvbox.ActionPause)
	if err != nil {
		t.Fatalf("pause: %v", err)
	}
	if !result.Sent || !result.Verified {
		t.Fatalf("expected sent+verified, got %+v", result)
	}
	if result.After == nil || result.After.State != tvbox.StatePaused {
		t.Fatalf("after = %+v, want paused", result.After)
	}
}

func TestControlAndVerifyFailure(t *testing.T) {
	box := newFakeBox()
	box.noopControl = true
	client, _ := newTestClient(t, box, nil)

	result, err := client.ControlAndVerify(context.Background(), tvbox.ActionPause)
	if !errors.Is(err, tvbox.ErrVerifyFailed) {
		t.Fatalf("err = %v, want ErrVerifyFailed", err)
	}
	var verifyErr *tvbox.VerifyError
	if !errors.As(err, &verifyErr) {
		t.Fatalf("err = %T, want *VerifyError", err)
	}
	if !result.Sent || result.Verified {
		t.Fatalf("unexpected result: %+v", result)
	}
	if result.Before == nil || result.After == nil || result.After.State != tvbox.StatePlaying {
		t.Fatalf("before/after snapshots missing: %+v", result)
	}
}

func TestControlRequiresSession(t *testing.T) {
	box := newFakeBox()
	box.setState(int(tvbox.StateIdle))
	client, _ := newTestClient(t, box, nil)

	_, err := client.ControlAndVerify(context.Background(), tvbox.ActionPause)
	if !errors.Is(err, tvbox.ErrNoSession) {
		t.Fatalf("err = %v, want ErrNoSession", err)
	}
	if box.actionCount() != 0 {
		t.Fatalf("control was sent despite no session: %v", box.lastAction())
	}
}

func TestSearchPercentEncodesUTF8(t *testing.T) {
	box := newFakeBox()
	client, _ := newTestClient(t, box, nil)

	if err := client.Search(context.Background(), "犬夜叉"); err != nil {
		t.Fatalf("search: %v", err)
	}
	action := box.lastAction()
	if action.Get("do") != "search" {
		t.Fatalf("do = %q, want search", action.Get("do"))
	}
	if action.Get("word") != "犬夜叉" {
		t.Fatalf("word = %q, want 犬夜叉", action.Get("word"))
	}
}

func TestSendRemoteKey(t *testing.T) {
	box := newFakeBox()
	client, _ := newTestClient(t, box, nil)

	result, err := client.SendKey(context.Background(), tvbox.RemoteDown, tvbox.KeyPress, "")
	if err != nil {
		t.Fatalf("send key: %v", err)
	}
	if !result.Accepted || result.Holding {
		t.Fatalf("unexpected key result: %+v", result)
	}
	form := box.lastKey()
	if form.Get("key") != "down" || form.Get("action") != "press" {
		t.Fatalf("unexpected remote key form: %v", form)
	}
}

func TestMissingRemoteKeyEndpointIsUnsupported(t *testing.T) {
	box := newFakeBox()
	box.keyStatus = http.StatusNotFound
	client, _ := newTestClient(t, box, nil)

	_, err := client.SendKey(context.Background(), tvbox.RemoteOK, tvbox.KeyPress, "")
	if !errors.Is(err, tvbox.ErrUnsupported) {
		t.Fatalf("err = %v, want ErrUnsupported", err)
	}
	var unsupported *tvbox.UnsupportedError
	if !errors.As(err, &unsupported) || unsupported.Capability != tvbox.CapKey {
		t.Fatalf("unexpected unsupported error: %+v", err)
	}
}

func TestLegacyRemoteKeyUnsupported(t *testing.T) {
	box := newFakeBox()
	client, _ := newTestClient(t, box, func(opts *tvbox.Options) {
		opts.Version = "5.6.3"
	})

	_, err := client.SendKey(context.Background(), tvbox.RemoteOK, tvbox.KeyPress, "")
	if !errors.Is(err, tvbox.ErrUnsupported) {
		t.Fatalf("err = %v, want ErrUnsupported", err)
	}
}

func TestVersionFromHeader(t *testing.T) {
	box := newFakeBox()
	box.versionHeader = "5.9.1"
	client, _ := newTestClient(t, box, nil)

	info, err := client.VersionInfo(context.Background())
	if err != nil {
		t.Fatalf("version: %v", err)
	}
	if info.Source != "header" || info.Version.String() != "5.9.1" {
		t.Fatalf("unexpected version info: %+v", info)
	}
}

func TestVersionFromHTML(t *testing.T) {
	box := newFakeBox()
	box.html = `<html><script>var version = "5.9.0";</script></html>`
	client, _ := newTestClient(t, box, nil)

	info, err := client.VersionInfo(context.Background())
	if err != nil {
		t.Fatalf("version: %v", err)
	}
	if info.Source != "html" || info.Version.String() != "5.9.0" {
		t.Fatalf("unexpected version info: %+v", info)
	}
}

func TestUnknownVersionFallsBackToModern(t *testing.T) {
	box := newFakeBox()
	client, _ := newTestClient(t, box, nil)
	ctx := context.Background()

	info, err := client.VersionInfo(ctx)
	if err != nil {
		t.Fatalf("version: %v", err)
	}
	if info.Source != "unknown" || info.Version.Known {
		t.Fatalf("expected unknown version, got %+v", info)
	}

	session, err := client.Status(ctx)
	if err != nil {
		t.Fatalf("status with unknown version: %v", err)
	}
	if session == nil || session.State != tvbox.StatePlaying {
		t.Fatalf("unexpected session: %+v", session)
	}
}

func TestLegacyVersionIsUnsupportedForMediaAndControl(t *testing.T) {
	box := newFakeBox()
	client, _ := newTestClient(t, box, func(opts *tvbox.Options) {
		opts.Version = "5.6.3"
	})
	ctx := context.Background()

	_, err := client.Status(ctx)
	if !errors.Is(err, tvbox.ErrUnsupported) {
		t.Fatalf("err = %v, want ErrUnsupported", err)
	}
	var unsupported *tvbox.UnsupportedError
	if !errors.As(err, &unsupported) {
		t.Fatalf("err = %T, want *UnsupportedError", err)
	}
	if unsupported.Capability != tvbox.CapStatus || unsupported.Version.String() != "5.6.3" {
		t.Fatalf("unexpected unsupported error: %+v", unsupported)
	}

	// Search is still supported by the legacy adapter.
	if err := client.Search(ctx, "犬夜叉"); err != nil {
		t.Fatalf("legacy search: %v", err)
	}
	if _, err := client.Refresh(ctx, tvbox.RefreshHome, tvbox.RefreshOptions{}); err != nil {
		t.Fatalf("legacy refresh: %v", err)
	}
}

func TestLegacyCapabilityMatrix(t *testing.T) {
	box := newFakeBox()
	client, _ := newTestClient(t, box, func(opts *tvbox.Options) {
		opts.Version = "5.6.3"
	})

	capabilities, err := client.Capabilities(context.Background())
	if err != nil {
		t.Fatalf("capabilities: %v", err)
	}
	byName := make(map[tvbox.Capability]tvbox.CapabilityInfo)
	for _, capability := range capabilities {
		byName[capability.Capability] = capability
	}

	if byName[tvbox.CapStatus].Supported {
		t.Fatal("status should be unsupported on 5.6.3")
	}
	if !byName[tvbox.CapSearch].Supported || byName[tvbox.CapSearch].Adapter != "v5x-legacy" {
		t.Fatalf("search capability = %+v", byName[tvbox.CapSearch])
	}
	if !byName[tvbox.CapRefresh].Supported {
		t.Fatal("refresh should be supported on 5.6.3")
	}
	if byName[tvbox.CapControl].Supported || byName[tvbox.CapKey].Supported || byName[tvbox.CapDanmaku].Supported {
		t.Fatal("control/key/danmaku should be unsupported on 5.6.3")
	}
}

type fixedFactory struct{}

func (fixedFactory) Name() string                          { return "test-fixed" }
func (fixedFactory) Priority() int                         { return 1000 }
func (fixedFactory) Supports(v tvbox.Version) bool         { return v.String() == "9.9.9" }
func (fixedFactory) Provides() tvbox.CapSet                { return tvbox.NewCapSet(tvbox.CapStatus) }
func (fixedFactory) Create(*tvbox.Transport) tvbox.Adapter { return fixedAdapter{} }

type fixedAdapter struct{}

func (fixedAdapter) Name() string { return "test-fixed" }
func (fixedAdapter) Status(context.Context) (*tvbox.Session, error) {
	return &tvbox.Session{State: tvbox.StatePlaying, Title: "fixed"}, nil
}

func TestPluginInjection(t *testing.T) {
	box := newFakeBox()
	server := httptest.NewServer(box)
	t.Cleanup(server.Close)
	parsed, _ := url.Parse(server.URL)
	port, _ := strconv.Atoi(parsed.Port())

	registry := tvbox.NewRegistry()
	if err := v5x.Register(registry); err != nil {
		t.Fatal(err)
	}
	if err := registry.RegisterAdapter(fixedFactory{}); err != nil {
		t.Fatal(err)
	}

	client, err := tvbox.New(tvbox.Options{
		Host:    parsed.Hostname(),
		Port:    port,
		Version: "9.9.9",
		Timeout: time.Second,
	}, registry)
	if err != nil {
		t.Fatal(err)
	}

	session, err := client.Status(context.Background())
	if err != nil {
		t.Fatalf("status: %v", err)
	}
	if session == nil || session.Title != "fixed" {
		t.Fatalf("plugin adapter was not used: %+v", session)
	}
}

func TestPortNotFound(t *testing.T) {
	registry := tvbox.NewRegistry()
	if err := v5x.Register(registry); err != nil {
		t.Fatal(err)
	}
	client, err := tvbox.New(tvbox.Options{
		Host:           "127.0.0.1",
		Port:           1,
		Timeout:        100 * time.Millisecond,
		DiscoveryStart: 1,
		DiscoveryEnd:   1,
	}, registry)
	if err != nil {
		t.Fatal(err)
	}

	_, err = client.Status(context.Background())
	if !errors.Is(err, tvbox.ErrPortNotFound) {
		t.Fatalf("err = %v, want ErrPortNotFound", err)
	}
}

func TestCLIStatusJSON(t *testing.T) {
	box := newFakeBox()
	server := httptest.NewServer(box)
	t.Cleanup(server.Close)
	parsed, _ := url.Parse(server.URL)

	registry := tvbox.NewRegistry()
	if err := v5x.Register(registry); err != nil {
		t.Fatal(err)
	}
	if err := cli.Register(registry); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	code := cli.Run(context.Background(), []string{
		"-host", parsed.Host, "-json", "status",
	}, registry, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("exit=%d stderr=%s", code, stderr.String())
	}

	var envelope struct {
		SchemaVersion string         `json:"schema_version"`
		CLIVersion    string         `json:"cli_version"`
		OK            bool           `json:"ok"`
		Command       string         `json:"command"`
		Data          cli.StatusData `json:"data"`
		Error         *struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &envelope); err != nil {
		t.Fatalf("decode output: %v\n%s", err, stdout.String())
	}
	if envelope.SchemaVersion != cli.JSONSchemaVersion || envelope.CLIVersion == "" {
		t.Fatalf("unexpected contract version: %+v", envelope)
	}
	if !envelope.OK || envelope.Command != "status" || envelope.Error != nil {
		t.Fatalf("unexpected envelope: %+v", envelope)
	}
	if !envelope.Data.Active || envelope.Data.Session == nil {
		t.Fatalf("expected active session: %+v", envelope.Data)
	}
	if envelope.Data.Session.Title != "Doctor X" || envelope.Data.Session.State != "playing" {
		t.Fatalf("unexpected data: %+v", envelope.Data.Session)
	}
}

func TestCLIUnsupportedExitCode(t *testing.T) {
	box := newFakeBox()
	server := httptest.NewServer(box)
	t.Cleanup(server.Close)
	parsed, _ := url.Parse(server.URL)

	registry := tvbox.NewRegistry()
	if err := v5x.Register(registry); err != nil {
		t.Fatal(err)
	}
	if err := cli.Register(registry); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	code := cli.Run(context.Background(), []string{
		"-host", parsed.Host, "-version", "5.6.3", "-json", "status",
	}, registry, &stdout, &stderr)
	if code != 4 {
		t.Fatalf("exit=%d, want 4; stderr=%s", code, stderr.String())
	}

	var envelope struct {
		SchemaVersion string `json:"schema_version"`
		CLIVersion    string `json:"cli_version"`
		OK            bool   `json:"ok"`
		Error         struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal(stderr.Bytes(), &envelope); err != nil {
		t.Fatalf("decode error output: %v\n%s", err, stderr.String())
	}
	if envelope.SchemaVersion != cli.JSONSchemaVersion || envelope.CLIVersion == "" {
		t.Fatalf("unexpected contract version: %+v", envelope)
	}
	if envelope.OK || envelope.Error.Code != "unsupported" {
		t.Fatalf("unexpected error envelope: %+v", envelope)
	}
}

func newCLITestRegistry(t *testing.T) *tvbox.Registry {
	t.Helper()
	t.Setenv("TVBOX_HOST", "")
	registry := tvbox.NewRegistry()
	if err := v5x.Register(registry); err != nil {
		t.Fatal(err)
	}
	if err := cli.Register(registry); err != nil {
		t.Fatal(err)
	}
	return registry
}

func writeConfig(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestCLIConfigFile(t *testing.T) {
	box := newFakeBox()
	server := httptest.NewServer(box)
	t.Cleanup(server.Close)
	parsed, _ := url.Parse(server.URL)
	port, _ := strconv.Atoi(parsed.Port())

	configPath := filepath.Join(t.TempDir(), "config.yaml")
	writeConfig(t, configPath, fmt.Sprintf(
		"host: %s\nport: %d\nversion: 5.9.0\ntimeout: 2s\njson: true\n",
		parsed.Hostname(), port,
	))

	registry := newCLITestRegistry(t)
	var stdout, stderr bytes.Buffer
	code := cli.Run(context.Background(), []string{"-c", configPath, "status"}, registry, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("exit=%d stderr=%s", code, stderr.String())
	}

	var envelope struct {
		OK   bool           `json:"ok"`
		Data cli.StatusData `json:"data"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &envelope); err != nil {
		t.Fatalf("decode output: %v\n%s", err, stdout.String())
	}
	if !envelope.OK || !envelope.Data.Active || envelope.Data.Session == nil {
		t.Fatalf("config file was not applied: %+v", envelope)
	}
}

func TestCLIConfigFlagPrecedence(t *testing.T) {
	box := newFakeBox()
	server := httptest.NewServer(box)
	t.Cleanup(server.Close)
	parsed, _ := url.Parse(server.URL)
	port, _ := strconv.Atoi(parsed.Port())

	configPath := filepath.Join(t.TempDir(), "config.yaml")
	writeConfig(t, configPath, "host: 127.0.0.1\nport: 1\njson: true\n")

	registry := newCLITestRegistry(t)
	var stdout, stderr bytes.Buffer
	code := cli.Run(context.Background(), []string{
		"-c", configPath,
		"-host", parsed.Hostname(),
		"-port", strconv.Itoa(port),
		"-json=false",
		"status",
	}, registry, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("exit=%d stderr=%s", code, stderr.String())
	}
	if bytes.HasPrefix(bytes.TrimSpace(stdout.Bytes()), []byte("{")) {
		t.Fatalf("expected human output after -json=false, got %s", stdout.String())
	}
	if !bytes.Contains(stdout.Bytes(), []byte("playing")) {
		t.Fatalf("unexpected human output: %s", stdout.String())
	}
}

func TestCLIDefaultConfigPath(t *testing.T) {
	box := newFakeBox()
	server := httptest.NewServer(box)
	t.Cleanup(server.Close)
	parsed, _ := url.Parse(server.URL)
	port, _ := strconv.Atoi(parsed.Port())

	home := t.TempDir()
	t.Setenv("HOME", home)
	configPath := filepath.Join(home, "tvbox-cli", "config.yaml")
	writeConfig(t, configPath, fmt.Sprintf(
		"host: %s\nport: %d\njson: true\n", parsed.Hostname(), port,
	))

	registry := newCLITestRegistry(t)
	var stdout, stderr bytes.Buffer
	code := cli.Run(context.Background(), []string{"status"}, registry, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("exit=%d stderr=%s", code, stderr.String())
	}
	if !bytes.Contains(stdout.Bytes(), []byte(`"active": true`)) {
		t.Fatalf("default config path was not used: %s", stdout.String())
	}
}

func TestCLIExplicitMissingConfig(t *testing.T) {
	registry := newCLITestRegistry(t)
	var stdout, stderr bytes.Buffer
	code := cli.Run(context.Background(), []string{
		"-c", filepath.Join(t.TempDir(), "missing.yaml"),
		"-json", "status",
	}, registry, &stdout, &stderr)
	if code != 2 {
		t.Fatalf("exit=%d, want 2; stderr=%s", code, stderr.String())
	}

	var envelope struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal(stderr.Bytes(), &envelope); err != nil {
		t.Fatalf("decode error output: %v\n%s", err, stderr.String())
	}
	if envelope.Error.Code != "config" {
		t.Fatalf("error code = %q, want config", envelope.Error.Code)
	}
}

func TestPluginInitRegistration(t *testing.T) {
	registry := tvbox.DefaultRegistry()
	if _, ok := registry.LookupCommand("status"); !ok {
		t.Fatal("cli init() did not register built-in commands")
	}
	version, err := tvbox.ParseVersion("5.9.0")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := registry.Resolve(version, tvbox.CapStatus); err != nil {
		t.Fatalf("v5x init() did not register adapters: %v", err)
	}
}

func TestParseVersion(t *testing.T) {
	cases := []struct {
		raw  string
		want string
	}{
		{"5.9.0", "5.9.0"},
		{"v5.8.9", "5.8.9"},
		{"5.8.9-beta", "5.8.9"},
		{"5.6", "5.6.0"},
	}
	for _, testCase := range cases {
		version, err := tvbox.ParseVersion(testCase.raw)
		if err != nil {
			t.Fatalf("ParseVersion(%q): %v", testCase.raw, err)
		}
		if version.String() != testCase.want {
			t.Fatalf("ParseVersion(%q) = %s, want %s", testCase.raw, version, testCase.want)
		}
	}
	if _, err := tvbox.ParseVersion("not-a-version"); err == nil {
		t.Fatal("expected error for invalid version")
	}

	newer, err := tvbox.ParseVersion("5.9.0")
	if err != nil {
		t.Fatal(err)
	}
	older, err := tvbox.ParseVersion("5.8.9")
	if err != nil {
		t.Fatal(err)
	}
	if !newer.AtLeast(5, 8, 0) || newer.Compare(older) <= 0 || !older.Before(5, 9, 0) {
		t.Fatalf("version comparisons are wrong: %s vs %s", newer, older)
	}
}
