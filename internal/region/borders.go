// Package region knows where the Geofabrik regions lie, and says whether a
// point or a line is inside a chosen set of them.
package region

import (
	"bytes"
	"compress/gzip"
	_ "embed"
	"encoding/json"
	"fmt"
	"slices"

	"github.com/nobbs/domestique/internal/measure"
)

// published is every region's border, written by dev/regionborders: gzipped
// JSON from slug to polygons, each a list of rings of [longitude, latitude].
//
//go:embed borders.json.gz
var published []byte

// Borders holds the outline of every region Geofabrik publishes.
type Borders struct {
	polygons map[string][]polygon
}

// Load decodes the borders embedded in the binary.
func Load() (*Borders, error) {
	return decode(published)
}

func decode(compressed []byte) (*Borders, error) {
	reader, err := gzip.NewReader(bytes.NewReader(compressed))
	if err != nil {
		return nil, fmt.Errorf("region: opening the borders: %w", err)
	}
	var outlines map[string][][][][2]float64
	if err := json.NewDecoder(reader).Decode(&outlines); err != nil {
		return nil, fmt.Errorf("region: decoding the borders: %w", err)
	}

	borders := &Borders{polygons: make(map[string][]polygon, len(outlines))}
	for slug, outline := range outlines {
		polygons := make([]polygon, len(outline))
		for index, rings := range outline {
			polygons[index] = newPolygon(rings)
		}
		borders.polygons[slug] = polygons
	}

	return borders, nil
}

// Known reports whether a region's border is held.
func (b *Borders) Known(slug string) bool {
	_, known := b.polygons[slug]

	return known
}

// Outline is one region's border as polygons of rings of [longitude, latitude],
// each polygon its outline and then the holes in it. It is empty for a region
// whose border is not held.
func (b *Borders) Outline(slug string) [][][][]float64 {
	outline := make([][][][]float64, len(b.polygons[slug]))
	for index, shape := range b.polygons[slug] {
		outline[index] = make([][][]float64, len(shape.rings))
		for at, ring := range shape.rings {
			outline[index][at] = make([][]float64, len(ring))
			for vertex, point := range ring {
				outline[index][at][vertex] = []float64{point.Longitude, point.Latitude}
			}
		}
	}

	return outline
}

// Area joins regions into one area, and names those left out because their
// border is not held. No regions is the unlimited area, which holds every
// point; regions of which none is known hold nothing.
func (b *Borders) Area(slugs []string) (area *Area, unknown []string) {
	area = &Area{closed: len(slugs) > 0}
	for _, slug := range slugs {
		if !b.Known(slug) {
			unknown = append(unknown, slug)
		}
		area.polygons = slices.Concat(area.polygons, b.polygons[slug])
	}

	return area, unknown
}

func newPolygon(rings [][][2]float64) polygon {
	shape := polygon{rings: make([][]measure.Coordinate, len(rings))}
	for index, ring := range rings {
		shape.rings[index] = make([]measure.Coordinate, len(ring))
		for at, point := range ring {
			vertex := measure.Coordinate{Longitude: point[0], Latitude: point[1]}
			shape.rings[index][at] = vertex
			if index == 0 && at == 0 {
				shape.bounds = Bounds{West: vertex.Longitude, East: vertex.Longitude, South: vertex.Latitude, North: vertex.Latitude}
			}
			shape.bounds = shape.bounds.including(vertex)
		}
	}

	return shape
}
