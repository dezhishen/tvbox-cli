package tvbox

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// PlaybackState mirrors ExoPlayer/media3 PlaybackState.
type PlaybackState int

const (
	StateUnknown   PlaybackState = -1
	StateIdle      PlaybackState = 0
	StateBuffering PlaybackState = 1
	StatePaused    PlaybackState = 2
	StatePlaying   PlaybackState = 3
	StateEnded     PlaybackState = 4
	StateError     PlaybackState = 5
)

var playbackStateNames = map[PlaybackState]string{
	StateUnknown:   "unknown",
	StateIdle:      "idle",
	StateBuffering: "buffering",
	StatePaused:    "paused",
	StatePlaying:   "playing",
	StateEnded:     "ended",
	StateError:     "error",
}

func (s PlaybackState) String() string {
	if name, ok := playbackStateNames[s]; ok {
		return name
	}
	return fmt.Sprintf("state(%d)", int(s))
}

// MarshalJSON renders the state as a readable string while keeping StateCode raw.
func (s PlaybackState) MarshalJSON() ([]byte, error) {
	return json.Marshal(s.String())
}

func (s *PlaybackState) UnmarshalJSON(data []byte) error {
	var name string
	if err := json.Unmarshal(data, &name); err == nil {
		for state, candidate := range playbackStateNames {
			if candidate == name {
				*s = state
				return nil
			}
		}
		return fmt.Errorf("tvbox: unknown playback state %q", name)
	}

	var code int
	if err := json.Unmarshal(data, &code); err != nil {
		return err
	}
	*s = PlaybackState(code)
	return nil
}

// Session is the normalized /media snapshot. A nil Session means "no playback
// session" and is a normal state, not an error.
type Session struct {
	State      PlaybackState `json:"state"`
	StateCode  int           `json:"state_code"`
	Playing    bool          `json:"playing"`
	PositionMs int64         `json:"position_ms"`
	DurationMs int64         `json:"duration_ms"`
	Progress   float64       `json:"progress"`
	Speed      float64       `json:"speed"`
	Title      string        `json:"title"`
	Episode    string        `json:"episode"`
	URL        string        `json:"url"`
	Artwork    string        `json:"artwork"`
}

// ControlAction is a whitelisted do=control action.
type ControlAction string

const (
	ActionPlay   ControlAction = "play"
	ActionPause  ControlAction = "pause"
	ActionStop   ControlAction = "stop"
	ActionPrev   ControlAction = "prev"
	ActionNext   ControlAction = "next"
	ActionRepeat ControlAction = "repeat"
	ActionReplay ControlAction = "replay"
)

var controlActionOrder = []ControlAction{
	ActionPlay, ActionPause, ActionStop, ActionPrev, ActionNext, ActionRepeat, ActionReplay,
}

var controlActions = map[ControlAction]struct{}{
	ActionPlay: {}, ActionPause: {}, ActionStop: {}, ActionPrev: {},
	ActionNext: {}, ActionRepeat: {}, ActionReplay: {},
}

func ParseControlAction(raw string) (ControlAction, error) {
	action := ControlAction(strings.ToLower(strings.TrimSpace(raw)))
	if _, ok := controlActions[action]; !ok {
		return "", &InvalidArgumentError{Field: "action", Value: raw, Allowed: ControlActionNames()}
	}
	return action, nil
}

func (a ControlAction) Valid() bool {
	_, ok := controlActions[a]
	return ok
}

// Verifiable reports whether the action can be checked against /media.
func (a ControlAction) Verifiable() bool {
	switch a {
	case ActionPlay, ActionPause, ActionStop, ActionPrev, ActionNext, ActionReplay:
		return true
	default:
		return false
	}
}

func ControlActionNames() []string {
	names := make([]string, 0, len(controlActionOrder))
	for _, action := range controlActionOrder {
		names = append(names, string(action))
	}
	return names
}

// RefreshTarget is a whitelisted do=refresh target.
type RefreshTarget string

const (
	RefreshHome     RefreshTarget = "home"
	RefreshLive     RefreshTarget = "live"
	RefreshDetail   RefreshTarget = "detail"
	RefreshPlayer   RefreshTarget = "player"
	RefreshCategory RefreshTarget = "category"
	RefreshDanmaku  RefreshTarget = "danmaku"
	RefreshSubtitle RefreshTarget = "subtitle"
)

var refreshTargetOrder = []RefreshTarget{
	RefreshHome, RefreshLive, RefreshDetail, RefreshPlayer,
	RefreshCategory, RefreshDanmaku, RefreshSubtitle,
}

var refreshTargets = map[RefreshTarget]struct{}{
	RefreshHome: {}, RefreshLive: {}, RefreshDetail: {}, RefreshPlayer: {},
	RefreshCategory: {}, RefreshDanmaku: {}, RefreshSubtitle: {},
}

