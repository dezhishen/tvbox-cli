package cli

import (
	"runtime"
	"time"

	tvbox "github.com/dezhishen/tvbox-cli/tvbox"
)

// JSONSchemaVersion is the CLI's external JSON contract version. Bump the
// major part when a breaking change is unavoidable. Consumers should key off
// this field, never off the TVBox app version.
const JSONSchemaVersion = "1.0"

// CLIVersion is the CLI's own version. It follows the CLI release, not the
// detected TVBox app version. Override it at build time:
//
//	go build -ldflags "-X github.com/dezhishen/tvbox-cli/cli.CLIVersion=1.2.3" .
var CLIVersion = "0.0.2"

// envelope is the frozen top-level JSON shape for both success and failure.
// Data and Error are always present (nullable) so consumers do not need to
// branch on missing keys.
type envelope struct {
	SchemaVersion string     `json:"schema_version"`
	CLIVersion    string     `json:"cli_version"`
	OK            bool       `json:"ok"`
	Command       string     `json:"command"`
	Data          any        `json:"data"`
	Error         *errorBody `json:"error"`
}

type errorBody struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func newSuccessEnvelope(command string, data any) envelope {
	return envelope{
		SchemaVersion: JSONSchemaVersion,
		CLIVersion:    CLIVersion,
		OK:            true,
		Command:       command,
		Data:          data,
	}
}

func newErrorEnvelope(command string, err error) envelope {
	return envelope{
		SchemaVersion: JSONSchemaVersion,
		CLIVersion:    CLIVersion,
		OK:            false,
		Command:       command,
		Error: &errorBody{
			Code:    errorCode(err),
			Message: err.Error(),
		},
	}
}

// The DTOs below are the public JSON contract. They intentionally duplicate a
// few SDK fields so that adapter/plugin changes never leak into CLI output.

type SessionData struct {
	State      string  `json:"state"`
	StateCode  int     `json:"state_code"`
	Playing    bool    `json:"playing"`
	PositionMs int64   `json:"position_ms"`
	DurationMs int64   `json:"duration_ms"`
	Progress   float64 `json:"progress"`
	Speed      float64 `json:"speed"`
	Title      string  `json:"title"`
	Episode    string  `json:"episode"`
	URL        string  `json:"url"`
	Artwork    string  `json:"artwork"`
}

type StatusData struct {
	Active  bool         `json:"active"`
	Session *SessionData `json:"session"`
}

type ControlData struct {
	Action   string       `json:"action"`
	Sent     bool         `json:"sent"`
	Verified bool         `json:"verified"`
	Before   *SessionData `json:"before"`
	After    *SessionData `json:"after"`
	Note     string       `json:"note"`
}

type SearchResultData struct {
	Index  int    `json:"index"`
	Text   string `json:"text"`
	Bounds string `json:"bounds"`
	X      int    `json:"x"`
	Y      int    `json:"y"`
}

type SearchData struct {
	Word    string             `json:"word"`
	Sent    bool               `json:"sent"`
	Mode    string             `json:"mode"`
	Results []SearchResultData `json:"results"`
	Note    string             `json:"note"`
}

type RefreshData struct {
	Target   string `json:"target"`
	Response string `json:"response"`
}

type DanmakuData struct {
	Text string `json:"text"`
	Sent bool   `json:"sent"`
}

type UpdateData struct {
	CurrentVersion string `json:"current_version"`
	LatestVersion  string `json:"latest_version"`
	Channel        string `json:"channel"`
	UpToDate       bool   `json:"up_to_date"`
	Updated        bool   `json:"updated"`
	Asset          string `json:"asset"`
	ReleaseURL     string `json:"release_url"`
	Note           string `json:"note"`
}

type PlayResultData struct {
	Mode        string             `json:"mode"`
	Row         int                `json:"row"`
	Col         int                `json:"col"`
	StartRow    int                `json:"start_row"`
	StartCol    int                `json:"start_col"`
	Keys        []string           `json:"keys"`
	Keyword     string             `json:"keyword"`
	Index       int                `json:"index"`
	Selected    *SearchResultData  `json:"selected"`
	Results     []SearchResultData `json:"results"`
	PressedOK   bool               `json:"pressed_ok"`
	Verified    bool               `json:"verified"`
	DryRun      bool               `json:"dry_run"`
	NeedsChoice bool               `json:"needs_choice"`
	DelayMs     int64              `json:"delay_ms"`
	Session     *SessionData       `json:"session"`
	Note        string             `json:"note"`
}

