package sync

import (
	"context"
	"fmt"
	"log/slog"
	"slices"

	"github.com/nobbs/domestique/internal/route"
)

// withoutNewOutside leaves out the source routes that leave the enabled area
// anywhere and that the library has never held. A route is taken or left whole: its
// other stages would make it a known one, whose missing stage the next read
// would add. The local source is exempt; its plans are limited where they are
// drawn.
func (s *Service) withoutNewOutside(
	ctx context.Context, provider route.Provider, stages []route.Route,
) ([]route.Route, error) {
	if s.enabled == nil || provider == route.ProviderLocal {
		return stages, nil
	}
	area := s.enabled()
	if area.Unlimited() {
		return stages, nil
	}

	outside := make(map[int64]bool)
	for index := range stages {
		if len(area.Outside(route.Line(stages[index].Geometry()))) > 0 {
			outside[stages[index].Key().SourceRouteID()] = true
		}
	}
	if len(outside) == 0 {
		return stages, nil
	}
	// A record that cannot be read fails the source: taking its routes for new
	// ones would drop them, and a dropped route is deleted from every target.
	known, err := s.state.KnownRoutes(ctx, provider)
	if err != nil {
		return nil, fmt.Errorf("reading the known routes: %w", err)
	}
	for _, routeID := range known {
		delete(outside, routeID)
	}
	if len(outside) > 0 {
		slog.Info("new routes outside the enabled regions were not imported",
			"provider", string(provider), "routes", len(outside))
	}

	return slices.DeleteFunc(slices.Clone(stages), func(stage route.Route) bool {
		return outside[stage.Key().SourceRouteID()]
	}), nil
}
