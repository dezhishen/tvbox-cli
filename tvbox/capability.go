package tvbox

import (
	"context"
	"strings"
)

// Capability is a stable, version-independent feature exposed by the SDK.
type Capability string

const (
	CapStatus  Capability = "status"
	CapControl Capability = "control"
	CapKey     Capability = "key"
	CapSearch  Capability = "search"
	CapRefresh Capability = "refresh"
	CapDanmaku Capability = "danmaku"
)

// AllCapabilities is the canonical capability order used by doctor/CLI.
var AllCapabilities = []Capability{
	CapStatus, CapControl, CapKey, CapSearch, CapRefresh, CapDanmaku,
}

// CapSet is a compact set of capabilities advertised by an adapter.
type CapSet uint32

const (
	capStatusBit CapSet = 1 << iota
	capControlBit
	capKeyBit
	capSearchBit
	capRefreshBit
	capDanmakuBit
)

var capabilityBits = map[Capability]CapSet{
	CapStatus:  capStatusBit,
	CapControl: capControlBit,
	CapKey:     capKeyBit,
	CapSearch:  capSearchBit,
	CapRefresh: capRefreshBit,
	CapDanmaku: capDanmakuBit,
}

func NewCapSet(caps ...Capability) CapSet {
	var set CapSet
	for _, cap := range caps {
		set |= capabilityBits[cap]
	}
	return set
}

func (s CapSet) Has(cap Capability) bool {
	bit, ok := capabilityBits[cap]
	return ok && s&bit != 0
}

func (s CapSet) List() []Capability {
	out := make([]Capability, 0, len(AllCapabilities))
	for _, cap := range AllCapabilities {
		if s.Has(cap) {
			out = append(out, cap)
		}
	}
	return out
}

func (s CapSet) String() string {
	parts := make([]string, 0, len(AllCapabilities))
	for _, cap := range s.List() {
		parts = append(parts, string(cap))
	}
	return strings.Join(parts, ",")
}

func (c Capability) Valid() bool {
	_, ok := capabilityBits[c]
	return ok
}

// Adapter is the common identity of a version adapter.
type Adapter interface {
	Name() string
}

// Capability interfaces. An adapter may implement only the capabilities it
// advertises; the registry is responsible for routing each call.
type (
	StatusAdapter interface {
		Adapter
		Status(context.Context) (*Session, error)
	}

	ControlAdapter interface {
		Adapter
		Control(context.Context, ControlAction) error
	}

	KeyAdapter interface {
		Adapter
		SendKey(context.Context, RemoteKey, KeyAction, string) (*KeyResult, error)
	}

	SearchAdapter interface {
		Adapter
		Search(context.Context, string) error
	}

	RefreshAdapter interface {
		Adapter
		Refresh(context.Context, RefreshTarget, RefreshOptions) (string, error)
	}

	DanmakuAdapter interface {
		Adapter
		Danmaku(context.Context, string) error
	}
)

// CapabilityInfo is a standard report row for doctor/capabilities commands.
type CapabilityInfo struct {
	Capability Capability `json:"capability"`
	Supported  bool       `json:"supported"`
	Adapter    string     `json:"adapter,omitempty"`
	Reason     string     `json:"reason,omitempty"`
}
