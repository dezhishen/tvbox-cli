package tvbox

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"
)

var keyIDPattern = regexp.MustCompile(`^[a-zA-Z0-9-]{1,64}$`)

// Client is the version-independent facade used by CLI/MCP/application code.
// It reads the app version at runtime and routes each capability through the
// registry, so callers never switch on firmware versions.
type Client struct {
	opts      Options
	reg       *Registry
	transport *Transport
	createdAt time.Time

	overrideVersion *Version

	versionMu     sync.Mutex
	cachedVersion *VersionInfo

	adapterMu sync.Mutex
	adapters  map[string]Adapter
}

func New(opts Options, registries ...*Registry) (*Client, error) {
	registry := DefaultRegistry()
	if len(registries) > 0 && registries[0] != nil {
		registry = registries[0]
	}

	opts = opts.withDefaults()
	host, port, err := splitHostPort(opts.Host, opts.Port)
	if err != nil {
		return nil, err
	}
	if opts.DiscoveryEnd < opts.DiscoveryStart {
		return nil, &InvalidArgumentError{
			Field:  "discovery range",
			Reason: "end must be >= start",
		}
	}

	var override *Version
	if strings.TrimSpace(opts.Version) != "" {
		parsed, err := ParseVersion(opts.Version)
		if err != nil {
			return nil, &InvalidArgumentError{Field: "version", Value: opts.Version, Reason: err.Error()}
		}
		override = &parsed
	}

	return &Client{
		opts:            opts,
		reg:             registry,
		transport:       newTransport(host, port, opts.Timeout, opts.DiscoveryStart, opts.DiscoveryEnd),
		createdAt:       time.Now(),
		overrideVersion: override,
		adapters:        make(map[string]Adapter),
	}, nil
}

func (c *Client) Host() string { return c.transport.Host() }
func (c *Client) Port() int    { return c.transport.Port() }

func (c *Client) Discover(ctx context.Context) (int, error) {
	return c.transport.Discover(ctx)
}

// VersionInfo returns the runtime-detected version, or the -version override.
// Detection is cached for Options.VersionTTL and can be invalidated.
func (c *Client) VersionInfo(ctx context.Context) (VersionInfo, error) {
	if c.overrideVersion != nil {
		return VersionInfo{Version: *c.overrideVersion, Source: "option", DetectedAt: c.createdAt}, nil
	}

	c.versionMu.Lock()
	defer c.versionMu.Unlock()
	if c.cachedVersion != nil && time.Since(c.cachedVersion.DetectedAt) < c.opts.VersionTTL {
		return *c.cachedVersion, nil
	}

	info, err := c.detectVersion(ctx)
	if err != nil {
		return VersionInfo{}, err
	}
	c.cachedVersion = &info
	return info, nil
}

func (c *Client) InvalidateVersion() {
	c.versionMu.Lock()
	c.cachedVersion = nil
	c.versionMu.Unlock()
}

func (c *Client) detectVersion(ctx context.Context) (VersionInfo, error) {
	if _, err := c.transport.EnsurePort(ctx); err != nil {
		return VersionInfo{}, err
	}

	var firstErr error
	reachable := false
	for _, probe := range c.reg.Probes() {
		version, ok, err := probe.Probe(ctx, c.transport)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		reachable = true
		if ok {
			return newVersionInfo(version, probe.Name()), nil
		}
	}
	if firstErr != nil && !reachable {
		return VersionInfo{}, firstErr
	}
	return newVersionInfo(UnknownVersion, "unknown"), nil
}

func (c *Client) adapterFor(ctx context.Context, capability Capability) (Adapter, error) {
	info, err := c.VersionInfo(ctx)
	if err != nil {
		return nil, err
	}
	factory, err := c.reg.Resolve(info.Version, capability)
	if err != nil {
		return nil, err
	}

	c.adapterMu.Lock()
	defer c.adapterMu.Unlock()
	if adapter, ok := c.adapters[factory.Name()]; ok {
		return adapter, nil
	}
	adapter := factory.Create(c.transport)
	if adapter == nil {
		return nil, fmt.Errorf("%w: factory %q returned nil", ErrPluginContract, factory.Name())
	}
	c.adapters[factory.Name()] = adapter
	return adapter, nil
}

