package mywhoosh

import (
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"sync"
)

// The roads of the worlds come from the Bilifit project, whose licence is beside
// them: one point about every 300 m, in the frame MyWhoosh quotes most rides in.
//
//go:embed roads/worlds.json
var worldRoads []byte

const (
	metresPerDegree = 111_200
	// roadCellMetres is the grain of the distance grid a shift is searched on,
	// and roadReachMetres how far from a road that grid still tells distances.
	roadCellMetres  = 40
	roadReachMetres = 300
	// shiftStepMetres is the coarse search's step, and shiftRestMetres where
	// halving it stops.
	shiftStepMetres = 120
	shiftRestMetres = 2
	fitSamples      = 80
	// minFitMetres keeps a short ride, which fits some road anywhere, out.
	minFitMetres = 4_000
	// maxFitMetres is the median distance to a road a fit may have, and
	// minFitLead how many times farther off the next best world has to be.
	maxFitMetres = 16
	minFitLead   = 1.8
	// maxKeptFits bounds the remembered answers.
	maxKeptFits = 256
)

// LonLat is one position, longitude first.
type LonLat = [2]float64

// WorldRoads are the roads of the world a ride was ridden in, moved into the
// frame that ride's own coordinates are quoted in.
type WorldRoads struct {
	World string
	Lines [][]LonLat
}

// Roads finds the world a ride was ridden in by its line alone: a MyWhoosh ride
// names no world, and some are recorded hundreds of kilometres from the rest of
// theirs, though never turned or scaled.
type Roads struct {
	fits   map[fitKey]roadFit
	worlds []roadWorld
	mu     sync.Mutex
}

type roadWorld struct {
	name  string
	lines [][]LonLat
}

// fitKey tells rides apart well enough to remember an answer by.
type fitKey struct {
	first, last LonLat
	points      int
}

// roadFit is the world a ride fits, and the position on its roads that lies at
// another one in the ride's frame. world is negative for a ride that fits none.
type roadFit struct {
	world    int
	from, to LonLat
}

// moved is a position on the world's roads in the ride's frame. A degree of
// longitude differs in length between the two latitudes, so it is stretched.
func (f *roadFit) moved(position LonLat) LonLat {
	stretch := degreeOfLongitude(f.from[1]) / degreeOfLongitude(f.to[1])

	return LonLat{f.to[0] + (position[0]-f.from[0])*stretch, f.to[1] + position[1] - f.from[1]}
}

// NewRoads reads the roads built into this binary.
func NewRoads() (*Roads, error) { return newRoads(worldRoads) }

func newRoads(document []byte) (*Roads, error) {
	var stored []struct {
		Name  string     `json:"name"`
		Roads [][]LonLat `json:"roads"`
	}
	if err := json.Unmarshal(document, &stored); err != nil {
		return nil, fmt.Errorf("reading the MyWhoosh roads: %w", err)
	}
	roads := &Roads{fits: make(map[fitKey]roadFit)}
	for _, world := range stored {
		if world.Name == "" || len(world.Roads) == 0 || slices.ContainsFunc(world.Roads,
			func(line []LonLat) bool { return len(line) < 2 }) {
			return nil, errors.New("reading the MyWhoosh roads: a world without a name or a road")
		}
		roads.worlds = append(roads.worlds, roadWorld{name: world.Name, lines: world.Roads})
	}

	return roads, nil
}

// Under returns the roads of the world one ride was ridden in. found is false for
// a ride in no world whose roads are known.
func (r *Roads) Under(ride []LonLat) (under WorldRoads, found bool) {
	if len(ride) < 2 {
		return WorldRoads{}, false
	}
	key := fitKey{first: ride[0], last: ride[len(ride)-1], points: len(ride)}
	r.mu.Lock()
	defer r.mu.Unlock()
	fit, known := r.fits[key]
	if !known {
		fit = r.fit(ride)
		if len(r.fits) >= maxKeptFits {
			clear(r.fits)
		}
		r.fits[key] = fit
	}
	if fit.world < 0 {
		return WorldRoads{}, false
	}
	world := &r.worlds[fit.world]
	under = WorldRoads{World: world.name, Lines: make([][]LonLat, len(world.lines))}
	for index, line := range world.lines {
		moved := make([]LonLat, len(line))
		for at, position := range line {
			moved[at] = fit.moved(position)
		}
		under.Lines[index] = moved
	}

	return under, true
}

