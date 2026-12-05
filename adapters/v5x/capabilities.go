package v5x

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"

	tvbox "github.com/dezhishen/tvbox-cli/tvbox"
)

// Capability implementations are composed into version adapters. This is how
// the SDK avoids re-adapting every endpoint when only one interface changes.

type rawMedia struct {
	State    int     `json:"state"`
	Speed    float64 `json:"speed"`
	Duration int64   `json:"duration"`
	Position int64   `json:"position"`
	URL      string  `json:"url"`
	Title    string  `json:"title"`
	Artist   string  `json:"artist"`
	Artwork  string  `json:"artwork"`
}

// StatusCap implements the /media capability for the NanoHTTPD protocol.
// Adapters for other versions can embed it when /media is unchanged.
type StatusCap struct{ transport *tvbox.Transport }

func NewStatusCap(transport *tvbox.Transport) *StatusCap {
	return &StatusCap{transport: transport}
}

func (c *StatusCap) Status(ctx context.Context) (*tvbox.Session, error) {
	resp, err := c.transport.Do(ctx, http.MethodGet, "/media", nil)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, &tvbox.ServerError{Op: "GET /media", StatusCode: resp.StatusCode, Body: resp.Text()}
	}

	body := strings.TrimSpace(string(resp.Body))
	if body == "" || body == "{}" {
		return nil, nil
	}

	var fields map[string]json.RawMessage
	if err := json.Unmarshal(resp.Body, &fields); err != nil {
		return nil, &tvbox.ProtocolError{Op: "GET /media", Err: err}
	}
	if len(fields) == 0 {
		return nil, nil
	}
	if _, ok := fields["state"]; !ok {
		// A non-session payload (for example a settings object) is not a
		// playback session.
		return nil, nil
	}

	var raw rawMedia
	if err := json.Unmarshal(resp.Body, &raw); err != nil {
		return nil, &tvbox.ProtocolError{Op: "GET /media", Err: err}
	}

	state := tvbox.PlaybackState(raw.State)
	if raw.State < int(tvbox.StateIdle) || raw.State > int(tvbox.StateError) {
		state = tvbox.StateUnknown
	}

	progress := 0.0
	if raw.Duration > 0 {
		progress = float64(raw.Position) / float64(raw.Duration)
		if progress < 0 {
			progress = 0
		}
		if progress > 1 {
			progress = 1
		}
	}

	return &tvbox.Session{
		State:      state,
		StateCode:  raw.State,
		Playing:    raw.State == int(tvbox.StatePlaying),
		PositionMs: raw.Position,
		DurationMs: raw.Duration,
		Progress:   progress,
		Speed:      raw.Speed,
		Title:      raw.Title,
		Episode:    raw.Artist,
		URL:        raw.URL,
		Artwork:    raw.Artwork,
	}, nil
}

// ControlCap implements do=control.
type ControlCap struct{ transport *tvbox.Transport }

func NewControlCap(transport *tvbox.Transport) *ControlCap {
	return &ControlCap{transport: transport}
}

func (c *ControlCap) Control(ctx context.Context, action tvbox.ControlAction) error {
	if !action.Valid() {
		return &tvbox.InvalidArgumentError{Field: "action", Value: string(action), Allowed: tvbox.ControlActionNames()}
	}
	_, err := sendAction(ctx, c.transport, url.Values{
		"do":   {"control"},
		"type": {string(action)},
	})
	return err
}

// KeyCap implements /remote/key remote-control key events.
type KeyCap struct{ transport *tvbox.Transport }

func NewKeyCap(transport *tvbox.Transport) *KeyCap {
	return &KeyCap{transport: transport}
}

func (c *KeyCap) SendKey(ctx context.Context, key tvbox.RemoteKey, action tvbox.KeyAction, id string) (*tvbox.KeyResult, error) {
	if !key.Valid() {
		return nil, &tvbox.InvalidArgumentError{Field: "remote key", Value: string(key), Allowed: tvbox.RemoteKeyNames()}
	}
	if action == "" {
		action = tvbox.KeyPress
	}
	if !action.Valid() {
		return nil, &tvbox.InvalidArgumentError{Field: "key action", Value: string(action), Allowed: tvbox.KeyActionNames()}
	}

	form := url.Values{
		"key":    {string(key)},
		"action": {string(action)},
	}
	if id != "" {
		form.Set("id", id)
	}
	resp, err := c.transport.Do(ctx, http.MethodPost, "/remote/key", form)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode == http.StatusNotFound {
		return nil, &tvbox.UnsupportedError{
			Capability: tvbox.CapKey,
			Reason:     "/remote/key is not available; upgrade TVBox",
		}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, &tvbox.ServerError{Op: "POST /remote/key", StatusCode: resp.StatusCode, Body: resp.Text()}
	}

	var result tvbox.KeyResult
	if err := json.Unmarshal(resp.Body, &result); err != nil {
		return nil, &tvbox.ProtocolError{Op: "POST /remote/key", Err: err}
	}
	return &result, nil
}

// SearchCap implements do=search.
type SearchCap struct{ transport *tvbox.Transport }

func NewSearchCap(transport *tvbox.Transport) *SearchCap {
	return &SearchCap{transport: transport}
}

func (c *SearchCap) Search(ctx context.Context, word string) error {
	if strings.TrimSpace(word) == "" {
		return &tvbox.InvalidArgumentError{Field: "word", Reason: "must not be empty"}
	}
	_, err := sendAction(ctx, c.transport, url.Values{
		"do":   {"search"},
		"word": {word},
	})
	return err
}

// RefreshCap implements do=refresh.
type RefreshCap struct{ transport *tvbox.Transport }

func NewRefreshCap(transport *tvbox.Transport) *RefreshCap {
	return &RefreshCap{transport: transport}
}

func (c *RefreshCap) Refresh(ctx context.Context, target tvbox.RefreshTarget, opts tvbox.RefreshOptions) (string, error) {
	if !target.Valid() {
		return "", &tvbox.InvalidArgumentError{Field: "refresh target", Value: string(target), Allowed: tvbox.RefreshTargetNames()}
	}
	form := url.Values{
		"do":   {"refresh"},
		"type": {string(target)},
	}
	if opts.Path != "" {
		form.Set("path", opts.Path)
	}
	if opts.SiteKey != "" {
		form.Set("siteKey", opts.SiteKey)
	}
	return sendAction(ctx, c.transport, form)
}

// DanmakuCap implements do=danmaku.
type DanmakuCap struct{ transport *tvbox.Transport }

func NewDanmakuCap(transport *tvbox.Transport) *DanmakuCap {
	return &DanmakuCap{transport: transport}
}

func (c *DanmakuCap) Danmaku(ctx context.Context, text string) error {
	if strings.TrimSpace(text) == "" {
		return &tvbox.InvalidArgumentError{Field: "danmaku text", Reason: "must not be empty"}
	}
	_, err := sendAction(ctx, c.transport, url.Values{
		"do":   {"danmaku"},
		"text": {text},
	})
	return err
}

func sendAction(ctx context.Context, transport *tvbox.Transport, form url.Values) (string, error) {
	resp, err := transport.Do(ctx, http.MethodPost, "/action", form)
	if err != nil {
		return "", err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", &tvbox.ServerError{Op: "POST /action", StatusCode: resp.StatusCode, Body: resp.Text()}
	}
	return resp.Text(), nil
}
