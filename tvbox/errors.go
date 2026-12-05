package tvbox

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// Standard sentinel errors. Callers should use errors.Is with these values.
var (
	ErrUnsupported     = errors.New("tvbox: operation not supported")
	ErrPortNotFound    = errors.New("tvbox: no TVBox server found")
	ErrNoSession       = errors.New("tvbox: no playback session")
	ErrVerifyFailed    = errors.New("tvbox: action sent but state did not change")
	ErrInvalidArgument = errors.New("tvbox: invalid argument")
	ErrTransport       = errors.New("tvbox: transport failure")
	ErrServerResponse  = errors.New("tvbox: unexpected server response")
	ErrProtocol        = errors.New("tvbox: protocol error")
	ErrPluginContract  = errors.New("tvbox: adapter contract violation")
	ErrPluginConflict  = errors.New("tvbox: plugin registry conflict")
	ErrNoCommand       = errors.New("tvbox: unknown command")
	ErrConfig          = errors.New("tvbox: config error")
	ErrUpdate          = errors.New("tvbox: update failed")
	ErrADB             = errors.New("tvbox: adb failure")
)

// ADBError wraps a local adb/device failure.
type ADBError struct {
	Op  string
	Err error
}

func (e *ADBError) Error() string {
	if e.Op == "" {
		return fmt.Sprintf("tvbox: adb failure: %v", e.Err)
	}
	return fmt.Sprintf("tvbox: adb %s failed: %v", e.Op, e.Err)
}

func (e *ADBError) Is(target error) bool { return target == ErrADB }
func (e *ADBError) Unwrap() error        { return e.Err }

// UpdateError wraps a self-update failure (GitHub API, download, checksum or
// executable replacement).
type UpdateError struct {
	Op  string
	Err error
}

func (e *UpdateError) Error() string {
	if e.Op == "" {
		return fmt.Sprintf("tvbox: update failed: %v", e.Err)
	}
	return fmt.Sprintf("tvbox: update %s failed: %v", e.Op, e.Err)
}

func (e *UpdateError) Is(target error) bool { return target == ErrUpdate }
func (e *UpdateError) Unwrap() error        { return e.Err }

// ConfigError wraps a config file read/parse failure.
type ConfigError struct {
	Path string
	Err  error
}

func (e *ConfigError) Error() string {
	if e.Path == "" {
		return fmt.Sprintf("tvbox: config error: %v", e.Err)
	}
	return fmt.Sprintf("tvbox: config %s: %v", e.Path, e.Err)
}

func (e *ConfigError) Is(target error) bool { return target == ErrConfig }
func (e *ConfigError) Unwrap() error        { return e.Err }

// UnsupportedError describes a capability that is unavailable for a version.
type UnsupportedError struct {
	Capability Capability
	Version    Version
	Reason     string
}

func (e *UnsupportedError) Error() string {
	var b strings.Builder
	b.WriteString("tvbox: capability ")
	b.WriteString(strconv.Quote(string(e.Capability)))
	b.WriteString(" is not supported")
	if e.Version.Known {
		b.WriteString(" on app version ")
		b.WriteString(e.Version.String())
	}
	if e.Reason != "" {
		b.WriteString(": ")
		b.WriteString(e.Reason)
	}
	return b.String()
}

func (e *UnsupportedError) Unwrap() error { return ErrUnsupported }

// InvalidArgumentError describes a caller-side argument problem.
type InvalidArgumentError struct {
	Field   string
	Value   string
	Reason  string
	Allowed []string
}

func (e *InvalidArgumentError) Error() string {
	msg := "tvbox: invalid argument"
	if e.Field != "" {
		msg += " " + e.Field
	}
	if e.Value != "" {
		msg += " " + strconv.Quote(e.Value)
	}
	if e.Reason != "" {
		msg += ": " + e.Reason
	}
	if len(e.Allowed) > 0 {
		msg += " (allowed: " + strings.Join(e.Allowed, ", ") + ")"
	}
	return msg
}

func (e *InvalidArgumentError) Unwrap() error { return ErrInvalidArgument }

// VerifyError means the control request was accepted by HTTP but the state did
// not reach the expected value. It carries before/after snapshots for callers.
type VerifyError struct {
	Action ControlAction
	Before *Session
	After  *Session
}

func (e *VerifyError) Error() string {
	return fmt.Sprintf(
		"tvbox: action %q was sent but state did not change (before=%s, after=%s)",
		e.Action, snapshotState(e.Before), snapshotState(e.After),
	)
}

func (e *VerifyError) Unwrap() error { return ErrVerifyFailed }

func snapshotState(s *Session) string {
	if s == nil {
		return "no-session"
	}
	return s.State.String()
}

// NoSessionError means a control action requires an active playback session.
type NoSessionError struct {
	Action ControlAction
	Op     string
}

func (e *NoSessionError) Error() string {
	op := e.Op
	if op == "" {
		op = string(e.Action)
	}
	if op == "" {
		return "tvbox: no playback session"
	}
	return fmt.Sprintf("tvbox: no playback session for %s", op)
}

func (e *NoSessionError) Unwrap() error { return ErrNoSession }

// PortNotFoundError means no HTTP server answered in the configured range.
type PortNotFoundError struct {
	Host  string
	Start int
	End   int
	Err   error
}

func (e *PortNotFoundError) Error() string {
	msg := fmt.Sprintf("tvbox: no server for %s in ports %d-%d", e.Host, e.Start, e.End)
	if e.Err != nil {
		msg += ": " + e.Err.Error()
	}
	return msg
}

func (e *PortNotFoundError) Is(target error) bool { return target == ErrPortNotFound }
func (e *PortNotFoundError) Unwrap() error        { return e.Err }

// ServerError is a non-2xx HTTP response.
type ServerError struct {
	Op         string
	StatusCode int
	Body       string
	Cause      error
}

func (e *ServerError) Error() string {
	msg := "tvbox: unexpected server response"
	if e.Op != "" {
		msg += " for " + e.Op
	}
	if e.StatusCode != 0 {
		msg += fmt.Sprintf(" (status %d)", e.StatusCode)
	}
	if e.Body != "" {
		body := e.Body
		if len(body) > 200 {
			body = body[:200] + "..."
		}
		msg += ": " + strconv.Quote(body)
	}
	if e.Cause != nil {
		msg += ": " + e.Cause.Error()
	}
	return msg
}

func (e *ServerError) Is(target error) bool { return target == ErrServerResponse }
func (e *ServerError) Unwrap() error        { return e.Cause }

// ProtocolError is a malformed server payload.
type ProtocolError struct {
	Op  string
	Err error
}

func (e *ProtocolError) Error() string {
	if e.Op == "" {
		return fmt.Sprintf("tvbox: protocol error: %v", e.Err)
	}
	return fmt.Sprintf("tvbox: protocol error for %s: %v", e.Op, e.Err)
}

func (e *ProtocolError) Is(target error) bool { return target == ErrProtocol }
func (e *ProtocolError) Unwrap() error        { return e.Err }

// TransportError is a network-level failure. retryable means a port
// rediscovery may help.
type TransportError struct {
	Op        string
	URL       string
	Err       error
	retryable bool
}

func (e *TransportError) Error() string {
	return fmt.Sprintf("tvbox: %s %s failed: %v", e.Op, e.URL, e.Err)
}

func (e *TransportError) Is(target error) bool { return target == ErrTransport }
func (e *TransportError) Unwrap() error        { return e.Err }