// fit tries every world where its roads are, then every world moved, and keeps a
// moved one only where it is clearly better than the next.
func (r *Roads) fit(ride []LonLat) roadFit {
	none := roadFit{world: -1}
	samples, metres := sampled(ride)
	if metres < minFitMetres {
		return none
	}
	for index := range r.worlds {
		plane := planeOf(r.worlds[index].lines)
		if plane.median(plane.points(samples), point{}) <= maxFitMetres {
			return roadFit{world: index}
		}
	}

	best, next, fitted := math.Inf(1), math.Inf(1), none
	for index := range r.worlds {
		plane := planeOf(r.worlds[index].lines)
		// Measured from the ride's own middle: a degree of longitude is shorter
		// at another latitude, and the ride was drawn at its own.
		centre := middle(samples)
		points := localPoints(samples, centre)
		shift := plane.search(points)
		median := plane.median(points, shift)
		if median >= best {
			next = min(next, median)

			continue
		}
		next, best = best, median
		fitted = roadFit{world: index, from: plane.position(shift), to: centre}
	}
	if best > maxFitMetres || next < best*minFitLead {
		return none
	}

	return fitted
}

// point is a position in metres on one world's plane.
type point struct{ x, y float64 }

func (p point) plus(other point) point { return point{p.x + other.x, p.y + other.y} }

type segment struct{ from, to point }

// distance is how far a position lies from the segment, in metres.
func (s segment) distance(p point) float64 {
	dx, dy := s.to.x-s.from.x, s.to.y-s.from.y
	along := 0.0
	if square := dx*dx + dy*dy; square > 0 {
		along = min(1, max(0, ((p.x-s.from.x)*dx+(p.y-s.from.y)*dy)/square))
	}

	return math.Hypot(p.x-s.from.x-along*dx, p.y-s.from.y-along*dy)
}

// roadPlane is one world's roads in metres around their middle.
type roadPlane struct {
	segments []segment
	centre   LonLat
	low      point
	high     point
}

func planeOf(lines [][]LonLat) roadPlane {
	plane := roadPlane{
		centre: middle(slices.Concat(lines...)),
		low:    point{math.Inf(1), math.Inf(1)}, high: point{math.Inf(-1), math.Inf(-1)},
	}
	for _, line := range lines {
		points := localPoints(line, plane.centre)
		for index, p := range points {
			plane.low = point{min(plane.low.x, p.x), min(plane.low.y, p.y)}
			plane.high = point{max(plane.high.x, p.x), max(plane.high.y, p.y)}
			if index > 0 {
				plane.segments = append(plane.segments, segment{points[index-1], p})
			}
		}
	}

	return plane
}

func (p *roadPlane) points(positions []LonLat) []point { return localPoints(positions, p.centre) }

func (p *roadPlane) position(at point) LonLat {
	return LonLat{p.centre[0] + at.x/degreeOfLongitude(p.centre[1]), p.centre[1] + at.y/metresPerDegree}
}

// median is the middle distance between the moved points and the nearest road.
func (p *roadPlane) median(points []point, shift point) float64 {
	distances := make([]float64, len(points))
	for index, at := range points {
		nearest := math.Inf(1)
		for _, road := range p.segments {
			nearest = min(nearest, road.distance(at.plus(shift)))
		}
		distances[index] = nearest
	}
	slices.Sort(distances)

	return distances[len(distances)/2]
}

// search is the shift that brings the points nearest the roads on the whole: a
// coarse pass over the whole world, then ever smaller steps around the best.
func (p *roadPlane) search(points []point) point {
	grid := p.grid()
	best, cost := point{}, math.Inf(1)
	try := func(shift point) {
		if total := grid.total(points, shift, cost); total < cost {
			best, cost = shift, total
		}
	}
	for x := p.low.x; x <= p.high.x; x += shiftStepMetres {
		for y := p.low.y; y <= p.high.y; y += shiftStepMetres {
			try(point{x, y})
		}
	}
	for step := shiftStepMetres / 2.0; step >= shiftRestMetres; step /= 2 {
		around := best
		for _, x := range []float64{-step, 0, step} {
			for _, y := range []float64{-step, 0, step} {
				try(around.plus(point{x, y}))
			}
		}
	}

	return best
}

