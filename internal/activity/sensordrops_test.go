package activity

import (
	"slices"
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
		want           []Drop
	}{
		"to nought":                      {between(180, 0, 0), held(85, 4), []Drop{{1, 2}}},
		"to a third, as an average does": {between(180, 120, 60, 120), held(85, 5), []Drop{{1, 3}}},
		"ten seconds":                    {between(180, held(0, 10)...), held(85, 12), []Drop{{1, 10}}},
		"two in a row": {
			[]float64{180, 0, 180, 0, 180}, held(85, 5), []Drop{{1, 1}, {3, 3}},
		},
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

			short, long := SensorDrops(dropRows(test.power, test.cadence), SeriesPower)
			assert.Equal(t, test.want, short)
			assert.Empty(t, long)
		})
	}
}

func TestLongDropsInPower(t *testing.T) {
	t.Parallel()

	for name, test := range map[string]struct {
		power, cadence []float64
		want           []Drop
	}{
		"eleven seconds":        {between(180, held(0, 11)...), held(85, 13), []Drop{{1, 11}}},
		"thirty seconds":        {between(180, held(0, 30)...), held(85, 32), []Drop{{1, 30}}},
		"nought for a moment":   {between(180, append(held(60, 11), 0)...), held(85, 14), []Drop{{1, 12}}},
		"thirty-one seconds":    {between(180, held(0, 31)...), held(85, 33), nil},
		"a rest above nought":   {between(180, held(60, 20)...), held(85, 22), nil},
		"back at another power": {append(append([]float64{180}, held(0, 20)...), 150), held(85, 22), nil},
		"stopped pedalling":     {between(180, held(0, 20)...), between(85, held(0, 20)...), nil},
		"lost for half of it":   {between(180, append(held(120, 10), held(0, 10)...)...), held(85, 22), []Drop{{1, 20}}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			short, long := SensorDrops(dropRows(test.power, test.cadence), SeriesPower)
			assert.Empty(t, short)
			assert.Equal(t, test.want, long)
		})
	}
}

// One lost second among lower but real readings is a short drop, and the readings
// around it stay.
func TestLongDropsKeepTheReadingsAroundALostSecond(t *testing.T) {
	t.Parallel()

	power := between(200, slices.Concat(held(140, 10), held(0, 1), held(140, 10))...)
	short, long := SensorDrops(dropRows(power, held(85, 23)), SeriesPower)
	assert.Equal(t, []Drop{{11, 11}}, short)
	assert.Empty(t, long)
}

// A lost connection costs the cadence less than the power, a few samples off.
func TestShortDropsInCadenceBesideAPowerDrop(t *testing.T) {
	t.Parallel()

	for name, test := range map[string]struct {
		power, cadence []float64
		want           []Drop
	}{
		"during it": {between(180, 0, 60, 120), between(85, 85, 60, 60), []Drop{{2, 3}}},
		"three samples after it": {
			[]float64{180, 0, 180, 180, 180, 180}, []float64{85, 85, 85, 85, 60, 85}, []Drop{{4, 4}},
		},
		"four samples after it": {
			[]float64{180, 0, 180, 180, 180, 180, 180}, []float64{85, 85, 85, 85, 85, 60, 85}, nil,
		},
		"three samples before it": {
			[]float64{180, 180, 180, 180, 0, 180}, []float64{85, 60, 85, 85, 85, 85}, []Drop{{1, 1}},
		},
		"beside a long one": {
			between(180, held(0, 20)...), append(held(85, 19), 60, 60, 85), []Drop{{19, 20}},
		},
		"a stop after it": {
			[]float64{180, 0, 180, 180, 0, 0, 0, 0, 0, 180, 180},
			[]float64{85, 85, 85, 85, 0, 0, 0, 0, 0, 85, 85}, nil,
		},
		"easing off after it": {
			[]float64{180, 0, 180, 180, 60, 60, 60, 60, 60, 180, 180},
			[]float64{85, 85, 85, 85, 30, 30, 30, 30, 30, 85, 85}, nil,
		},
		"slowing down to another power after it": {
			[]float64{180, 0, 180, 180, 60, 60, 120, 120}, []float64{85, 85, 85, 85, 60, 60, 85, 85}, nil,
		},
		"an unsteady cadence": {between(180, 0, 0), between(85, 80, 80), nil},
		"for too long": {
			append([]float64{180, 0}, held(180, 13)...), append(append([]float64{85, 85}, held(60, 11)...), 85, 85), nil,
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			short, long := SensorDrops(dropRows(test.power, test.cadence), SeriesCadence)
			assert.Equal(t, test.want, short)
			assert.Empty(t, long)
		})
	}
}

func TestShortDropsInCadence(t *testing.T) {
	t.Parallel()

	for name, test := range map[string]struct {
		power, cadence []float64
		want           []Drop
	}{
		"to nought":               {held(180, 4), between(85, 0, 0), []Drop{{1, 2}}},
		"slower, never to nought": {held(180, 4), between(85, 30, 30), nil},
		"power gone too":          {between(180, 0, 0), between(85, 0, 0), nil},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			short, long := SensorDrops(dropRows(test.power, test.cadence), SeriesCadence)
			assert.Equal(t, test.want, short)
			assert.Empty(t, long)
		})
	}
}

// A pause in the recording counts towards how long the sensor was gone.
func TestSensorDropsCountsTheClockRatherThanTheSamples(t *testing.T) {
	t.Parallel()

	rows := dropRows(between(180, 0), held(85, 3))
	rows[2].Time = rows[2].Time.Add(time.Minute)

	short, long := SensorDrops(rows, SeriesPower)
	assert.Empty(t, short)
	assert.Empty(t, long)
}

func TestSensorDropsLeavesOtherSeriesAlone(t *testing.T) {
	t.Parallel()

	rows := dropRows(between(180, 0), held(85, 3))
	for index := range rows {
		rows[index].HeartRateBPM = rows[index].PowerWatts
	}

	short, long := SensorDrops(rows, SeriesHeartRate)
	assert.Empty(t, short)
	assert.Empty(t, long)
}
