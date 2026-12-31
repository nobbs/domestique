package main

import (
	"log/slog"
	"slices"
	"sync"

	"github.com/nobbs/domestique/internal/region"
	"github.com/nobbs/domestique/internal/runtimeconfig"
)

// enabledRegions answers the area the live region setting covers. It loads the
// borders for the first region chosen, and joins them again only when the
// setting has changed.
type enabledRegions struct {
	load     func() (*region.Borders, error)
	settings func() runtimeconfig.Values
	borders  *region.Borders
	area     *region.Area
	joined   []string
	mutex    sync.Mutex
}

func newEnabledRegions(
	load func() (*region.Borders, error), settings func() runtimeconfig.Values,
) *enabledRegions {
	return &enabledRegions{load: load, settings: settings}
}

// current is the area in force. A region this build has no border for is left
// out, and the log names how many were. Where that leaves none, nothing is
// inside: only an empty setting lifts the limit.
func (r *enabledRegions) current() *region.Area {
	r.mutex.Lock()
	defer r.mutex.Unlock()

	slugs := r.settings().Surface.Regions
	if slices.Equal(slugs, r.joined) {
		return r.area
	}
	if r.borders == nil {
		borders, err := r.load()
		if err != nil {
			slog.Error("the region borders could not be read, so nothing counts as inside", "error", err)
			borders = &region.Borders{}
		}
		r.borders = borders
	}
	area, unknown := r.borders.Area(slugs)
	if len(unknown) > 0 {
		slog.Warn("enabled regions without a known border are left out", "regions", len(unknown))
	}
	r.area, r.joined = area, slices.Clone(slugs)

	return r.area
}
