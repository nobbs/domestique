package main

import (
	"fmt"
	"log/slog"
	"slices"
	"sync"

	"github.com/nobbs/domestique/internal/httpapi"
	"github.com/nobbs/domestique/internal/osmindex"
	"github.com/nobbs/domestique/internal/region"
	"github.com/nobbs/domestique/internal/surface"
)

// enabledRegions answers the area a changing list of regions covers. It loads
// the borders for the first region named, and joins them again only when the
// list has changed.
type enabledRegions struct {
	load    func() (*region.Borders, error)
	slugs   func() []string
	borders *region.Borders
	area    *region.Area
	joined  []string
	mutex   sync.Mutex
}

func newEnabledRegions(
	load func() (*region.Borders, error), slugs func() []string,
) *enabledRegions {
	return &enabledRegions{load: load, slugs: slugs}
}

// regionBorders answers the outlines of the regions asked for, leaving out one
// with none.
func regionBorders(load func() (*region.Borders, error)) httpapi.RegionBorders {
	return func(slugs []string) ([]httpapi.RegionBorder, error) {
		borders, err := load()
		if err != nil {
			return nil, fmt.Errorf("loading the region borders: %w", err)
		}
		held := make([]httpapi.RegionBorder, 0, len(slugs))
		for _, slug := range slugs {
			if borders.Known(slug) {
				held = append(held, httpapi.RegionBorder{Region: slug, Polygons: borders.Outline(slug)})
			}
		}

		return held, nil
	}
}

// surfaceMap is the live surface index: the ways it holds, and what it was
// built from.
type surfaceMap interface {
	surface.Source
	Metadata() (osmindex.Metadata, bool)
}

// newSurfaceAnnotator limits the annotator to the regions the live index was
// built from, which the setting is ahead of until a rebuild succeeds.
func newSurfaceAnnotator(
	index surfaceMap, cache surface.Cache, load func() (*region.Borders, error),
) *surface.Annotator {
	return surface.NewAnnotator(index, cache, newEnabledRegions(load, builtRegions(index)).current)
}

// builtRegions names the regions the live index was built from, none without one.
func builtRegions(index surfaceMap) func() []string {
	return func() []string {
		metadata, _ := index.Metadata()

		return metadata.Regions
	}
}

// current is the area in force. A region this build has no border for is left
// out, and the log names how many were. Where that leaves none, nothing is
// inside: only an empty list lifts the limit.
func (r *enabledRegions) current() *region.Area {
	r.mutex.Lock()
	defer r.mutex.Unlock()

	slugs := r.slugs()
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
