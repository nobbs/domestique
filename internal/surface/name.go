package surface

import (
	"context"
	"fmt"
	"math"

	"github.com/nobbs/domestique/internal/measure"
	"github.com/nobbs/domestique/internal/route"
)

// onWayMetres is how far a routed line may sit from the way it runs on. The
// engine draws its lines on the same centrelines, so anything further off is
// another way, whose name would be wrong.
const onWayMetres = 5.0

// NamedSource is a map that also knows what its ways are called. A way without
// a name is missing from the answer.
type NamedSource interface {
	Source
	Names(ctx context.Context, wayIDs []int64) (map[int64]string, error)
}

// Spot is a place on a route and a point further along it, which together say
// which way the route runs there.
type Spot struct {
	At      measure.Coordinate
	Towards measure.Coordinate
}

// WayNames reports the name of the way a route runs on at each spot, empty
// where that way has none, no way lies there, or no map has been built.
func WayNames(ctx context.Context, source NamedSource, spots []Spot) ([]string, error) {
	names := make([]string, len(spots))
	if source.Generation() == "" || len(spots) == 0 {
		return names, nil
	}
	points := make([]route.Point, len(spots))
	for index, spot := range spots {
		points[index] = route.Point{Longitude: spot.At.Longitude, Latitude: spot.At.Latitude}
	}
	ways, err := source.Ways(ctx, points)
	if err != nil {
		return nil, fmt.Errorf("surface: reading ways to name: %w", err)
	}

	wayIDs := make([]int64, len(spots))
	index := measure.NewSnapIndex(wayLines(ways), snapRadiusMetres)
	for at, spot := range spots {
		east, north := index.Offset(spot.At, spot.Towards)
		best := math.Inf(1)
		for _, hit := range index.Near(spot.At) {
			cost := hit.DistanceMetres + headingWeightMetres*(1-hit.Alignment(east, north))
			if hit.DistanceMetres <= onWayMetres && cost < best {
				best, wayIDs[at] = cost, ways[hit.Line].ID
			}
		}
	}
	named, err := source.Names(ctx, wayIDs)
	if err != nil {
		return nil, fmt.Errorf("surface: reading way names: %w", err)
	}
	for at, way := range wayIDs {
		names[at] = named[way]
	}

	return names, nil
}
