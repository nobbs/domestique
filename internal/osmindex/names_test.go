package osmindex

import (
	"database/sql"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nobbs/domestique/internal/route"
)

func TestWayNamePrefersTheNameAndFallsBackToARoadsNumber(t *testing.T) {
	tests := map[string]struct {
		tags map[string]string
		want string
	}{
		"a name":            {map[string]string{"highway": "primary", "name": "Kaiserstraße", "ref": "B 3"}, "Kaiserstraße"},
		"a numbered road":   {map[string]string{"highway": "secondary", "ref": "L 605;K 9657"}, "L 605"},
		"a slip road":       {map[string]string{"highway": "primary_link", "ref": "B 36"}, "B 36"},
		"a track's own ref": {map[string]string{"highway": "track", "ref": "12"}, ""},
		"a blank name":      {map[string]string{"highway": "track", "name": "  "}, ""},
		"a list of names":   {map[string]string{"highway": "path", "name": "Rheinweg; Uferweg"}, "Rheinweg"},
		"neither":           {map[string]string{"highway": "residential"}, ""},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, test.want, wayName(test.tags))
		})
	}
}

// Two regions that share a border way and a street name, built into one file.
func buildNamedIndex(t *testing.T) *Index {
	t.Helper()
	nodes := []testNode{
		{id: 1, latitude: 49.9010, longitude: 8.3010},
		{id: 2, latitude: 49.9020, longitude: 8.3020},
	}
	road := func(id int64, tags map[string]string) testWay {
		tags["highway"] = "secondary"

		return testWay{id: id, refs: []int64{1, 2}, tags: tags}
	}
	first := buildPBF(nodes, []testWay{
		road(10, map[string]string{"name": "Hauptstraße"}),
		road(11, map[string]string{"ref": "L 605"}),
		road(12, map[string]string{}),
	})
	second := buildPBF(nodes, []testWay{
		road(20, map[string]string{"name": "Bahnhofstraße"}),
		road(10, map[string]string{"name": "Hauptstraße"}),
		road(21, map[string]string{"name": "Hauptstraße"}),
	})
	server := extractServer(t, map[string]string{
		"/europe/one-latest.osm.pbf":     string(first),
		"/europe/one-latest.osm.pbf.md5": digestOf(first) + "  one\n",
		"/europe/two-latest.osm.pbf":     string(second),
		"/europe/two-latest.osm.pbf.md5": digestOf(second) + "  two\n",
	})
	result, err := Build(t.Context(), Options{
		Client: server.Client(), Directory: t.TempDir(), BaseURL: server.URL, Regions: []string{"europe/one", "europe/two"},
	}, "")
	require.NoError(t, err, "Build()")
	index, err := Open(t.Context(), result.Path)
	require.NoError(t, err, "Open()")

	return index
}

func TestIndexNamesTheWaysOfEveryRegion(t *testing.T) {
	current := NewCurrent()
	none, err := current.Names(t.Context(), []int64{10})
	require.NoError(t, err, "Names() without an index")
	assert.Empty(t, none, "names without an index")

	index := buildNamedIndex(t)
	current.Swap(index)
	t.Cleanup(func() { assert.NoError(t, current.Close(), "Close()") })

	names, err := current.Names(t.Context(), []int64{10, 10, 11, 12, 20, 21, 99})

	require.NoError(t, err, "Names()")
	assert.Equal(t, map[int64]string{
		10: "Hauptstraße", 11: "L 605", 20: "Bahnhofstraße", 21: "Hauptstraße",
	}, names)
	assert.False(t, index.Outdated(), "a fresh index")
}

// An index from before names were kept still says what the ground is, and says
// that it is due a rebuild.
func TestAnIndexFromAnOlderBuilderServesWaysWithoutNames(t *testing.T) {
	path := writeTestIndex(t, t.TempDir(), "aaaaaaaaaaaa")
	database, err := sql.Open(driverName, path)
	require.NoError(t, err)
	for _, statement := range []string{
		`DROP TABLE way_name`, `DROP TABLE name`, `UPDATE meta SET value = '1' WHERE key = 'builder_version'`,
	} {
		_, err = database.ExecContext(t.Context(), statement)
		require.NoError(t, err, statement)
	}
	require.NoError(t, database.Close())

	index, err := Open(t.Context(), path)
	require.NoError(t, err, "Open()")
	t.Cleanup(func() { assert.NoError(t, index.Close(), "Close()") })

	assert.True(t, index.Outdated(), "Outdated()")
	ways, err := index.Ways(t.Context(), []route.Point{{Longitude: 8.3015, Latitude: 49.9015}})
	require.NoError(t, err, "Ways()")
	assert.Len(t, ways, 1, "ways")
	names, err := index.Names(t.Context(), []int64{42})
	require.NoError(t, err, "Names()")
	assert.Empty(t, names, "names")
}

// A name that cannot be stored fails the build rather than leaving an index
// that names some streets and not others.
func TestWriteNamesReportsAnIndexItCannotWrite(t *testing.T) {
	names, ways := []string{"", "Hauptstraße"}, []wayRecord{{id: 10, name: 1}}
	for name, statement := range map[string]string{
		"no name table":       `DROP TABLE name`,
		"no way table":        `DROP TABLE way_name`,
		"a name already held": `INSERT INTO name (id, text) VALUES (1, 'Bahnhofstraße')`,
	} {
		t.Run(name, func(t *testing.T) {
			writer, err := newCellWriter(t.Context(), IndexPath(t.TempDir(), "aaaaaaaaaaaa"))
			require.NoError(t, err, "newCellWriter()")
			_, err = writer.database.ExecContext(t.Context(), statement)
			require.NoError(t, err, statement)

			require.Error(t, writer.writeNames(t.Context(), ways, names), "writeNames()")

			writer.close()
			assert.Error(t, writer.writeNames(t.Context(), ways, names), "writeNames() once closed")
		})
	}
}

func TestIndexReportsNamesItCannotRead(t *testing.T) {
	path := writeTestIndex(t, t.TempDir(), "aaaaaaaaaaaa")
	index, err := Open(t.Context(), path)
	require.NoError(t, err, "Open()")
	require.NoError(t, index.Close(), "Close()")
	_, err = index.Names(t.Context(), []int64{42})
	require.Error(t, err, "Names() once closed")

	database, err := sql.Open(driverName, path)
	require.NoError(t, err)
	_, err = database.ExecContext(t.Context(), `DROP TABLE way_name`)
	require.NoError(t, err)
	require.NoError(t, database.Close())
	_, err = Open(t.Context(), path)
	assert.Error(t, err, "an index of this version without its names")
}
