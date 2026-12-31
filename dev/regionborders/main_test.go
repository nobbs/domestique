package main

import (
	"bytes"
	"compress/gzip"
	"io"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSlugOfReadsBothPublishedLayouts(t *testing.T) {
	t.Parallel()
	for extract, want := range map[string]string{
		host + "europe/germany/hessen-latest.osm.pbf":        "europe/germany/hessen",
		host + "europe/germany/hessen/hessen-latest.osm.pbf": "europe/germany/hessen",
		host + "europe-latest.osm.pbf":                       "europe",
		host + "europe/europe-latest.osm.pbf":                "europe",
	} {
		slug, ok := slugOf(extract)
		assert.True(t, ok, extract)
		assert.Equal(t, want, slug)
	}
	for _, extract := range []string{"", "https://example.test/europe-latest.osm.pbf", host + "europe.poly"} {
		_, ok := slugOf(extract)
		assert.False(t, ok, extract)
	}
}

func TestConvertRoundsAndKeysBySlug(t *testing.T) {
	t.Parallel()
	source := `{"features":[{"properties":{"urls":{"pbf":"` + host + `europe/x/x-latest.osm.pbf"}},` +
		`"geometry":{"type":"MultiPolygon","coordinates":[[[[1.1234567,2],[3,2],[3,4],[1.1234567,2]]]]}}]}`
	var target bytes.Buffer
	count, err := convert(strings.NewReader(source), &target)
	require.NoError(t, err)
	assert.Equal(t, 1, count)

	reader, err := gzip.NewReader(&target)
	require.NoError(t, err)
	written, err := io.ReadAll(reader)
	require.NoError(t, err)
	assert.JSONEq(t, `{"europe/x":[[[[1.12346,2],[3,2],[3,4],[1.12346,2]]]]}`, string(written))
}

func TestConvertRefusesWhatItCannotRead(t *testing.T) {
	t.Parallel()
	for _, source := range []string{
		`not json`,
		`{"features":[{"properties":{"urls":{}}}]}`,
		`{"features":[{"properties":{"urls":{"pbf":"` + host + `x-latest.osm.pbf"}},"geometry":{"type":"Point"}}]}`,
	} {
		_, err := convert(strings.NewReader(source), io.Discard)
		require.Error(t, err)
	}
}