func contractError(adapter string, capability Capability) error {
	return fmt.Errorf(
		"%w: adapter %q declares capability %q but does not implement it",
		ErrPluginContract, adapter, capability,
	)
}

func (c *Client) Status(ctx context.Context) (*Session, error) {
	adapter, err := c.adapterFor(ctx, CapStatus)
	if err != nil {
		return nil, err
	}
	statusAdapter, ok := adapter.(StatusAdapter)
	if !ok {
		return nil, contractError(adapter.Name(), CapStatus)
	}
	return statusAdapter.Status(ctx)
}

func (c *Client) Control(ctx context.Context, action ControlAction) error {
	if !action.Valid() {
		return &InvalidArgumentError{Field: "action", Value: string(action), Allowed: ControlActionNames()}
	}
	adapter, err := c.adapterFor(ctx, CapControl)
	if err != nil {
		return err
	}
	controlAdapter, ok := adapter.(ControlAdapter)
	if !ok {
		return contractError(adapter.Name(), CapControl)
	}
	return controlAdapter.Control(ctx, action)
}

// SendKey sends a remote-control key event to the TV UI. It is used for
// UI automation such as selecting a search result by row/column.
func (c *Client) SendKey(ctx context.Context, key RemoteKey, action KeyAction, id string) (*KeyResult, error) {
	if !key.Valid() {
		return nil, &InvalidArgumentError{Field: "remote key", Value: string(key), Allowed: RemoteKeyNames()}
	}
	if action == "" {
		action = KeyPress
	}
	if !action.Valid() {
		return nil, &InvalidArgumentError{Field: "key action", Value: string(action), Allowed: KeyActionNames()}
	}
	id = strings.TrimSpace(id)
	if action != KeyPress && id == "" {
		return nil, &InvalidArgumentError{Field: "key id", Reason: "required for action " + string(action)}
	}
	if id != "" && !keyIDPattern.MatchString(id) {
		return nil, &InvalidArgumentError{Field: "key id", Value: id, Reason: "must match [a-zA-Z0-9-]{1,64}"}
	}

	adapter, err := c.adapterFor(ctx, CapKey)
	if err != nil {
		return nil, err
	}
	keyAdapter, ok := adapter.(KeyAdapter)
	if !ok {
		return nil, contractError(adapter.Name(), CapKey)
	}
	return keyAdapter.SendKey(ctx, key, action, id)
}

// ControlAndVerify sends a control action, then polls /media until the state
// matches (or the configured attempts are exhausted). This exists because
// TVBox returns "OK" even when no session exists.
func (c *Client) ControlAndVerify(ctx context.Context, action ControlAction) (*ControlResult, error) {
	if !action.Valid() {
		return nil, &InvalidArgumentError{Field: "action", Value: string(action), Allowed: ControlActionNames()}
	}

	before, err := c.Status(ctx)
	if err != nil {
		return nil, err
	}
	result := &ControlResult{Action: action, Before: before}
	if before == nil {
		return result, &NoSessionError{Action: action}
	}

	if err := c.Control(ctx, action); err != nil {
		return result, err
	}
	result.Sent = true

	if !action.Verifiable() {
		result.Note = "sent; this action has no observable snapshot field to verify"
		return result, nil
	}

	var last *Session
	for attempt := 0; attempt < c.opts.VerifyAttempts; attempt++ {
		if attempt > 0 {
			if err := sleepContext(ctx, c.opts.VerifyInterval); err != nil {
				return result, err
			}
		}

		after, err := c.Status(ctx)
		if err != nil {
			return result, err
		}
		last = after
		if !actionSatisfied(action, before, after) {
			continue
		}

		// Pause is only "really paused" when state=2 and position is frozen.
		if action == ActionPause {
			position := after.PositionMs
			if err := sleepContext(ctx, c.opts.VerifyInterval); err != nil {
				return result, err
			}
			steady, err := c.Status(ctx)
			if err != nil {
				return result, err
			}
			last = steady
			if steady != nil && steady.State == StatePaused && absInt64(steady.PositionMs-position) < 500 {
				result.Verified = true
				result.After = steady
				return result, nil
			}
			continue
		}

		result.Verified = true
		result.After = after
		return result, nil
	}

	result.After = last
	return result, &VerifyError{Action: action, Before: before, After: last}
}

