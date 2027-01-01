package activity

import (
	"encoding/binary"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// myWhooshGPX is an invented track, laid out as MyWhoosh writes one.
func myWhooshGPX(points ...string) []byte {
	return []byte("\xef\xbb\xbf" + `<?xml version="1.0" encoding="UTF-8"?>
<gpx version="1.1" creator="MyWhoosh" xmlns="http://www.topografix.com/GPX/1/1"
  xmlns:gpxtpx="http://www.garmin.com/xmlschemas/TrackPointExtension/v1">
  <name>Somewhere</name><DistanceCovered>0.1</DistanceCovered>
  <trk><type>VirtualRide</type><trkseg>` + strings.Join(points, "") + `</trkseg></trk></gpx>`)
}

func gpxTrackPoint(longitude, clock, extensions string) string {
	return `<trkpt lat="0" lon="` + longitude + `"><ele>12.5</ele><time>2026-03-01T10:00:` + clock +
		`Z</time><extensions>` + extensions + `</extensions></trkpt>`
}

func TestDecodeRecordingReadsAMyWhooshGPX(t *testing.T) {
	t.Parallel()
	decoded, err := DecodeRecording(myWhooshGPX(
		gpxTrackPoint("0", "00", `<power>180.0</power><gpxtpx:TrackPointExtension><gpxtpx:atemp>22.0</gpxtpx:atemp>`+
			`<gpxtpx:hr>140</gpxtpx:hr><gpxtpx:cad>88</gpxtpx:cad></gpxtpx:TrackPointExtension>`),
		gpxTrackPoint("0.0001", "01", ""),
		gpxTrackPoint("0.0002", "02", `<power>0</power>`),
	))
	require.NoError(t, err)
	require.Len(t, decoded.Records, 3)

	first := decoded.Records[0]
	assert.Equal(t, time.Date(2026, time.March, 1, 10, 0, 0, 0, time.UTC), first.Time)
	assert.Equal(t, []any{180.0, 140.0, 88.0, 12.5},
		[]any{first.PowerWatts, first.HeartRateBPM, first.CadenceRPM, first.AltitudeMetres})
	assert.True(t, first.HasPower && first.HasHeartRate && first.HasCadence && first.HasAltitude && first.HasPosition)
	assert.False(t, first.HasTemperatureCelsius, "the platform's own constant is no measurement")

	second := decoded.Records[1]
	assert.False(t, second.HasPower || second.HasHeartRate || second.HasCadence, "a missing reading became one")

	third := decoded.Records[2]
	assert.True(t, third.HasPower, "a reading of nought is a reading")
	assert.True(t, third.HasDistance)
	assert.InDelta(t, 22.24, third.DistanceMetres, 0.05, "the distance along the positions")
}

func TestDecodeRecordingLeavesOutWhatIsNoReading(t *testing.T) {
	t.Parallel()
	decoded, err := DecodeRecording(myWhooshGPX(
		gpxTrackPoint("0", "00", ""),
		gpxTrackPoint("190", "01", `<power>-5</power>`),
		gpxTrackPoint("0.0001", "02", `<power>NaN</power>`),
		gpxTrackPoint("0.0001", "03", `<power>150</power>`),
	))
	require.NoError(t, err)
	require.Len(t, decoded.Records, 4)
	assert.False(t, decoded.Records[1].HasPosition || decoded.Records[1].HasDistance)
	assert.False(t, decoded.Records[1].HasPower || decoded.Records[2].HasPower)
	assert.InDelta(t, 11.12, decoded.Records[2].DistanceMetres, 0.05, "measured over the point without a position")
}

func TestDecodeRecordingRefusesWhatItCannotRead(t *testing.T) {
	t.Parallel()
	for name, raw := range map[string][]byte{
		"another document": []byte(`<html><body>Sign in</body></html>`),
		"cut short":        myWhooshGPX(gpxTrackPoint("0", "00", ""))[:300],
		"no time":          myWhooshGPX(`<trkpt lat="0" lon="0"/>`),
		"neither format":   []byte("nothing of the kind"),
	} {
		_, err := DecodeRecording(raw)
		assert.Error(t, err, name)
	}
}

// A figure no FIT file could hold would reach the rider's own figures, where a
// large enough one becomes infinite.
func TestDecodeRecordingLeavesOutWhatNoSensorMeasures(t *testing.T) {
	t.Parallel()
	point := func(clock, power, heartRate, cadence, altitude string) string {
		return `<trkpt lat="0" lon="0"><ele>` + altitude + `</ele><time>2026-03-01T10:00:` + clock +
			`Z</time><extensions><power>` + power + `</power><gpxtpx:TrackPointExtension><gpxtpx:hr>` + heartRate +
			`</gpxtpx:hr><gpxtpx:cad>` + cadence + `</gpxtpx:cad></gpxtpx:TrackPointExtension></extensions></trkpt>`
	}
	decoded, err := DecodeRecording(myWhooshGPX(
		point("00", "65534", "254", "254", "12606.8"),
		point("01", "65535", "255", "255", "12607"),
		point("02", "1e308", "1e308", "1e308", "1e308"),
		point("03", "0", "0", "0", "-1e308"),
	))
	require.NoError(t, err)
	require.Len(t, decoded.Records, 4)

	highest := decoded.Records[0]
	assert.True(t, highest.HasPower && highest.HasHeartRate && highest.HasCadence && highest.HasAltitude)
	for _, record := range decoded.Records[1:3] {
		assert.False(t, record.HasPower, "power")
		assert.False(t, record.HasHeartRate, "heart rate")
		assert.False(t, record.HasCadence, "cadence")
		assert.False(t, record.HasAltitude, "altitude")
	}
	assert.False(t, decoded.Records[3].HasAltitude, "altitude below the lowest")
}

// The header's first bytes are its size, protocol version and profile version,
// which here spell a form feed, a space and a "<".
func TestDecodeRecordingReadsAFITThatStartsLikeXML(t *testing.T) {
	t.Parallel()
	encoded := testFIT(t)
	require.Equal(t, byte(14), encoded[0], "the header this test shortens")
	raw := append([]byte{12, 0x20, 0x3c, 0x08}, encoded[4:12]...)
	raw = append(raw, encoded[14:len(encoded)-2]...)
	raw = binary.LittleEndian.AppendUint16(raw, fitChecksum(raw))

	want, err := DecodeFIT(raw)
	require.NoError(t, err, "a valid file to begin with")
	decoded, err := DecodeRecording(raw)
	require.NoError(t, err)
	assert.Equal(t, want, decoded)
}

// fitChecksum is the CRC-16 a FIT file ends with.
func fitChecksum(raw []byte) uint16 {
	var sum uint16
	for _, octet := range raw {
		sum ^= uint16(octet)
		for range 8 {
			if sum&1 == 1 {
				sum = sum>>1 ^ 0xa001
			} else {
				sum >>= 1
			}
		}
	}

	return sum
}

func TestDecodeRecordingStillReadsAFIT(t *testing.T) {
	t.Parallel()
	decoded, err := DecodeRecording(testFIT(t))
	require.NoError(t, err)
	assert.NotEmpty(t, decoded.Records)
}
