package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"

	v5x "github.com/dezhishen/tvbox-cli/adapters/v5x"
	tvbox "github.com/dezhishen/tvbox-cli/tvbox"
)

func TestBuildPlayResultKeys(t *testing.T) {
	tests := []struct {
		name string
		opts playResultOptions
		want []tvbox.RemoteKey
	}{
		{
			name: "origin",
			opts: playResultOptions{row: 1, col: 1, startRow: 1, startCol: 1},
			want: []tvbox.RemoteKey{tvbox.RemoteOK},
		},
		{
			name: "down then right",
			opts: playResultOptions{row: 2, col: 3, startRow: 1, startCol: 1},
			want: []tvbox.RemoteKey{tvbox.RemoteDown, tvbox.RemoteRight, tvbox.RemoteRight, tvbox.RemoteOK},
		},
		{
			name: "up and left",
			opts: playResultOptions{row: 3, col: 2, startRow: 4, startCol: 3},
			want: []tvbox.RemoteKey{tvbox.RemoteUp, tvbox.RemoteLeft, tvbox.RemoteOK},
		},
		{
			name: "right first",
			opts: playResultOptions{row: 2, col: 3, startRow: 1, startCol: 1, rightFirst: true},
			want: []tvbox.RemoteKey{tvbox.RemoteRight, tvbox.RemoteRight, tvbox.RemoteDown, tvbox.RemoteOK},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got := buildPlayResultKeys(test.opts)
			if len(got) != len(test.want) {
				t.Fatalf("keys = %v, want %v", got, test.want)
			}
			for index := range got {
				if got[index] != test.want[index] {
					t.Fatalf("keys = %v, want %v", got, test.want)
				}
			}
		})
	}
}

func TestParsePlayResultArgs(t *testing.T) {
	opts, err := parsePlayResultArgs([]string{"2", "3", "--start-row", "0", "--start-col", "2", "--right-first", "--delay", "0"})
	if err != nil {
		t.Fatal(err)
	}
	if opts.row != 2 || opts.col != 3 || opts.startRow != 0 || opts.startCol != 2 {
		t.Fatalf("unexpected options: %+v", opts)
	}
	if !opts.rightFirst || opts.delay != 0 {
		t.Fatalf("unexpected options: %+v", opts)
	}

	if _, err := parsePlayResultArgs([]string{"0", "1"}); err == nil {
		t.Fatal("row 0 should fail")
	}
	if _, err := parsePlayResultArgs([]string{"keyword"}); err == nil {
		t.Fatal("missing keyword should fail")
	}
	if _, err := parsePlayResultArgs([]string{"1", "1", "--delay"}); err == nil {
		t.Fatal("missing delay value should fail")
	}

	cases := []struct {
		args []string
		mode playResultMode
	}{
		{[]string{"1"}, playResultIndex},
		{[]string{"index", "3"}, playResultIndex},
		{[]string{"keyword", "犬夜叉"}, playResultKeyword},
		{[]string{"犬夜叉"}, playResultKeyword},
		{[]string{"row", "2", "3"}, playResultRowCol},
	}
	for _, test := range cases {
		parsed, err := parsePlayResultArgs(test.args)
		if err != nil {
			t.Fatalf("%v: %v", test.args, err)
		}
		if parsed.mode != test.mode {
			t.Fatalf("%v: mode=%s want=%s", test.args, parsed.mode, test.mode)
		}
	}

	parsed, err := parsePlayResultArgs([]string{"keyword", "犬夜叉", "--choice", "2"})
	if err != nil || parsed.choice != 2 {
		t.Fatalf("choice parse: %+v err=%v", parsed, err)
	}
}

func TestIsInteractiveDevNull(t *testing.T) {
	file, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if isInteractive(file) {
		t.Fatal("os.DevNull should not be treated as an interactive terminal")
	}
}

