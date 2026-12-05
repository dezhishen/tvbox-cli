package tvbox

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"
)

// AdapterFactory declares which app versions and capabilities an adapter
// covers. Version ranges are plugin metadata, so the Client never needs a
// version switch.
type AdapterFactory interface {
	Name() string
	Priority() int
	Supports(v Version) bool
	Provides() CapSet
	Create(t *Transport) Adapter
}

// AdapterHandler is a CLI command implementation. It only depends on Client
// and standard data, never on transport/protocol details.
type AdapterHandler func(ctx context.Context, c *Client, args []string) (data any, text string, err error)

// Command is a CLI command registered as a plugin.
type Command struct {
	Name    string
	Aliases []string
	Usage   string
	Summary string
	// Local commands run without TVBox config/Client, for example self-update.
	Local bool
	// NoClient resolves config but skips creating a TVBox Client, for commands
	// such as `adb` that only need host/adb settings.
	NoClient bool
	Run      AdapterHandler
}

// Registry is the plugin injection point for adapters, version probes and CLI
// commands.
type Registry struct {
	mu        sync.RWMutex
	factories map[string]AdapterFactory
	probes    map[string]VersionProbe
	commands  map[string]Command
	aliases   map[string]string
}

func NewRegistry() *Registry {
	r := &Registry{
		factories: make(map[string]AdapterFactory),
		probes:    make(map[string]VersionProbe),
		commands:  make(map[string]Command),
		aliases:   make(map[string]string),
	}
	// Built-in probes are themselves plugins; production code can add more.
	_ = r.RegisterProbe(HeaderVersionProbe{})
	_ = r.RegisterProbe(HTMLVersionProbe{})
	return r
}

var defaultRegistry = NewRegistry()

// DefaultRegistry is shared by library users and cmd/tvctl.
func DefaultRegistry() *Registry { return defaultRegistry }

func (r *Registry) RegisterAdapter(factory AdapterFactory) error {
	if factory == nil {
		return &InvalidArgumentError{Field: "adapter", Reason: "must not be nil"}
	}
	name := strings.TrimSpace(factory.Name())
	if name == "" {
		return &InvalidArgumentError{Field: "adapter name", Reason: "must not be empty"}
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.factories[name]; exists {
		return fmt.Errorf("%w: adapter %q already registered", ErrPluginConflict, name)
	}
	r.factories[name] = factory
	return nil
}

func (r *Registry) RegisterProbe(probe VersionProbe) error {
	if probe == nil {
		return &InvalidArgumentError{Field: "version probe", Reason: "must not be nil"}
	}
	name := strings.TrimSpace(probe.Name())
	if name == "" {
		return &InvalidArgumentError{Field: "version probe name", Reason: "must not be empty"}
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.probes[name]; exists {
		return fmt.Errorf("%w: version probe %q already registered", ErrPluginConflict, name)
	}
	r.probes[name] = probe
	return nil
}

func (r *Registry) RegisterCommand(command Command) error {
	name := strings.TrimSpace(command.Name)
	if name == "" {
		return &InvalidArgumentError{Field: "command name", Reason: "must not be empty"}
	}
	if command.Run == nil {
		return &InvalidArgumentError{Field: "command run", Value: name, Reason: "must not be nil"}
	}

	command.Name = name
	aliases := make([]string, 0, len(command.Aliases))
	for _, alias := range command.Aliases {
		alias = strings.TrimSpace(alias)
		if alias == "" || alias == name {
			continue
		}
		aliases = append(aliases, alias)
	}
	command.Aliases = aliases

	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.commands[name]; exists {
		return fmt.Errorf("%w: command %q already registered", ErrPluginConflict, name)
	}
	if _, exists := r.aliases[name]; exists {
		return fmt.Errorf("%w: %q is already an alias", ErrPluginConflict, name)
	}
	for _, alias := range aliases {
		if _, exists := r.commands[alias]; exists {
			return fmt.Errorf("%w: alias %q collides with a command", ErrPluginConflict, alias)
		}
		if _, exists := r.aliases[alias]; exists {
			return fmt.Errorf("%w: alias %q already registered", ErrPluginConflict, alias)
		}
	}
	r.commands[name] = command
	for _, alias := range aliases {
		r.aliases[alias] = name
	}
	return nil
}

// Resolve picks the highest-priority adapter that supports the detected version
// and advertises the requested capability. Multiple app versions intentionally
// map to the same factory.
func (r *Registry) Resolve(version Version, capability Capability) (AdapterFactory, error) {
	if !capability.Valid() {
		return nil, &InvalidArgumentError{Field: "capability", Value: string(capability)}
	}

	r.mu.RLock()
	factories := make([]AdapterFactory, 0, len(r.factories))
	for _, factory := range r.factories {
		factories = append(factories, factory)
	}
	r.mu.RUnlock()

	if len(factories) == 0 {
		return nil, &UnsupportedError{
			Capability: capability,
			Version:    version,
			Reason:     "no adapters registered",
		}
	}

	candidates := make([]AdapterFactory, 0, len(factories))
	supportsVersion := false
	for _, factory := range factories {
		if !factory.Supports(version) {
			continue
		}
		supportsVersion = true
		if factory.Provides().Has(capability) {
			candidates = append(candidates, factory)
		}
	}
	if len(candidates) == 0 {
		reason := "no adapter supports this app version"
		if supportsVersion {
			reason = "adapters for this app version do not provide this capability"
		}
		return nil, &UnsupportedError{Capability: capability, Version: version, Reason: reason}
	}

	sort.SliceStable(candidates, func(i, j int) bool {
		if candidates[i].Priority() != candidates[j].Priority() {
			return candidates[i].Priority() > candidates[j].Priority()
		}
		return candidates[i].Name() < candidates[j].Name()
	})
	return candidates[0], nil
}

func (r *Registry) Probes() []VersionProbe {
	r.mu.RLock()
	probes := make([]VersionProbe, 0, len(r.probes))
	for _, probe := range r.probes {
		probes = append(probes, probe)
	}
	r.mu.RUnlock()

	sort.SliceStable(probes, func(i, j int) bool {
		if probes[i].Priority() != probes[j].Priority() {
			return probes[i].Priority() > probes[j].Priority()
		}
		return probes[i].Name() < probes[j].Name()
	})
	return probes
}

func (r *Registry) LookupCommand(name string) (Command, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if command, ok := r.commands[name]; ok {
		return command, true
	}
	if canonical, ok := r.aliases[name]; ok {
		command, exists := r.commands[canonical]
		return command, exists
	}
	return Command{}, false
}

func (r *Registry) Commands() []Command {
	r.mu.RLock()
	commands := make([]Command, 0, len(r.commands))
	for _, command := range r.commands {
		commands = append(commands, command)
	}
	r.mu.RUnlock()

	sort.SliceStable(commands, func(i, j int) bool { return commands[i].Name < commands[j].Name })
	return commands
}

// Package-level helpers register into DefaultRegistry, which keeps third-party
// plugin packages simple:
//
//	func Register() error { return tvbox.RegisterAdapter(myFactory{}) }
func RegisterAdapter(factory AdapterFactory) error { return defaultRegistry.RegisterAdapter(factory) }
func RegisterProbe(probe VersionProbe) error       { return defaultRegistry.RegisterProbe(probe) }
func RegisterCommand(command Command) error        { return defaultRegistry.RegisterCommand(command) }
