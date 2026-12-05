package cli

import (
	"bufio"
	"context"
	"encoding/json"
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

const searchCacheMaxAge = 30 * time.Minute

var errNotInteractive = errors.New("non-interactive stdin")

type searchItem struct {
	Index  int
	Text   string
	Bounds adb.Bounds
}

type cachedSearch struct {
	Word    string         `json:"word"`
	At      time.Time      `json:"at"`
	Results []cachedResult `json:"results"`
}

type cachedResult struct {
	Index  int        `json:"index"`
	Text   string     `json:"text"`
	Bounds adb.Bounds `json:"bounds"`
}

func newADBClient(settings settings) *adb.Client {
	cfg := settings.ADB
	if strings.TrimSpace(cfg.Host) == "" {
		cfg.Host = hostOnly(settings.Host)
	}
	cfg.Path = expandHome(cfg.Path)
	return adb.New(cfg)
}

func hostOnly(raw string) string {
	value := strings.TrimSpace(raw)
	value = strings.TrimPrefix(value, "http://")
	value = strings.TrimPrefix(value, "https://")
	if index := strings.IndexAny(value, "/?#"); index >= 0 {
		value = value[:index]
	}
	if host, _, err := net.SplitHostPort(value); err == nil {
		return host
	}
	return value
}

func adbReady(ctx context.Context, settings settings) (*adb.Client, adb.Status, error) {
	client := newADBClient(settings)
	status, err := client.Ready(ctx)
	return client, status, err
}

func wrapADB(op string, err error) error {
	if err == nil {
		return nil
	}
	return &tvbox.ADBError{Op: op, Err: err}
}

func searchCachePath(settings settings) string {
	if settings.ConfigPath != "" {
		return filepath.Join(filepath.Dir(settings.ConfigPath), "last-search.json")
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	return filepath.Join(home, "tvbox-cli", "last-search.json")
}

func saveSearchCache(settings settings, word string, items []searchItem) error {
	path := searchCachePath(settings)
	if path == "" || len(items) == 0 {
		return nil
	}
	cache := cachedSearch{Word: word, At: time.Now(), Results: make([]cachedResult, 0, len(items))}
	for _, item := range items {
		cache.Results = append(cache.Results, cachedResult{Index: item.Index, Text: item.Text, Bounds: item.Bounds})
	}
	data, err := json.MarshalIndent(cache, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, append(data, '\n'), 0o600)
}

func loadSearchCache(settings settings) (cachedSearch, error) {
	path := searchCachePath(settings)
	if path == "" {
		return cachedSearch{}, errors.New("no state directory")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return cachedSearch{}, err
	}
	var cache cachedSearch
	if err := json.Unmarshal(data, &cache); err != nil {
		return cachedSearch{}, err
	}
	if strings.TrimSpace(cache.Word) == "" || len(cache.Results) == 0 {
		return cachedSearch{}, errors.New("cached search is empty")
	}
	if time.Since(cache.At) > searchCacheMaxAge {
		return cachedSearch{}, fmt.Errorf("cached search is older than %s; run search again", searchCacheMaxAge)
	}
	return cache, nil
}

func uiElements(ui *adb.UI) []adb.Element {
	elements := ui.Elements()
	if len(elements) == 0 {
		elements = ui.TextElements()
	}
	return elements
}

func searchItems(elements []adb.Element) []searchItem {
	items := make([]searchItem, 0, len(elements))
	for index, element := range elements {
		items = append(items, searchItem{Index: index + 1, Text: element.Text, Bounds: element.Bounds})
	}
	return items
}

func searchResultData(items []searchItem) []SearchResultData {
	out := make([]SearchResultData, 0, len(items))
	for _, item := range items {
		x, y := item.Bounds.Center()
		out = append(out, SearchResultData{
			Index:  item.Index,
			Text:   item.Text,
			Bounds: item.Bounds.String(),
			X:      x,
			Y:      y,
		})
	}
	return out
}

func formatSearchResults(items []searchItem) string {
	var builder strings.Builder
	for _, item := range items {
		fmt.Fprintf(&builder, "%2d. %s\n", item.Index, item.Text)
	}
	return strings.TrimRight(builder.String(), "\n")
}

// searchAndDump sends the HTTP search, then reads the TV UI through adb.
func searchAndDump(ctx context.Context, client *tvbox.Client, settings settings, word string) ([]searchItem, adb.Status, error) {
	adbClient, status, err := adbReady(ctx, settings)
	if err != nil {
		return nil, status, wrapADB("ready", err)
	}
	if !status.Connected {
		return nil, status, wrapADB("ready", errors.New("no connected device"))
	}
	if err := client.Search(ctx, word); err != nil {
		return nil, status, err
	}
	items, err := waitDumpResults(ctx, adbClient, settings)
	return items, status, err
}

// waitDumpResults polls uiautomator until at least one clickable element shows
// up, or the wait deadline expires.
func waitDumpResults(ctx context.Context, adbClient *adb.Client, settings settings) ([]searchItem, error) {
	wait := settings.ADB.Wait
	deadline := time.Now().Add(maxDuration(4*time.Second, 4*wait))
	var lastErr error
	for {
		if wait > 0 {
			if err := waitContext(ctx, wait); err != nil {
				return nil, err
			}
		}
		ui, err := adbClient.DumpUI(ctx)
		if err == nil {
			items := searchItems(uiElements(ui))
			if len(items) > 0 {
				return items, nil
			}
		} else {
			lastErr = err
		}
		if time.Now().After(deadline) {
			break
		}
	}
	if lastErr != nil {
		return nil, wrapADB("dump ui", lastErr)
	}
	return nil, nil
}

func filterSearchItems(items []searchItem, keyword string) []searchItem {
	needle := strings.ToLower(strings.Join(strings.Fields(keyword), ""))
	if needle == "" {
		return items
	}
	matches := make([]searchItem, 0, len(items))
	for _, item := range items {
		haystack := strings.ToLower(strings.Join(strings.Fields(item.Text), ""))
		if strings.Contains(haystack, needle) {
			matches = append(matches, item)
		}
	}
	for index := range matches {
		matches[index].Index = index + 1
	}
	return matches
}

func promptChoice(ctx context.Context, items []searchItem) (searchItem, error) {
	env := commandEnvFrom(ctx)
	if env == nil || !env.Interactive {
		return searchItem{}, errNotInteractive
	}
	fmt.Fprintf(env.Err, "找到 %d 个结果：\n%s\n", len(items), formatSearchResults(items))
	reader := bufio.NewReader(env.In)
	for attempt := 0; attempt < 3; attempt++ {
		fmt.Fprintf(env.Err, "选择序号 (1-%d，回车取消): ", len(items))
		line, err := reader.ReadString('\n')
		if err != nil && strings.TrimSpace(line) == "" {
			return searchItem{}, err
		}
		value := strings.TrimSpace(line)
		if value == "" {
			return searchItem{}, errors.New("user canceled")
		}
		choice, err := strconv.Atoi(value)
		if err == nil && choice >= 1 && choice <= len(items) {
			return items[choice-1], nil
		}
		fmt.Fprintf(env.Err, "无效序号 %q，请输入 1-%d\n", value, len(items))
	}
	return searchItem{}, errors.New("too many invalid choices")
}

func chooseItem(ctx context.Context, items []searchItem, choice int) (searchItem, bool, error) {
	if len(items) == 0 {
		return searchItem{}, false, errors.New("no selectable UI result; make sure the search result page is visible")
	}
	if choice > 0 {
		if choice > len(items) {
			return searchItem{}, false, &tvbox.InvalidArgumentError{
				Field: "index", Value: strconv.Itoa(choice), Reason: fmt.Sprintf("must be 1-%d", len(items)),
			}
		}
		return items[choice-1], false, nil
	}
	if len(items) == 1 {
		return items[0], false, nil
	}
	item, err := promptChoice(ctx, items)
	if err == nil {
		return item, false, nil
	}
	if errors.Is(err, errNotInteractive) {
		return searchItem{}, true, nil
	}
	return searchItem{}, false, err
}

func adbKeyCode(key tvbox.RemoteKey) (int, bool) {
	switch key {
	case tvbox.RemoteUp:
		return adb.KeyUp, true
	case tvbox.RemoteDown:
		return adb.KeyDown, true
	case tvbox.RemoteLeft:
		return adb.KeyLeft, true
	case tvbox.RemoteRight:
		return adb.KeyRight, true
	case tvbox.RemoteOK:
		return adb.KeyCenter, true
	case tvbox.RemoteBack:
		return adb.KeyBack, true
	case tvbox.RemoteMenu:
		return adb.KeyMenu, true
	default:
		return 0, false
	}
}

// ensurePlayback checks for a session, then tries the visible play button and
// finally a DPAD_CENTER press. It is shared by row/column and result tapping.
func ensurePlayback(ctx context.Context, client *tvbox.Client, adbClient *adb.Client, settings settings) (*tvbox.Session, bool, string, error) {
	if session, _ := waitForSession(ctx, client); session != nil {
		return session, true, "playback session observed", nil
	}

	if ui, err := adbClient.DumpUI(ctx); err == nil {
		for _, element := range uiElements(ui) {
			if !looksLikePlayButton(element.Text) {
				continue
			}
			if err := adbClient.Tap(ctx, element.Bounds); err != nil {
				return nil, false, "", wrapADB("tap play", err)
			}
			if err := waitContext(ctx, settings.ADB.Wait); err != nil {
				return nil, false, "", err
			}
			if session, _ := waitForSession(ctx, client); session != nil {
				return session, true, "tapped play button", nil
			}
		}
	}

	if err := adbClient.KeyEvent(ctx, adb.KeyCenter); err == nil {
		if err := waitContext(ctx, settings.ADB.Wait); err != nil {
			return nil, false, "", err
		}
		if session, _ := waitForSession(ctx, client); session != nil {
			return session, true, "sent DPAD_CENTER", nil
		}
	}
	return nil, false, "UI action sent but no playback session was observed", nil
}

func waitForSession(ctx context.Context, client *tvbox.Client) (*tvbox.Session, error) {
	if client == nil {
		return nil, errors.New("no TVBox client")
	}
	var lastErr error
	for attempt := 0; attempt < 5; attempt++ {
		session, err := client.Status(ctx)
		if err != nil {
			lastErr = err
		} else if session != nil {
			return session, nil
		}
		if attempt < 4 {
			if err := waitContext(ctx, 400*time.Millisecond); err != nil {
				return nil, err
			}
		}
	}
	return nil, lastErr
}

func looksLikePlayButton(text string) bool {
	normalized := strings.ToLower(strings.Join(strings.Fields(text), ""))
	for _, keyword := range []string{"立即播放", "开始播放", "播放", "第1集", "第01集", "正片", "play"} {
		if strings.Contains(normalized, strings.ToLower(keyword)) {
			return true
		}
	}
	return false
}

func maxDuration(a, b time.Duration) time.Duration {
	if a > b {
		return a
	}
	return b
}
