package activity

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

// dropRows is a ride of one sample a second. A negative reading is a sample
// that recorded nothing.
func dropRows(power, cadence []float64) []SampleRow {
	start := time.Date(2026, time.December, 1, 18, 0, 0, 0, time.UTC)
	rows := make([]SampleRow, len(power))
	for index := range rows {
		rows[index] = SampleRow{
			Time:       start.Add(time.Duration(index) * time.Second),
			PowerWatts: Reading{Value: max(power[index], 0), Known: power[index] >= 0},
			CadenceRPM: Reading{Value: max(cadence[index], 0), Known: cadence[index] >= 0},
		}
	}

	return rows
}

// held is a run of the same reading.
func held(value float64, samples int) []float64 {
	run := make([]float64, samples)
	for index := range run {
		run[index] = value
	}

	return run
}

// between puts a run between two good readings.
func between(good float64, run ...float64) []float64 {
	return append(append([]float64{good}, run...), good)
}

func TestShortDropsInPower(t *testing.T) {
	t.Parallel()

	for name, test := range map[string]struct {
		power, cadence []float64
		want           []ShortDrop
	}{
		"to nought":                      {between(180, 0, 0), held(85, 4), []ShortDrop{{1, 2}}},
		"to a third, as an average does": {between(180, 120, 60, 120), held(85, 5), []ShortDrop{{1, 3}}},
		"ten seconds":                    {between(180, held(0, 10)...), held(85, 12), []ShortDrop{{1, 10}}},
		"two in a row": {
			[]float64{180, 0, 180, 0, 180}, held(85, 5), []ShortDrop{{1, 1}, {3, 3}},
		},
		"eleven seconds":              {between(180, held(0, 11)...), held(85, 13), nil},
		"eased, never below half":     {between(180, 120, 120), held(85, 4), nil},
		"stopped pedalling":           {between(180, 0, 0), between(85, 40, 0), nil},
		"no cadence during the drop":  {between(180, 0, 0), between(85, -1, -1), nil},
		"rolling without pedalling":   {between(180, 0, 0), held(0, 4), nil},
		"no cadence sensor":           {between(180, 0, 0), held(-1, 4), nil},
		"nothing recorded in the gap": {between(180, 0, -1), held(85, 4), nil},
		"never came back":             {[]float64{180, 0, 0}, held(85, 3), nil},
		"came back far lower":         {[]float64{180, 0, 0, 100}, held(85, 4), nil},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, test.want, ShortDrops(dropRows(test.power, test.cadence), SeriesPower))
		})
	}
}

func TestShortDropsInCadence(t *testing.T) {
	t.Parallel()

	for name, test := range map[string]struct {
		power, cadence []float64
		want           []ShortDrop
	}{
		"to nought":               {held(180, 4), between(85, 0, 0), []ShortDrop{{1, 2}}},
		"slower, never to nought": {held(180, 4), between(85, 30, 30), nil},
		"power gone too":          {between(180, 0, 0), between(85, 0, 0), nil},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, test.want, ShortDrops(dropRows(test.power, test.cadence), SeriesCadence))
		})
	}
}

// A pause in the recording counts towards how long the sensor was gone.
func TestShortDropsCountsTheClockRatherThanTheSamples(t *testing.T) {
	t.Parallel()

	rows := dropRows(between(180, 0), held(85, 3))
	rows[2].Time = rows[2].Time.Add(time.Minute)

	assert.Empty(t, ShortDrops(rows, SeriesPower))
}

func TestShortDropsLeavesOtherSeriesAlone(t *testing.T) {
	t.Parallel()

	rows := dropRows(between(180, 0), held(85, 3))
	for index := range rows {
		rows[index].HeartRateBPM = rows[index].PowerWatts
	}

	assert.Empty(t, ShortDrops(rows, SeriesHeartRate))
}
