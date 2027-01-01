package activity

import (
	"math"
	"slices"
	"time"
)

const (
	// shortDropSpan is the longest from the last good sample to the next one.
	// Ten lost seconds lie between two readings eleven seconds apart.
	shortDropSpan = 11 * time.Second
	// longDropSpan is the same for a long drop, of up to thirty lost seconds.
	longDropSpan = 31 * time.Second
	// readingBackShare is the share of the reading before a drop from which the
	// sensor counts as back.
	readingBackShare = 0.75
	// lostPowerShare is how low a drop must take the power. MyWhoosh averages a
	// lost reading with good ones, so many of its drops stop at a third.
	lostPowerShare = 0.5
	// longDropReturn is how far from the power before it a long drop may end. A
	// rider's own rest rarely ends on the same power.
	longDropReturn = 0.1
	// longDropLost is the share of a long drop's samples that must be as low as a
	// short drop goes, so that one lost second blanks no good readings.
	longDropLost = 0.5
	// riddenOnShare is the share the other sensor must keep throughout, which a
	// rider who eases off or stops does not.
	riddenOnShare = 0.5
	// sagBackShare is the share of the cadence before it that a dip beside a
	// power drop stays below.
	sagBackShare = 0.9
	// sagReach is how many samples from a power drop such a dip may start.
	sagReach = 3
)

// Drop is a stretch of samples a sensor dropped out over, by index, both ends
// included. A good reading stands either side of it.
type Drop struct {
	From, To int
}

// SensorDrops finds where an indoor ride's power or cadence dropped out while the
// rider pedalled on. A chart can join the short ones; a long one is too long to
// guess at, and only power has any. Other series have neither.
func SensorDrops(rows []SampleRow, name SeriesName) (short, long []Drop) {
	power, _ := Series(rows, SeriesPower)
	cadence, _ := Series(rows, SeriesCadence)
	switch name {
	case SeriesPower:
		return powerDrops(rows, power, cadence)
	case SeriesCadence:
		return cadenceDrops(rows, power, cadence), nil
	case SeriesHeartRate, SeriesTemperature, SeriesSpeed, SeriesTargetPower, SeriesAheadOfPrediction:
	}

	return nil, nil
}

func powerDrops(rows []SampleRow, power, cadence []Reading) (short, long []Drop) {
	shortRule := dropRule{
		rows: rows, dropping: power, ridden: cadence,
		span: shortDropSpan, backShare: readingBackShare, lostShare: lostPowerShare,
	}
	longRule := shortRule
	longRule.span, longRule.returnsWithin = longDropSpan, longDropReturn
	longRule.lostFor, longRule.reachesNought = longDropLost, true
	for index := 1; index < len(rows); index++ {
		if next, dropped := shortRule.from(index); dropped {
			short = append(short, Drop{From: index, To: next - 1})
			index = next
		} else if next, dropped := longRule.from(index); dropped {
			long = append(long, Drop{From: index, To: next - 1})
			index = next
		}
	}

	return short, long
}

// cadenceDrops are the cadence's own drops to nought, and its dips beside a power
// drop: the two sensors share the connection, and the cadence loses less by it.
func cadenceDrops(rows []SampleRow, power, cadence []Reading) []Drop {
	short, long := powerDrops(rows, power, cadence)
	beside := make([]bool, len(rows))
	// ridden is the power with its drops filled in: a dip inside one is no stop,
	// and any other low power beside it is.
	ridden := slices.Clone(power)
	for _, drop := range slices.Concat(short, long) {
		for index := drop.From; index <= drop.To; index++ {
			ridden[index] = power[drop.From-1]
		}
		for index := max(drop.From-sagReach, 0); index <= min(drop.To+sagReach, len(rows)-1); index++ {
			beside[index] = true
		}
	}
	toNought := dropRule{
		rows: rows, dropping: cadence, ridden: power, span: shortDropSpan, backShare: readingBackShare,
	}
	sag := dropRule{
		rows: rows, dropping: cadence, ridden: ridden,
		span: shortDropSpan, backShare: sagBackShare, lostShare: sagBackShare,
	}
	var drops []Drop
	for index := 1; index < len(rows); index++ {
		next, dropped := toNought.from(index)
		if !dropped && beside[index] {
			next, dropped = sag.from(index)
		}
		if dropped {
			drops = append(drops, Drop{From: index, To: next - 1})
			index = next
		}
	}

	return drops
}

// dropRule is what makes a stretch of one sensor's readings a drop.
type dropRule struct {
	rows     []SampleRow
	dropping []Reading
	// ridden is the other sensor, as the sign that the rider pedalled on.
	ridden               []Reading
	span                 time.Duration
	backShare, lostShare float64
	// returnsWithin is how near the reading before the drop the one after it must
	// be, as a share of it. Zero asks nothing.
	returnsWithin float64
	// lostFor is the share of the drop's samples that must be down at lostShare.
	// Zero asks for one sample.
	lostFor       float64
	reachesNought bool
}

// from reads on from a sample until the sensor is back, and answers where that
// is. dropped is false where no drop starts there.
func (r *dropRule) from(start int) (next int, dropped bool) {
	before := r.dropping[start-1]
	if !before.Positive() || !r.ridden[start-1].Positive() {
		return start, false
	}
	lost, nought := 0, false
	for next = start; next < len(r.rows); next++ {
		reading := r.dropping[next]
		if !reading.Known || r.rows[next].Time.Sub(r.rows[start-1].Time) > r.span {
			return next, false
		}
		if reading.Value >= r.backShare*before.Value {
			alike := r.returnsWithin == 0 || math.Abs(reading.Value-before.Value) <= r.returnsWithin*before.Value
			enough := lost > 0 && float64(lost) >= r.lostFor*float64(next-start)

			return next, alike && enough && (nought || !r.reachesNought)
		}
		if ridden := r.ridden[next]; !ridden.Known || ridden.Value < riddenOnShare*r.ridden[start-1].Value {
			return next, false
		}
		if reading.Value <= r.lostShare*before.Value {
			lost++
		}
		nought = nought || reading.Value == 0
	}

	return next, false
}