func (c *Client) Toggle(ctx context.Context) (*ControlResult, error) {
	session, err := c.Status(ctx)
	if err != nil {
		return nil, err
	}
	if session == nil {
		return nil, fmt.Errorf("%w: toggle requires an active session", ErrNoSession)
	}
	if session.State == StatePlaying {
		return c.ControlAndVerify(ctx, ActionPause)
	}
	return c.ControlAndVerify(ctx, ActionPlay)
}

func (c *Client) Search(ctx context.Context, word string) error {
	if strings.TrimSpace(word) == "" {
		return &InvalidArgumentError{Field: "word", Reason: "must not be empty"}
	}
	adapter, err := c.adapterFor(ctx, CapSearch)
	if err != nil {
		return err
	}
	searchAdapter, ok := adapter.(SearchAdapter)
	if !ok {
		return contractError(adapter.Name(), CapSearch)
	}
	return searchAdapter.Search(ctx, word)
}

func (c *Client) Refresh(ctx context.Context, target RefreshTarget, opts RefreshOptions) (string, error) {
	if !target.Valid() {
		return "", &InvalidArgumentError{Field: "refresh target", Value: string(target), Allowed: RefreshTargetNames()}
	}
	adapter, err := c.adapterFor(ctx, CapRefresh)
	if err != nil {
		return "", err
	}
	refreshAdapter, ok := adapter.(RefreshAdapter)
	if !ok {
		return "", contractError(adapter.Name(), CapRefresh)
	}
	return refreshAdapter.Refresh(ctx, target, opts)
}

func (c *Client) Danmaku(ctx context.Context, text string) error {
	if strings.TrimSpace(text) == "" {
		return &InvalidArgumentError{Field: "danmaku text", Reason: "must not be empty"}
	}
	adapter, err := c.adapterFor(ctx, CapDanmaku)
	if err != nil {
		return err
	}
	danmakuAdapter, ok := adapter.(DanmakuAdapter)
	if !ok {
		return contractError(adapter.Name(), CapDanmaku)
	}
	return danmakuAdapter.Danmaku(ctx, text)
}

// Capabilities reports which capabilities the detected version supports and
// which adapter will serve each one.
func (c *Client) Capabilities(ctx context.Context) ([]CapabilityInfo, error) {
	info, err := c.VersionInfo(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]CapabilityInfo, 0, len(AllCapabilities))
	for _, capability := range AllCapabilities {
		item := CapabilityInfo{Capability: capability}
		factory, err := c.reg.Resolve(info.Version, capability)
		if err != nil {
			var unsupported *UnsupportedError
			if errors.As(err, &unsupported) {
				item.Reason = unsupported.Reason
			} else {
				item.Reason = err.Error()
			}
		} else {
			item.Supported = true
			item.Adapter = factory.Name()
		}
		out = append(out, item)
	}
	return out, nil
}

func actionSatisfied(action ControlAction, before, after *Session) bool {
	switch action {
	case ActionPlay:
		return after != nil && after.State == StatePlaying
	case ActionPause:
		return after != nil && after.State == StatePaused
	case ActionStop:
		return after == nil || after.State == StateIdle
	case ActionNext, ActionPrev:
		return after != nil && before != nil &&
			(after.URL != before.URL || after.Episode != before.Episode)
	case ActionReplay:
		if after == nil || before == nil {
			return false
		}
		if after.URL != before.URL || after.Episode != before.Episode {
			return true
		}
		return after.PositionMs < before.PositionMs
	default:
		return true
	}
}

func sleepContext(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return nil
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func absInt64(v int64) int64 {
	if v < 0 {
		return -v
	}
	return v
}