func TestFilterSearchItems(t *testing.T) {
	items := []searchItem{
		{Index: 1, Text: "犬夜叉 / 小雅"},
		{Index: 2, Text: "犬夜叉 / 比特"},
		{Index: 3, Text: "其他影片"},
	}
	matches := filterSearchItems(items, "犬夜叉")
	if len(matches) != 2 || matches[1].Index != 2 {
		t.Fatalf("unexpected matches: %+v", matches)
	}
}

func TestPromptChoice(t *testing.T) {
	var stderr bytes.Buffer
	ctx := withCommandEnv(context.Background(), &commandEnv{
		In:          strings.NewReader("2\n"),
		Err:         &stderr,
		Interactive: true,
	})
	items := []searchItem{{Index: 1, Text: "first"}, {Index: 2, Text: "second"}}
	selected, err := promptChoice(ctx, items)
	if err != nil {
		t.Fatal(err)
	}
	if selected.Text != "second" {
		t.Fatalf("selected = %+v", selected)
	}
	if !strings.Contains(stderr.String(), "选择序号") {
		t.Fatalf("prompt output = %q", stderr.String())
	}
}

type keyServer struct {
	server *httptest.Server
	mu     sync.Mutex
	keys   []url.Values
}

func newKeyServer(t *testing.T) *keyServer {
	t.Helper()
	fixture := &keyServer{}
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte("<html><head><title>TVBox</title></head><body>TVBox</body></html>"))
	})
	mux.HandleFunc("/remote/key", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		fixture.mu.Lock()
		fixture.keys = append(fixture.keys, r.Form)
		fixture.mu.Unlock()
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_, _ = w.Write([]byte(`{"accepted":true,"holding":false}`))
	})
	fixture.server = httptest.NewServer(mux)
	t.Cleanup(fixture.server.Close)
	return fixture
}

func (s *keyServer) hostPort(t *testing.T) (string, string) {
	t.Helper()
	parsed, err := url.Parse(s.server.URL)
	if err != nil {
		t.Fatal(err)
	}
	host, port, err := net.SplitHostPort(parsed.Host)
	if err != nil {
		t.Fatal(err)
	}
	return host, port
}

func (s *keyServer) sentKeys() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	keys := make([]string, 0, len(s.keys))
	for _, form := range s.keys {
		keys = append(keys, form.Get("key"))
	}
	return keys
}

func TestCLIPlayResult(t *testing.T) {
	fixture := newKeyServer(t)
	host, port := fixture.hostPort(t)
	t.Setenv("HOME", t.TempDir())
	t.Setenv("TVBOX_HOST", "")

	registry := tvbox.NewRegistry()
	if err := v5x.Register(registry); err != nil {
		t.Fatal(err)
	}
	if err := Register(registry); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	code := Run(context.Background(), []string{
		"-json", "-host", net.JoinHostPort(host, port), "-version", "5.9.0",
		"play-result", "2", "2", "--delay", "0",
	}, registry, &stdout, &stderr)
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
	if !envelope.OK || !envelope.Data.PressedOK || envelope.Data.DryRun {
		t.Fatalf("unexpected data: %+v", envelope.Data)
	}
	if got := strings.Join(fixture.sentKeys(), ","); got != "down,right,ok" {
		t.Fatalf("sent keys = %q", got)
	}
}

func TestCLIPlayResultDryRun(t *testing.T) {
	fixture := newKeyServer(t)
	host, port := fixture.hostPort(t)
	t.Setenv("HOME", t.TempDir())
	t.Setenv("TVBOX_HOST", "")

	registry := tvbox.NewRegistry()
	if err := v5x.Register(registry); err != nil {
		t.Fatal(err)
	}
	if err := Register(registry); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	code := Run(context.Background(), []string{
		"-host", net.JoinHostPort(host, port), "-version", "5.9.0",
		"play-result", "2", "2", "--dry-run",
	}, registry, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("exit=%d stderr=%s", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "down,right,ok") {
		t.Fatalf("output = %q", stdout.String())
	}
	if len(fixture.sentKeys()) != 0 {
		t.Fatalf("dry-run sent keys: %v", fixture.sentKeys())
	}
}
