package sqlite

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/nobbs/domestique/internal/rider"
	"github.com/nobbs/domestique/internal/sqlite/internal/sqlcgen"
)

// bestEffortsVersion is which method wrote a stored row. Bump it whenever a
// window, a scaling or the sample cleaning behind these figures changes: rows
// of any other version are worked out again when next read.
const bestEffortsVersion = 1

// bestEfforts reads the best efforts of every ride since a cutoff, first
// working out those of any ride that has none stored.
func (s *Store) bestEfforts(
	ctx context.Context, targetIDs []string, since time.Time,
) ([]sqlcgen.ListActivityBestEffortsRow, error) {
	awaiting, err := s.queries.ListActivitiesAwaitingBestEfforts(ctx, sqlcgen.ListActivitiesAwaitingBestEffortsParams{
		SinceUnix:      since.Unix(),
		EffortsVersion: bestEffortsVersion,
		TargetSlots:    targetIDs,
	})
	if err != nil {
		return nil, fmt.Errorf("listing the rides awaiting best efforts: %w", err)
	}
	for _, ride := range awaiting {
		// A transaction per ride: samples replaced meanwhile cannot be paired with
		// the old ones' figures, and other writers wait for one ride at most.
		if storeErr := s.withTx(ctx, "best efforts", func(queries *sqlcgen.Queries) error {
			return storeBestEfforts(ctx, queries, ride.TargetSlot, ride.WorkoutID)
		}); storeErr != nil {
			return nil, storeErr
		}
	}
	rows, err := s.queries.ListActivityBestEfforts(ctx, sqlcgen.ListActivityBestEffortsParams{
		SinceUnix:   since.Unix(),
		TargetSlots: targetIDs,
	})
	if err != nil {
		return nil, fmt.Errorf("reading the stored best efforts: %w", err)
	}

	return rows, nil
}

// storeBestEfforts works one ride's best efforts out from its stored samples.
// It must run in the transaction that reads or replaces those samples.
func storeBestEfforts(ctx context.Context, queries *sqlcgen.Queries, targetID string, id int64) error {
	samples, err := queries.ListActivityEffortSamples(ctx, sqlcgen.ListActivityEffortSamplesParams{
		TargetSlot: targetID, WorkoutID: id,
	})
	if err != nil {
		return fmt.Errorf("reading a ride's recorded samples: %w", err)
	}
	var heartRate, power sensorSeries
	for _, sample := range samples {
		at := time.Unix(sample.RecordedAtUnix, 0).UTC()
		heartRate.add(at, beating(sample.HeartRateBpm))
		power.add(at, sample.PowerWatts)
	}
	if err := queries.UpsertActivityBestEfforts(ctx, sqlcgen.UpsertActivityBestEffortsParams{
		TargetSlot:      targetID,
		WorkoutID:       id,
		EffortsVersion:  bestEffortsVersion,
		MaxHeartRateBpm: nullRiderValue(heartRate.best(rider.MaxHeartRateWindow)),
		// Unscaled: the heart rate over that window is itself the LTHR estimate,
		// not a figure some share is taken of.
		ThresholdHeartRateBpm: nullRiderValue(heartRate.best(rider.ThresholdHeartRateWindow)),
		ThresholdPowerWatts:   nullRiderValue(power.threshold()),
	}); err != nil {
		return fmt.Errorf("storing a ride's best efforts: %w", err)
	}

	return nil
}

// foldBestEfforts takes the best of each figure across the rides, and dates the
// FTP to the ride it came from.
func foldBestEfforts(rides []sqlcgen.ListActivityBestEffortsRow) rider.Suggestions {
	suggestions := rider.Suggestions{}
	for _, ride := range rides {
		suggestions.MaxHeartRateBPM = higher(suggestions.MaxHeartRateBPM, riderValue(ride.MaxHeartRateBpm))
		suggestions.ThresholdHeartRateBPM = higher(suggestions.ThresholdHeartRateBPM, riderValue(ride.ThresholdHeartRateBpm))
		best := higher(suggestions.FunctionalThresholdPowerWatts, riderValue(ride.ThresholdPowerWatts))
		if best != suggestions.FunctionalThresholdPowerWatts {
			suggestions.FunctionalThresholdPowerWatts = best
			suggestions.FunctionalThresholdPowerFrom = time.Unix(ride.StartedAtUnix, 0).UTC()
		}
	}

	return suggestions
}

// higher is the greater of two figures, the one already held on a tie.
func higher(held, candidate rider.Value) rider.Value {
	if candidate.Set && (!held.Set || candidate.Number > held.Number) {
		return candidate
	}

	return held
}

// beating drops a heart rate that is not one. An unpaired strap writes nought,
// and a nought averaged into a window reads as rest the rider never took --
// the same rule ActivityRideSamples applies on the derivation path. Power keeps
// its own nought, which is a rider coasting.
func beating(value sql.NullFloat64) sql.NullFloat64 {
	if value.Valid && value.Float64 <= 0 {
		return sql.NullFloat64{}
	}

	return value
}

// sensorSeries is one ride's samples from one sensor. A record without that
// sensor is left out rather than read as a zero, which would read as rest the
// rider never took.
type sensorSeries struct {
	times  []time.Time
	values []float64
}

func (s *sensorSeries) add(at time.Time, value sql.NullFloat64) {
	if !value.Valid {
		return
	}
	s.times = append(s.times, at)
	s.values = append(s.values, value.Float64)
}

// best is the highest mean the series held over a window, unset when it never
// covered one.
func (s *sensorSeries) best(window time.Duration) rider.Value {
	mean, ok := rider.BestAverage(s.times, s.values, window)
	if !ok {
		return rider.Value{}
	}

	return rider.Set(mean)
}

// threshold is the better of this power series' two FTP estimates. Both are
// floors on the same number, true only of a rider who actually rode that
// protocol, so the higher stands whichever test they ran.
func (s *sensorSeries) threshold() rider.Value {
	twenty := s.best(rider.ThresholdPowerWindow)
	if twenty.Set {
		twenty = rider.Set(rider.ThresholdPower(twenty.Number))
	}
	watts, ok := rider.RampThresholdPower(s.times, s.values)
	if !ok {
		return twenty
	}

	return higher(twenty, rider.Set(watts))
}