// roadGrid holds the distance to the nearest road at each cell's middle.
type roadGrid struct {
	metres        []float32
	low           point
	width, height int
}

func (p *roadPlane) grid() roadGrid {
	grid := roadGrid{low: p.low.plus(point{-roadReachMetres, -roadReachMetres})}
	grid.width = int((p.high.x-p.low.x+2*roadReachMetres)/roadCellMetres) + 1
	grid.height = int((p.high.y-p.low.y+2*roadReachMetres)/roadCellMetres) + 1
	grid.metres = slices.Repeat([]float32{roadReachMetres}, grid.width*grid.height)
	for _, road := range p.segments {
		fromX, fromY := grid.cell(point{
			min(road.from.x, road.to.x) - roadReachMetres, min(road.from.y, road.to.y) - roadReachMetres,
		})
		toX, toY := grid.cell(point{
			max(road.from.x, road.to.x) + roadReachMetres, max(road.from.y, road.to.y) + roadReachMetres,
		})
		for y := max(0, fromY); y <= min(toY, grid.height-1); y++ {
			for x := max(0, fromX); x <= min(toX, grid.width-1); x++ {
				centre := grid.low.plus(point{(float64(x) + 0.5) * roadCellMetres, (float64(y) + 0.5) * roadCellMetres})
				held := &grid.metres[y*grid.width+x]
				*held = min(*held, float32(road.distance(centre)))
			}
		}
	}

	return grid
}

func (g *roadGrid) cell(at point) (x, y int) {
	return int(math.Floor((at.x - g.low.x) / roadCellMetres)), int(math.Floor((at.y - g.low.y) / roadCellMetres))
}

// total adds the distances of the moved points up, and stops once past enough.
func (g *roadGrid) total(points []point, shift point, enough float64) float64 {
	sum := 0.0
	for _, at := range points {
		x, y := g.cell(at.plus(shift))
		if x < 0 || y < 0 || x >= g.width || y >= g.height {
			sum += roadReachMetres
		} else {
			sum += float64(g.metres[y*g.width+x])
		}
		if sum >= enough {
			return sum
		}
	}

	return sum
}

// sampled picks positions evenly spaced along the ride, so that a stop weighs
// nothing, and says how long the ride is.
func sampled(ride []LonLat) (samples []LonLat, metres float64) {
	points := localPoints(ride, ride[0])
	along := make([]float64, len(points))
	for index := 1; index < len(points); index++ {
		along[index] = along[index-1] + math.Hypot(points[index].x-points[index-1].x, points[index].y-points[index-1].y)
	}
	metres = along[len(along)-1]
	samples = make([]LonLat, fitSamples)
	for index := range samples {
		at, _ := slices.BinarySearch(along, metres*float64(index)/(fitSamples-1))
		samples[index] = ride[min(at, len(ride)-1)]
	}

	return samples, metres
}

// middle is the centre of the box around the positions.
func middle(positions []LonLat) LonLat {
	low, high := positions[0], positions[0]
	for _, position := range positions {
		low = LonLat{min(low[0], position[0]), min(low[1], position[1])}
		high = LonLat{max(high[0], position[0]), max(high[1], position[1])}
	}

	return LonLat{(low[0] + high[0]) / 2, (low[1] + high[1]) / 2}
}

func localPoints(positions []LonLat, centre LonLat) []point {
	east := degreeOfLongitude(centre[1])
	points := make([]point, len(positions))
	for index, position := range positions {
		points[index] = point{(position[0] - centre[0]) * east, (position[1] - centre[1]) * metresPerDegree}
	}

	return points
}

func degreeOfLongitude(latitude float64) float64 {
	return metresPerDegree * math.Cos(latitude*math.Pi/180)
}
