package v5x

import (
	"fmt"

	tvbox "github.com/dezhishen/tvbox-cli/tvbox"
)

// init follows the plugin convention: blank-import this package and it
// registers its adapters into the default registry. External plugins should do
// the same from their own init().
func init() {
	if err := Register(tvbox.DefaultRegistry()); err != nil {
		panic(fmt.Sprintf("v5x: register adapters: %v", err))
	}
}

// ModernFactory covers TVBox 5.8.0 and newer with one implementation. Future
// versions intentionally map to the same capability set until an interface
// actually changes. Unknown versions also fall back here.
type ModernFactory struct{}

func (ModernFactory) Name() string  { return "v5x-modern" }
func (ModernFactory) Priority() int { return 100 }
func (ModernFactory) Supports(v tvbox.Version) bool {
	return !v.Known || v.AtLeast(5, 8, 0)
}
func (ModernFactory) Provides() tvbox.CapSet {
	return tvbox.NewCapSet(
		tvbox.CapStatus,
		tvbox.CapControl,
		tvbox.CapKey,
		tvbox.CapSearch,
		tvbox.CapRefresh,
		tvbox.CapDanmaku,
	)
}
func (ModernFactory) Create(transport *tvbox.Transport) tvbox.Adapter {
	return &modernAdapter{
		StatusCap:  NewStatusCap(transport),
		ControlCap: NewControlCap(transport),
		KeyCap:     NewKeyCap(transport),
		SearchCap:  NewSearchCap(transport),
		RefreshCap: NewRefreshCap(transport),
		DanmakuCap: NewDanmakuCap(transport),
	}
}

type modernAdapter struct {
	*StatusCap
	*ControlCap
	*KeyCap
	*SearchCap
	*RefreshCap
	*DanmakuCap
}

func (a *modernAdapter) Name() string { return "v5x-modern" }

// LegacyFactory covers TVBox 5.6.x where /media is always {} and do=control is
// a silent no-op (no PlaybackService). Search and refresh still work, so this
// adapter reuses those capability implementations instead of copying them.
type LegacyFactory struct{}

func (LegacyFactory) Name() string  { return "v5x-legacy" }
func (LegacyFactory) Priority() int { return 90 }
func (LegacyFactory) Supports(v tvbox.Version) bool {
	return v.Known && v.AtLeast(5, 0, 0) && v.Before(5, 8, 0)
}
func (LegacyFactory) Provides() tvbox.CapSet {
	return tvbox.NewCapSet(tvbox.CapSearch, tvbox.CapRefresh)
}
func (LegacyFactory) Create(transport *tvbox.Transport) tvbox.Adapter {
	return &legacyAdapter{
		SearchCap:  NewSearchCap(transport),
		RefreshCap: NewRefreshCap(transport),
	}
}

type legacyAdapter struct {
	*SearchCap
	*RefreshCap
}

func (a *legacyAdapter) Name() string { return "v5x-legacy" }

// Register injects the built-in version adapters into a registry.
func Register(registry *tvbox.Registry) error {
	if err := registry.RegisterAdapter(ModernFactory{}); err != nil {
		return err
	}
	return registry.RegisterAdapter(LegacyFactory{})
}
