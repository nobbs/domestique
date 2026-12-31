package plan

import (
	"fmt"

	"github.com/nobbs/domestique/internal/measure"
	"github.com/nobbs/domestique/internal/region"
	"github.com/nobbs/domestique/internal/route"
)

// OutsideError reports a plan refused for leaving the enabled area. Its text
// names waypoints by their number, never by where they are.
type OutsideError struct{ Reason string }

func (e *OutsideError) Error() string { return e.Reason }

// Excursion is a stretch of a routed line outside the enabled area. The indices
// are inclusive points of the line, and the waypoints, counted from zero, the
// ones it lies between.
type Excursion struct {
	StartIndex   int
	EndIndex     int
	FromWaypoint int
	ToWaypoint   int
}

func (w *Waypoint) coordinate() measure.Coordinate {
	return measure.Coordinate{Longitude: w.Longitude, Latitude: w.Latitude}
}

// waypointsInside refuses waypoints outside the area, naming the first.
func waypointsInside(area *region.Area, waypoints []Waypoint) error {
	for index := range waypoints {
		if !area.Contains(waypoints[index].coordinate()) {
			return &OutsideError{Reason: fmt.Sprintf("waypoint %d is outside the enabled regions", index+1)}
		}
	}

	return nil
}

// excursionsOf finds where a routed line leaves the area, and between which
// waypoints. progress holds one entry per waypoint, in order.
func excursionsOf(area *region.Area, geometry []route.Point, progress []Progress) []Excursion {
	stretches := area.Outside(route.Line(geometry))
	if len(stretches) == 0 || len(progress) == 0 {
		return nil
	}
	distances := cumulativeMetres(geometry)
	excursions := make([]Excursion, len(stretches))
	for index, stretch := range stretches {
		excursion := Excursion{
			StartIndex: stretch.StartIndex, EndIndex: stretch.EndIndex, ToWaypoint: len(progress) - 1,
		}
		for waypoint := range progress {
			if progress[waypoint].DistanceMetres <= distances[stretch.StartIndex] {
				excursion.FromWaypoint = waypoint
			}
			if progress[waypoint].DistanceMetres >= distances[stretch.EndIndex] {
				excursion.ToWaypoint = waypoint

				break
			}
		}
		excursions[index] = excursion
	}

	return excursions
}

// staysInside refuses a line about to be stored that leaves the enabled area. A
// preview answers one, so that its waypoints can be put right.
func (m *Measured) staysInside() error {
	if len(m.Outside) == 0 {
		return nil
	}

	return &OutsideError{Reason: fmt.Sprintf(
		"the route leaves the enabled regions between waypoints %d and %d",
		m.Outside[0].FromWaypoint+1, m.Outside[0].ToWaypoint+1,
	)}
}