type ADBDeviceData struct {
	Serial string `json:"serial"`
	State  string `json:"state"`
}

type ADBData struct {
	Enabled   bool            `json:"enabled"`
	Path      string          `json:"path"`
	Version   string          `json:"version"`
	Host      string          `json:"host"`
	Port      int             `json:"port"`
	Target    string          `json:"target"`
	Connected bool            `json:"connected"`
	Devices   []ADBDeviceData `json:"devices"`
	Config    string          `json:"config"`
	Note      string          `json:"note"`
}

type ADBUIData struct {
	Elements []SearchResultData `json:"elements"`
	Note     string             `json:"note"`
}

type SelfVersionData struct {
	CLIVersion    string `json:"cli_version"`
	SchemaVersion string `json:"schema_version"`
	GoVersion     string `json:"go_version"`
	GOOS          string `json:"goos"`
	GOARCH        string `json:"goarch"`
}

type VersionData struct {
	Host          string `json:"host"`
	Port          int    `json:"port"`
	AppVersion    string `json:"app_version"`
	VersionSource string `json:"version_source"`
	DetectedAt    string `json:"detected_at"`
}

type CapabilityData struct {
	Name      string `json:"name"`
	Supported bool   `json:"supported"`
	Adapter   string `json:"adapter"`
	Reason    string `json:"reason"`
}

type DoctorData struct {
	Host          string           `json:"host"`
	Port          int              `json:"port"`
	AppVersion    string           `json:"app_version"`
	VersionSource string           `json:"version_source"`
	DetectedAt    string           `json:"detected_at"`
	Capabilities  []CapabilityData `json:"capabilities"`
}

func newSessionData(session *tvbox.Session) *SessionData {
	if session == nil {
		return nil
	}
	return &SessionData{
		State:      session.State.String(),
		StateCode:  session.StateCode,
		Playing:    session.Playing,
		PositionMs: session.PositionMs,
		DurationMs: session.DurationMs,
		Progress:   session.Progress,
		Speed:      session.Speed,
		Title:      session.Title,
		Episode:    session.Episode,
		URL:        session.URL,
		Artwork:    session.Artwork,
	}
}

func newStatusData(session *tvbox.Session) StatusData {
	return StatusData{Active: session != nil, Session: newSessionData(session)}
}

func newControlData(result *tvbox.ControlResult) *ControlData {
	if result == nil {
		return nil
	}
	return &ControlData{
		Action:   string(result.Action),
		Sent:     result.Sent,
		Verified: result.Verified,
		Before:   newSessionData(result.Before),
		After:    newSessionData(result.After),
		Note:     result.Note,
	}
}

func newSelfVersionData() SelfVersionData {
	return SelfVersionData{
		CLIVersion:    CLIVersion,
		SchemaVersion: JSONSchemaVersion,
		GoVersion:     runtime.Version(),
		GOOS:          runtime.GOOS,
		GOARCH:        runtime.GOARCH,
	}
}

func newVersionData(host string, port int, info tvbox.VersionInfo) VersionData {
	return VersionData{
		Host:          host,
		Port:          port,
		AppVersion:    info.Version.String(),
		VersionSource: info.Source,
		DetectedAt:    formatDetectedAt(info.DetectedAt),
	}
}

func newDoctorData(host string, port int, info tvbox.VersionInfo, capabilities []tvbox.CapabilityInfo) DoctorData {
	out := DoctorData{
		Host:          host,
		Port:          port,
		AppVersion:    info.Version.String(),
		VersionSource: info.Source,
		DetectedAt:    formatDetectedAt(info.DetectedAt),
		Capabilities:  make([]CapabilityData, 0, len(capabilities)),
	}
	for _, capability := range capabilities {
		out.Capabilities = append(out.Capabilities, CapabilityData{
			Name:      string(capability.Capability),
			Supported: capability.Supported,
			Adapter:   capability.Adapter,
			Reason:    capability.Reason,
		})
	}
	return out
}

func formatDetectedAt(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}