func ParseRefreshTarget(raw string) (RefreshTarget, error) {
	target := RefreshTarget(strings.ToLower(strings.TrimSpace(raw)))
	if _, ok := refreshTargets[target]; !ok {
		return "", &InvalidArgumentError{Field: "refresh target", Value: raw, Allowed: RefreshTargetNames()}
	}
	return target, nil
}

func (t RefreshTarget) Valid() bool {
	_, ok := refreshTargets[t]
	return ok
}

func RefreshTargetNames() []string {
	names := make([]string, 0, len(refreshTargetOrder))
	for _, target := range refreshTargetOrder {
		names = append(names, string(target))
	}
	return names
}

// RefreshOptions carries optional do=refresh parameters.
type RefreshOptions struct {
	Path    string
	SiteKey string
}

type RemoteKey string

const (
	RemoteUp    RemoteKey = "up"
	RemoteDown  RemoteKey = "down"
	RemoteLeft  RemoteKey = "left"
	RemoteRight RemoteKey = "right"
	RemoteOK    RemoteKey = "ok"
	RemoteBack  RemoteKey = "back"
	RemoteMenu  RemoteKey = "menu"
	Remote0     RemoteKey = "0"
	Remote1     RemoteKey = "1"
	Remote2     RemoteKey = "2"
	Remote3     RemoteKey = "3"
	Remote4     RemoteKey = "4"
	Remote5     RemoteKey = "5"
	Remote6     RemoteKey = "6"
	Remote7     RemoteKey = "7"
	Remote8     RemoteKey = "8"
	Remote9     RemoteKey = "9"
)

var remoteKeyOrder = []RemoteKey{
	RemoteUp, RemoteDown, RemoteLeft, RemoteRight, RemoteOK, RemoteBack, RemoteMenu,
	Remote0, Remote1, Remote2, Remote3, Remote4, Remote5, Remote6, Remote7, Remote8, Remote9,
}

var remoteKeys = func() map[RemoteKey]struct{} {
	keys := make(map[RemoteKey]struct{}, len(remoteKeyOrder))
	for _, key := range remoteKeyOrder {
		keys[key] = struct{}{}
	}
	return keys
}()

func ParseRemoteKey(raw string) (RemoteKey, error) {
	key := RemoteKey(strings.ToLower(strings.TrimSpace(raw)))
	if _, ok := remoteKeys[key]; !ok {
		return "", &InvalidArgumentError{Field: "remote key", Value: raw, Allowed: RemoteKeyNames()}
	}
	return key, nil
}

func (k RemoteKey) Valid() bool {
	_, ok := remoteKeys[k]
	return ok
}

func RemoteKeyNames() []string {
	names := make([]string, 0, len(remoteKeyOrder))
	for _, key := range remoteKeyOrder {
		names = append(names, string(key))
	}
	return names
}

type KeyAction string

const (
	KeyPress  KeyAction = "press"
	KeyDown   KeyAction = "down"
	KeyRepeat KeyAction = "repeat"
	KeyUp     KeyAction = "up"
	KeyCancel KeyAction = "cancel"
)

var keyActionOrder = []KeyAction{KeyPress, KeyDown, KeyRepeat, KeyUp, KeyCancel}

var keyActions = map[KeyAction]struct{}{
	KeyPress: {}, KeyDown: {}, KeyRepeat: {}, KeyUp: {}, KeyCancel: {},
}

func ParseKeyAction(raw string) (KeyAction, error) {
	action := KeyAction(strings.ToLower(strings.TrimSpace(raw)))
	if _, ok := keyActions[action]; !ok {
		return "", &InvalidArgumentError{Field: "key action", Value: raw, Allowed: KeyActionNames()}
	}
	return action, nil
}

func (a KeyAction) Valid() bool {
	_, ok := keyActions[a]
	return ok
}

func KeyActionNames() []string {
	names := make([]string, 0, len(keyActionOrder))
	for _, action := range keyActionOrder {
		names = append(names, string(action))
	}
	return names
}

// KeyResult is the /remote/key response.
type KeyResult struct {
	Accepted bool `json:"accepted"`
	Holding  bool `json:"holding"`
}

// ControlResult is the standard output of a verified control operation.
type ControlResult struct {
	Action   ControlAction `json:"action"`
	Sent     bool          `json:"sent"`
	Verified bool          `json:"verified"`
	Before   *Session      `json:"before,omitempty"`
	After    *Session      `json:"after,omitempty"`
	Note     string        `json:"note,omitempty"`
}

// VersionInfo records where the detected app version came from.
type VersionInfo struct {
	Version    Version   `json:"version"`
	Source     string    `json:"source"`
	DetectedAt time.Time `json:"detected_at"`
}
