package activity

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/nobbs/domestique/internal/measure"
)

// The highest figures a FIT record can hold, and the heights its altitude spans.
// Anything past them in a GPX file is no reading.
const (
	maxRecordedWatts       = 65534
	maxRecordedBeats       = 254
	maxRecordedRevolutions = 254
	minRecordedAltitude    = -500
	maxRecordedAltitude    = 12606.8
)

// errNoReadings is a track without one sensor reading, which is what a file
// whose elements were renamed looks like too.
var errNoReadings = errors.New("decoding GPX: no point carries a sensor reading")

// DecodeRecording decodes an indoor platform's activity file. MyWhoosh answers
// some rides with a GPX file and others with a FIT file, and never says which.
func DecodeRecording(raw []byte) (FIT, error) {
	if isFIT(raw) {
		return DecodeFIT(raw)
	}
	if text, isXML := xmlText(raw); isXML {
		return decodeGPX(text)
	}

	return DecodeFIT(raw)
}

// isFIT is asked before xmlText: a FIT header's first bytes can read as white
// space and a "<".
func isFIT(raw []byte) bool {
	return len(raw) >= 12 && string(raw[8:12]) == ".FIT"
}

// xmlText is the file without its byte order mark, and whether it is XML.
func xmlText(raw []byte) (text []byte, isXML bool) {
	text = bytes.TrimSpace(bytes.TrimPrefix(raw, []byte("\xef\xbb\xbf")))

	return text, bytes.HasPrefix(text, []byte("<"))
}

// gpxFile is what this package reads of a GPX track. Power is an element of its
// own; the heart rate and cadence sit in Garmin's track point extension. Its
// temperature is left out, as no indoor platform measures one.
type gpxFile struct {
	XMLName xml.Name   `xml:"gpx"`
	Points  []gpxPoint `xml:"trk>trkseg>trkpt"`
}

type gpxPoint struct {
	Latitude  string `xml:"lat,attr"`
	Longitude string `xml:"lon,attr"`
	Time      string `xml:"time"`
	Elevation string `xml:"ele"`
	Power     string `xml:"extensions>power"`
	HeartRate string `xml:"extensions>TrackPointExtension>hr"`
	Cadence   string `xml:"extensions>TrackPointExtension>cad"`
}

func decodeGPX(text []byte) (FIT, error) {
	var file gpxFile
	if err := xml.Unmarshal(text, &file); err != nil {
		// The cause may quote the file, so it stays here.
		return FIT{}, errors.New("decoding GPX: not a readable GPX file")
	}
	decoded := FIT{Records: make([]Record, 0, len(file.Points))}
	hasReadings := false
	for index := range file.Points {
		at, err := time.Parse(time.RFC3339, strings.TrimSpace(file.Points[index].Time))
		if err != nil {
			return FIT{}, fmt.Errorf("decoding GPX: point %d carries no readable time", index)
		}
		record := file.Points[index].record(at.UTC())
		hasReadings = hasReadings || record.HasPower || record.HasHeartRate || record.HasCadence
		decoded.Records = append(decoded.Records, record)
	}
	if len(decoded.Records) > 0 && !hasReadings {
		return FIT{}, errNoReadings
	}
	addTrackDistance(decoded.Records)

	return decoded, nil
}

func (p *gpxPoint) record(at time.Time) Record {
	record := Record{Time: at}
	latitude, hasLatitude := gpxNumber(p.Latitude)
	longitude, hasLongitude := gpxNumber(p.Longitude)
	if hasLatitude && hasLongitude && math.Abs(latitude) <= 90 && math.Abs(longitude) <= 180 {
		record.Latitude, record.Longitude, record.HasPosition = latitude, longitude, true
	}
	record.AltitudeMetres, record.HasAltitude = gpxReading(p.Elevation, minRecordedAltitude, maxRecordedAltitude)
	record.PowerWatts, record.HasPower = gpxReading(p.Power, 0, maxRecordedWatts)
	record.CadenceRPM, record.HasCadence = gpxReading(p.Cadence, 0, maxRecordedRevolutions)
	record.HeartRateBPM, record.HasHeartRate = gpxReading(p.HeartRate, 0, maxRecordedBeats)

	return record
}

// gpxReading is a figure from least to most, both included.
func gpxReading(text string, least, most float64) (value float64, ok bool) {
	value, ok = gpxNumber(text)
	if value < least || value > most {
		return 0, false
	}

	return value, ok
}

func gpxNumber(text string) (value float64, ok bool) {
	value, err := strconv.ParseFloat(strings.TrimSpace(text), 64)
	if err != nil || math.IsNaN(value) || math.IsInf(value, 0) {
		return 0, false
	}

	return value, true
}

// addTrackDistance fills the odometer a GPX file has no field for from the
// positions, which an indoor platform moves without a receiver's error.
func addTrackDistance(records []Record) {
	covered := 0.0
	previous := -1
	for index := range records {
		record := &records[index]
		if !record.HasPosition {
			continue
		}
		if previous >= 0 {
			covered += measure.HaversineMetres(
				measure.Coordinate{Longitude: records[previous].Longitude, Latitude: records[previous].Latitude},
				measure.Coordinate{Longitude: record.Longitude, Latitude: record.Latitude},
			)
		}
		record.DistanceMetres, record.HasDistance = covered, true
		previous = index
	}
}
