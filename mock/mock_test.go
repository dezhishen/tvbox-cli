package mock_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/dezhishen/tvbox-cli/mock"
)

func newMockServer(t *testing.T) (*mock.Server, *httptest.Server) {
	t.Helper()
	server, err := mock.New(mock.Options{})
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(server)
	t.Cleanup(ts.Close)
	return server, ts
}

func get(t *testing.T, endpoint string) (int, http.Header, string) {
	t.Helper()
	resp, err := http.Get(endpoint)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, resp.Header, string(body)
}

func postForm(t *testing.T, endpoint string, form url.Values) (int, string) {
	t.Helper()
	resp, err := http.PostForm(endpoint, form)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, string(body)
}

func mediaState(t *testing.T, endpoint string) map[string]any {
	t.Helper()
	status, _, body := get(t, endpoint+"/media")
	if status != http.StatusOK {
		t.Fatalf("GET /media status = %d", status)
	}
	var media map[string]any
	if err := json.Unmarshal([]byte(body), &media); err != nil {
		t.Fatalf("decode /media: %v (%s)", err, body)
	}
	return media
}

func TestMediaAndControlFlow(t *testing.T) {
	_, ts := newMockServer(t)

	media := mediaState(t, ts.URL)
	if int(media["state"].(float64)) != 3 {
		t.Fatalf("initial state = %v, want 3", media["state"])
	}
	position := media["position"].(float64)

	status, body := postForm(t, ts.URL+"/action", url.Values{
		"do": {"control"}, "type": {"pause"},
	})
	if status != http.StatusOK || body != "OK" {
		t.Fatalf("pause = %d %q", status, body)
	}
	media = mediaState(t, ts.URL)
	if int(media["state"].(float64)) != 2 {
		t.Fatalf("paused state = %v, want 2", media["state"])
	}
	if media["position"].(float64) != position {
		t.Fatalf("pause changed position: %v -> %v", position, media["position"])
	}

	postForm(t, ts.URL+"/action", url.Values{"do": {"control"}, "type": {"play"}})
	if media = mediaState(t, ts.URL); int(media["state"].(float64)) != 3 {
		t.Fatalf("playing state = %v, want 3", media["state"])
	}

	postForm(t, ts.URL+"/action", url.Values{"do": {"control"}, "type": {"next"}})
	if media = mediaState(t, ts.URL); media["artist"] != "S01E10.mp4" {
		t.Fatalf("next artist = %v, want S01E10.mp4", media["artist"])
	}

	postForm(t, ts.URL+"/action", url.Values{"do": {"control"}, "type": {"stop"}})
	_, _, body = get(t, ts.URL+"/media")
	if strings.TrimSpace(body) != "{}" {
		t.Fatalf("stopped media = %q, want {}", body)
	}

	// The underlying snapshot is kept, so play resumes the same episode.
	postForm(t, ts.URL+"/action", url.Values{"do": {"control"}, "type": {"play"}})
	if media = mediaState(t, ts.URL); media["artist"] != "S01E10.mp4" {
		t.Fatalf("play after stop artist = %v, want S01E10.mp4", media["artist"])
	}
}

func TestRootAndFilenameRoutes(t *testing.T) {
	_, ts := newMockServer(t)

	status, headers, body := get(t, ts.URL+"/")
	if status != http.StatusOK {
		t.Fatalf("GET / status = %d", status)
	}
	if headers.Get("X-TVBox-Version") != "5.9.0" {
		t.Fatalf("X-TVBox-Version = %q", headers.Get("X-TVBox-Version"))
	}
	if !strings.Contains(body, "5.9.0") {
		t.Fatalf("root body = %s", body)
	}

	status, _, body = get(t, ts.URL+"/version")
	if status != http.StatusOK || !strings.Contains(body, "5.9.0") {
		t.Fatalf("GET /version = %d %s", status, body)
	}

	status, _, body = get(t, ts.URL+"/missing")
	if status != http.StatusNotFound || !strings.Contains(body, `"not found"`) {
		t.Fatalf("GET /missing = %d %s", status, body)
	}
}

func TestRemoteKeyRoute(t *testing.T) {
	_, ts := newMockServer(t)

	status, body := postForm(t, ts.URL+"/remote/key", url.Values{
		"key": {"down"}, "action": {"press"},
	})
	if status != http.StatusOK {
		t.Fatalf("POST /remote/key = %d %s", status, body)
	}
	var result struct {
		Accepted bool `json:"accepted"`
		Holding  bool `json:"holding"`
	}
	if err := json.Unmarshal([]byte(body), &result); err != nil {
		t.Fatalf("decode /remote/key: %v (%s)", err, body)
	}
	if !result.Accepted || result.Holding {
		t.Fatalf("unexpected key result: %+v", result)
	}
}

func TestTickOnlyWhenPlaying(t *testing.T) {
	server, ts := newMockServer(t)

	before := mediaState(t, ts.URL)["position"].(float64)
	server.Tick()
	after := mediaState(t, ts.URL)["position"].(float64)
	if after <= before {
		t.Fatalf("position did not advance: before=%v after=%v", before, after)
	}

	postForm(t, ts.URL+"/action", url.Values{"do": {"control"}, "type": {"pause"}})
	paused := mediaState(t, ts.URL)["position"].(float64)
	server.Tick()
	if mediaState(t, ts.URL)["position"].(float64) != paused {
		t.Fatal("position advanced while paused")
	}
}

func TestActionFallbackRefreshAndRequestLog(t *testing.T) {
	server, ts := newMockServer(t)

	status, body := postForm(t, ts.URL+"/action", url.Values{"do": {"unknown"}})
	if status != http.StatusOK || body != "OK" {
		t.Fatalf("unknown action = %d %q", status, body)
	}

	status, body = postForm(t, ts.URL+"/action", url.Values{"do": {"refresh"}, "type": {"home"}})
	if status != http.StatusOK || body != "home" {
		t.Fatalf("refresh home = %d %q", status, body)
	}
	_, body = postForm(t, ts.URL+"/action", url.Values{"do": {"refresh"}, "type": {"player"}})
	if body != "OK" {
		t.Fatalf("refresh player = %q, want OK", body)
	}

	postForm(t, ts.URL+"/action", url.Values{"do": {"search"}, "word": {"犬夜叉"}})
	requests := server.Requests()
	if len(requests) == 0 {
		t.Fatal("no requests recorded")
	}
	last := requests[len(requests)-1]
	if last.Form.Get("word") != "犬夜叉" {
		t.Fatalf("recorded word = %q, want 犬夜叉", last.Form.Get("word"))
	}
}
