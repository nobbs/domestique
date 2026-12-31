package plan

import (
	"context"
	"math"
	"slices"
	"sort"

	"github.com/nobbs/domestique/internal/measure"
	"github.com/nobbs/domestique/internal/route"
)

const (
	// cueNameMetres is how far past a turn its street is read. The engine folds
	// junctions within 40 m into one turn, so the street lies beyond those.
	cueNameMetres = 50.0
	// roundaboutReachMetres is how far a roundabout's stretch may start from its
	// turn: the engine rounds each stretch's length, which adds up along a line.
	roundaboutReachMetres = 60.0
)

// Spot is a place on a routed line and a point further along it.
type Spot struct {
	At      measure.Coordinate
	Towards measure.Coordinate
}

// WayNamer names the way a line runs on at each spot, empty where it has no
// name. An empty answer names none.
type WayNamer interface {
	WayNames(ctx context.Context, spots []Spot) []string
}

// namedTurns is a measured line's turns, each with the street it leads onto.
func (s *Service) namedTurns(ctx context.Context, measured *Measured) []route.Cue {
	if s.namer == nil || len(measured.Turns) == 0 || len(measured.spots) != len(measured.Turns) {
		return measured.Turns
	}
	names := s.namer.WayNames(ctx, measured.spots)
	if len(names) != len(measured.Turns) {
		return measured.Turns
	}
	turns := slices.Clone(measured.Turns)
	for index := range turns {
		turns[index].Name = names[index]
	}

	return turns
}

// cueSpots is where along the engine's line each turn's street is read: past
// the turn and any roundabout it enters, but no further than halfway to the
// next turn, whose street is another one.
func cueSpots(points []route.Point, ways []RoutedWay, cues []route.Cue, totalMetres float64) []Spot {
	if len(cues) == 0 {
		return nil
	}
	along := cumulativeMetres(points)
	engineMetres := along[len(along)-1]
	scale := engineMetres / totalMetres
	spots := make([]Spot, len(cues))
	for index, cue := range cues {
		from, next := cue.Metres*scale, engineMetres
		if index+1 < len(cues) {
			next = cues[index+1].Metres * scale
		}
		if cue.Turn == route.TurnRoundabout {
			from = math.Min(from+roundaboutMetres(ways, from, engineMetres), next)
		}
		spots[index] = spotAt(points, along, from+math.Min(cueNameMetres, (next-from)/2))
	}

	return spots
}

// spotAt is the place metres along a line, heading for the next vertex far
// enough ahead to tell a direction from.
func spotAt(points []route.Point, along []float64, metres float64) Spot {
	after := sort.Search(len(along)-1, func(index int) bool { return along[index] > metres+1 })
	after = max(after, 1)
	from, to := points[after-1].Coordinate(), points[after].Coordinate()
	share := 0.0
	if length := along[after] - along[after-1]; length > 0 {
		share = min(max((metres-along[after-1])/length, 0), 1)
	}

	return Spot{
		At: measure.Coordinate{
			Longitude: from.Longitude + share*(to.Longitude-from.Longitude),
			Latitude:  from.Latitude + share*(to.Latitude-from.Latitude),
		},
		Towards: to,
	}
}

// roundaboutMetres is how long the line runs around the roundabout nearest a
// turn, zero where the engine reports none there.
func roundaboutMetres(ways []RoutedWay, at, engineMetres float64) float64 {
	if len(ways) == 0 || ways[len(ways)-1].EndMetres <= 0 {
		return 0
	}
	scale := engineMetres / ways[len(ways)-1].EndMetres
	nearest, length := roundaboutReachMetres, 0.0
	start, entered, inside := 0.0, 0.0, false
	for _, way := range ways {
		round := way.Tags["junction"] == "roundabout"
		if round && !inside {
			entered = start
		}
		start = way.EndMetres * scale
		if inside = round; !round {
			continue
		}
		if off := math.Abs(entered - at); off <= nearest {
			nearest, length = off, start-entered
		}
	}

	return length
}
