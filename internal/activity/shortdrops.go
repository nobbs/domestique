package activity

import "time"

const (
	// shortDropSpan is the longest from the last good sample to the next one.
	// Ten lost seconds lie between two readings eleven seconds apart.
	shortDropSpan = 11 * time.Second
	// readingBackShare is the share of the reading before a drop from which the
	// sensor counts as back.
	readingBackShare = 0.75
	// lostPowerShare is how low a drop must take the power. MyWhoosh averages a
	// lost reading with good ones, so many of its drops stop at a third.
	lostPowerShare = 0.5
	// lostCadenceShare is how low a drop must take the cadence: to nought.
	lostCadenceShare = 0
	// riddenOnShare is the share the other sensor must keep throughout, which a
	// rider who eases off or stops does not.
	riddenOnShare = 0.5
)

// ShortDrop is a stretch of samples a sensor dropped out over, by index, both
// ends included. A good reading stands either side of it.
type ShortDrop struct {
	From, To int
}

// ShortDrops finds where an indoor ride's power or cadence dropped out for a
// moment while the other shows the rider pedalling on. Other series have none.
func ShortDrops(rows []SampleRow, name SeriesName) []ShortDrop {
	power, _ := Series(rows, SeriesPower)
	cadence, _ := Series(rows, SeriesCadence)
	search := dropSearch{rows: rows}
	switch name {
	case SeriesPower:
		search.dropping, search.ridden, search.lostShare = power, cadence, lostPowerShare
	case SeriesCadence:
		search.dropping, search.ridden, search.lostShare = cadence, power, lostCadenceShare
	case SeriesHeartRate, SeriesTemperature, SeriesSpeed, SeriesTargetPower, SeriesAheadOfPrediction:
		return nil
	}

	var drops []ShortDrop
	for index := 1; index < len(rows); index++ {
		if next, dropped := search.from(index); dropped {
			drops = append(drops, ShortDrop{From: index, To: next - 1})
			index = next
		}
	}

	return drops
}

// dropSearch looks for drops in one sensor's readings, with the other sensor's
// as the sign that the rider pedalled on.
type dropSearch struct {
	rows             []SampleRow
	dropping, ridden []Reading
	lostShare        float64
}

// from reads on from a sample until the sensor is back, and answers where that
// is. dropped is false where no short drop starts there.
func (s *dropSearch) from(start int) (next int, dropped bool) {
	before, ridden := s.dropping[start-1], s.ridden[start-1]
	if !before.Positive() || !ridden.Positive() {
		return start, false
	}
	lost := false
	for next = start; next < len(s.rows); next++ {
		reading := s.dropping[next]
		if !reading.Known || s.rows[next].Time.Sub(s.rows[start-1].Time) > shortDropSpan {
			return next, false
		}
		if reading.Value >= readingBackShare*before.Value {
			return next, lost
		}
		if !s.ridden[next].Known || s.ridden[next].Value < riddenOnShare*ridden.Value {
			return next, false
		}
		lost = lost || reading.Value <= s.lostShare*before.Value
	}

	return next, false
}
