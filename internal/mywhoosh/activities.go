package mywhoosh

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
)

// Activity is the narrow view of one MyWhoosh ride this service reads.
type Activity struct {
	StartedAt time.Time
	// SourceID is MyWhoosh's own id, text rather than a number.
	SourceID string
	Sport    string
	// FileID names the ride's FIT file. It is empty until MyWhoosh has made one.
	FileID         string
	DistanceMetres float64
	RideSeconds    float64
	AscentMetres   float64
}

// ActivityPage is one page of a rider's rides.
type ActivityPage struct {
	Activities []Activity
	// Last reports that no page follows this one.
	Last bool
}

// ID is the stable positive number this service keys the ride by, taken from
// SourceID, which is text where every stored id is a number.
func (a *Activity) ID() int64 {
	digest := sha256.Sum256([]byte("mywhoosh:" + a.SourceID))

	return max(int64(binary.BigEndian.Uint64(digest[:8])&math.MaxInt64), 1)
}

// IsRide reports whether this is a bicycle ride: the same account may record
// runs. An entry that names no sport is a ride.
func (a *Activity) IsRide() bool {
	return a.Sport == "" || strings.EqualFold(a.Sport, "cycling")
}

// activityDocument is the subset of a listing entry this package reads. The
// counters are loosely typed because the API has sent them as text and number.
type activityDocument struct {
	ID             string `json:"id"`
	SportType      string `json:"sportType"`
	StartDatetime  string `json:"startDatetime"`
	RideDuration   string `json:"rideDuration"`
	ActivityFileID string `json:"activityFileId"`
	Distance       number `json:"distance"`
	Elevation      number `json:"elevation"`
}

// number reads a JSON number, or one written as text; anything else is zero.
type number float64

// UnmarshalJSON implements json.Unmarshaler.
func (n *number) UnmarshalJSON(raw []byte) error {
	value, err := strconv.ParseFloat(strings.Trim(string(raw), `"`), 64)
	if err != nil || math.IsNaN(value) || math.IsInf(value, 0) {
		value = 0
	}
	*n = number(value)

	return nil
}

// newActivityPage decodes a page entry by entry, so one odd entry costs only
// itself. A page on which every entry is odd is an API that changed.
func newActivityPage(entries []json.RawMessage, current, totalPages int) (ActivityPage, error) {
	page := ActivityPage{Last: len(entries) == 0 || current >= totalPages}
	for _, entry := range entries {
		activity, err := decodeActivity(entry)
		if err != nil {
			continue
		}
		page.Activities = append(page.Activities, activity)
	}
	if len(entries) > 0 && len(page.Activities) == 0 {
		return ActivityPage{}, fmt.Errorf("%w: no listing entry was readable", ErrUnexpected)
	}

	return page, nil
}

func decodeActivity(raw []byte) (Activity, error) {
	var document activityDocument
	if err := json.Unmarshal(raw, &document); err != nil {
		return Activity{}, errors.New("mywhoosh: activity had another shape")
	}
	started, err := time.Parse(time.RFC3339, document.StartDatetime)
	if document.ID == "" || err != nil {
		return Activity{}, errors.New("mywhoosh: activity carried no id or start")
	}

	return Activity{
		SourceID:       document.ID,
		StartedAt:      started.UTC(),
		Sport:          document.SportType,
		FileID:         document.ActivityFileID,
		DistanceMetres: float64(document.Distance) * 1000,
		RideSeconds:    rideSeconds(document.RideDuration),
		AscentMetres:   float64(document.Elevation),
	}, nil
}

// rideSeconds reads "HH:MM:SS.fff", zero for anything else.
func rideSeconds(value string) float64 {
	parts := strings.Split(value, ":")
	if len(parts) != 3 {
		return 0
	}
	total := 0.0
	for _, part := range parts {
		figure, err := strconv.ParseFloat(part, 64)
		if err != nil || figure < 0 || math.IsInf(figure, 0) {
			return 0
		}
		total = total*60 + figure
	}

	return total
}

// summaryDocument is this package's own record of a ride, never anything the
// response carried verbatim.
type summaryDocument struct {
	StartedAt      time.Time `json:"startedAt"`
	ID             string    `json:"id"`
	FileID         string    `json:"fileId"`
	DistanceMetres float64   `json:"distanceMetres"`
	RideSeconds    float64   `json:"rideSeconds"`
	AscentMetres   float64   `json:"ascentMetres"`
}

// Summary is the document stored beside the ride, which FileIDOf reads back.
func (a *Activity) Summary() ([]byte, error) {
	data, err := json.Marshal(summaryDocument{
		StartedAt: a.StartedAt, ID: a.SourceID, FileID: a.FileID,
		DistanceMetres: a.DistanceMetres, RideSeconds: a.RideSeconds, AscentMetres: a.AscentMetres,
	})
	if err != nil {
		return nil, fmt.Errorf("mywhoosh: activity summary: %w", err)
	}

	return data, nil
}

// FileIDOf is the file a stored summary names, false when it names none.
func FileIDOf(summary []byte) (string, bool) {
	var document summaryDocument
	if err := json.Unmarshal(summary, &document); err != nil {
		return "", false
	}

	return document.FileID, document.FileID != ""
}
