// Command regionborders rewrites the region borders the service embeds, from
// the index Geofabrik publishes. Run it by hand and commit what it writes: the
// regions change a few times a year.
package main

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"net/http"
	"os"
	"path"
	"strings"
	"time"
)

const (
	indexURL = "https://download.geofabrik.de/index-v1.json"
	host     = "https://download.geofabrik.de/"
	output   = "internal/region/borders.json.gz"
	timeout  = 2 * time.Minute
	// precision keeps five decimals, about a metre.
	precision = 1e5
)

type index struct {
	Features []struct {
		Properties struct {
			URLs struct {
				Extract string `json:"pbf"`
			} `json:"urls"`
		} `json:"properties"`
		Geometry struct {
			Type        string           `json:"type"`
			Coordinates [][][][2]float64 `json:"coordinates"`
		} `json:"geometry"`
	} `json:"features"`
}

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() (err error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, indexURL, http.NoBody)
	if err != nil {
		return fmt.Errorf("creating the request: %w", err)
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return fmt.Errorf("fetching the index: %w", err)
	}
	defer func() { err = errors.Join(err, response.Body.Close()) }()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("fetching the index: HTTP %d", response.StatusCode)
	}

	file, err := os.Create(output)
	if err != nil {
		return fmt.Errorf("creating the borders file: %w", err)
	}
	count, err := convert(response.Body, file)
	err = errors.Join(err, file.Close())
	if err != nil {
		return err
	}
	log.Printf("wrote %d regions to %s", count, output)

	return nil
}

// convert writes the borders of every region in a Geofabrik index, keyed by the
// slug the service names it by.
func convert(source io.Reader, target io.Writer) (int, error) {
	var published index
	if err := json.NewDecoder(source).Decode(&published); err != nil {
		return 0, fmt.Errorf("reading the index: %w", err)
	}
	borders := make(map[string][][][][2]float64, len(published.Features))
	for position := range published.Features {
		feature := &published.Features[position]
		slug, ok := slugOf(feature.Properties.URLs.Extract)
		if !ok {
			return 0, fmt.Errorf("region %d has no extract under %s", position, host)
		}
		if feature.Geometry.Type != "MultiPolygon" {
			return 0, fmt.Errorf("%s has a %s border", slug, feature.Geometry.Type)
		}
		for _, rings := range feature.Geometry.Coordinates {
			for _, ring := range rings {
				for at := range ring {
					ring[at][0] = math.Round(ring[at][0]*precision) / precision
					ring[at][1] = math.Round(ring[at][1]*precision) / precision
				}
			}
		}
		borders[slug] = feature.Geometry.Coordinates
	}

	writer, err := gzip.NewWriterLevel(target, gzip.BestCompression)
	if err != nil {
		return 0, fmt.Errorf("compressing the borders: %w", err)
	}
	if err := errors.Join(json.NewEncoder(writer).Encode(borders), writer.Close()); err != nil {
		return 0, fmt.Errorf("writing the borders: %w", err)
	}

	return len(borders), nil
}

// slugOf reads a region's slug off its extract's address. Geofabrik has
// published an extract both beside its region's folder and inside it.
func slugOf(extract string) (string, bool) {
	trimmed, ok := strings.CutPrefix(extract, host)
	if !ok {
		return "", false
	}
	slug, ok := strings.CutSuffix(trimmed, "-latest.osm.pbf")
	if !ok {
		return "", false
	}
	if folder, name := path.Split(slug); path.Base(folder) == name {
		return path.Clean(folder), true
	}

	return slug, true
}
