package region

import (
	"slices"

	"github.com/nobbs/domestique/internal/measure"
)

// Bounds is the rectangle around an area, in degrees.
type Bounds struct {
	West, South, East, North float64
}

func (b Bounds) including(at measure.Coordinate) Bounds {
	return Bounds{
		West: min(b.West, at.Longitude), East: max(b.East, at.Longitude),
		South: min(b.South, at.Latitude), North: max(b.North, at.Latitude),
	}
}

func (b Bounds) overlaps(other Bounds) bool {
	return b.West <= other.East && other.West <= b.East && b.South <= other.North && other.South <= b.North
}

// Stretch is a run of a line's points that leaves an area. Both indices are
// inclusive; the two ends may themselves lie inside it.
type Stretch struct {
	StartIndex int
	EndIndex   int
}

// Area is a set of regions taken as one. Neighbours may overlap, so a point is
// inside where any one region holds it. A nil area is unlimited.
type Area struct {
	polygons []polygon
	// closed marks an area of no regions as holding nothing rather than everything.
	closed bool
}

// Unlimited reports an area of no regions, which holds every point.
func (a *Area) Unlimited() bool { return a == nil || (len(a.polygons) == 0 && !a.closed) }

// Bounds is the rectangle around the whole area, and false where there is none:
// for an unlimited area, and for one that holds nothing.
func (a *Area) Bounds() (Bounds, bool) {
	if a == nil || len(a.polygons) == 0 {
		return Bounds{}, false
	}
	around := a.polygons[0].bounds
	for index := range a.polygons {
		bounds := a.polygons[index].bounds
		around = around.including(measure.Coordinate{Longitude: bounds.West, Latitude: bounds.South}).
			including(measure.Coordinate{Longitude: bounds.East, Latitude: bounds.North})
	}

	return around, true
}

// Contains reports whether a point lies in the area.
func (a *Area) Contains(at measure.Coordinate) bool {
	if a.Unlimited() {
		return true
	}

	return slices.ContainsFunc(a.polygons, func(shape polygon) bool { return shape.contains(at) })
}

// Outside lists the stretches of a line that leave the area, in order. The
// straight pieces between points count, so two points inside can still leave it.
func (a *Area) Outside(line []measure.Coordinate) []Stretch {
	if a.Unlimited() || len(line) == 0 {
		return nil
	}
	if len(line) == 1 {
		if a.Contains(line[0]) {
			return nil
		}

		return []Stretch{{}}
	}

	var stretches []Stretch
	for index := 1; index < len(line); index++ {
		if a.holds(line[index-1], line[index]) {
			continue
		}
		if last := len(stretches) - 1; last >= 0 && stretches[last].EndIndex == index-1 {
			stretches[last].EndIndex = index

			continue
		}
		stretches = append(stretches, Stretch{StartIndex: index - 1, EndIndex: index})
	}

	return stretches
}

// holds reports whether the straight piece between two points stays inside. It
// can only change sides where it meets a border, so one test between each pair
// of meetings settles the whole piece.
func (a *Area) holds(from, to measure.Coordinate) bool {
	if !a.Contains(from) || !a.Contains(to) {
		return false
	}
	meetings := []float64{0, 1}
	for index := range a.polygons {
		meetings = a.polygons[index].appendMeetings(meetings, from, to)
	}
	slices.Sort(meetings)
	for index := 1; index < len(meetings); index++ {
		if meetings[index] == meetings[index-1] {
			continue
		}
		if !a.Contains(between(from, to, (meetings[index-1]+meetings[index])/2)) {
			return false
		}
	}

	return true
}

// polygon is one closed shape: an outer ring, then the holes in it.
type polygon struct {
	rings  [][]measure.Coordinate
	bounds Bounds
}

// contains counts the borders east of a point. An odd count is inside, and a
// hole's own border turns the count even again.
func (p *polygon) contains(at measure.Coordinate) bool {
	if !p.bounds.overlaps(Bounds{West: at.Longitude, East: at.Longitude, South: at.Latitude, North: at.Latitude}) {
		return false
	}
	inside := false
	p.eachEdge(func(from, to measure.Coordinate) {
		if (from.Latitude > at.Latitude) == (to.Latitude > at.Latitude) {
			return
		}
		share := (at.Latitude - from.Latitude) / (to.Latitude - from.Latitude)
		if at.Longitude < from.Longitude+share*(to.Longitude-from.Longitude) {
			inside = !inside
		}
	})

	return inside
}

// appendMeetings adds where along a piece, from 0 to 1, it meets this border. A
// piece running along an edge adds nothing for it: the edges at its ends do.
func (p *polygon) appendMeetings(meetings []float64, from, to measure.Coordinate) []float64 {
	piece := Bounds{West: from.Longitude, East: from.Longitude, South: from.Latitude, North: from.Latitude}.including(to)
	if !p.bounds.overlaps(piece) {
		return meetings
	}
	east, north := to.Longitude-from.Longitude, to.Latitude-from.Latitude
	p.eachEdge(func(start, end measure.Coordinate) {
		edgeEast, edgeNorth := end.Longitude-start.Longitude, end.Latitude-start.Latitude
		cross := east*edgeNorth - north*edgeEast
		if cross == 0 {
			return
		}
		awayEast, awayNorth := start.Longitude-from.Longitude, start.Latitude-from.Latitude
		along := (awayEast*edgeNorth - awayNorth*edgeEast) / cross
		across := (awayEast*north - awayNorth*east) / cross
		if along > 0 && along < 1 && across >= 0 && across <= 1 {
			meetings = append(meetings, along)
		}
	})

	return meetings
}

func (p *polygon) eachEdge(visit func(from, to measure.Coordinate)) {
	for _, ring := range p.rings {
		for index := range ring {
			visit(ring[(index+len(ring)-1)%len(ring)], ring[index])
		}
	}
}

func between(from, to measure.Coordinate, share float64) measure.Coordinate {
	return measure.Coordinate{
		Longitude: from.Longitude + share*(to.Longitude-from.Longitude),
		Latitude:  from.Latitude + share*(to.Latitude-from.Latitude),
	}
}
