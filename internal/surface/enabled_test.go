package surface

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nobbs/domestique/internal/region"
	"github.com/nobbs/domestique/internal/route"
)

// everywhere is the area of a deployment that limits nothing.
func everywhere() *region.Area { return nil }

// hesse holds none of the stages testStages builds, which lie off Africa.
func hesse(t *testing.T) func() *region.Area {
	t.Helper()
	borders, err := region.Load()
	require.NoError(t, err)
	area, unknown := borders.Area([]string{"europe/germany/hessen"})
	require.Empty(t, unknown)

	return func() *region.Area { return area }
}

func TestAnnotateKeepsWhatIsKnownOfAStageOutside(t *testing.T) {
	source := &fakeSource{generation: "def456"}
	cache := newFakeCache()
	cache.hashes[testKey(1)], cache.generations[testKey(1)] = "hash-1", "abc123"
	cache.hashes[testKey(2)], cache.generations[testKey(2)] = "an older line", "abc123"

	classified, failed, err := NewAnnotator(source, cache, hesse(t)).Annotate(t.Context(), testStages(t, 1, 2, 3))

	require.NoError(t, err)
	assert.Zero(t, failed)
	assert.Equal(t, 2, classified)
	assert.False(t, source.asked[1], "measured a known line outside again")
	assert.Equal(t, "abc123", cache.generations[testKey(1)])
	assert.True(t, source.asked[2], "kept ranges of a line that has been replaced")
	assert.True(t, source.asked[3], "a stage never classified was skipped")
	assert.Equal(t, []route.Key{testKey(2), testKey(3)}, storedKeys(cache))
}

// The first stage was read from a map that is replaced under it: what the new
// map does not cover keeps its reading, and the rest is read from the new one.
func TestAnnotateStartsAStageOverWhenTheMapIsReplaced(t *testing.T) {
	source := &fakeSource{generation: "abc123"}
	cache := newFakeCache()
	cache.hashes[testKey(1)], cache.generations[testKey(1)] = "hash-1", "older"
	covered := everywhere
	source.whileAsked = func() {
		if source.generation == "abc123" {
			source.generation, covered = "def456", hesse(t)
		}
	}

	classified, failed, err := NewAnnotator(source, cache, func() *region.Area { return covered() }).
		Annotate(t.Context(), testStages(t, 1, 2))

	require.NoError(t, err)
	assert.Zero(t, failed)
	assert.Equal(t, 1, classified)
	assert.Equal(t, "older", cache.generations[testKey(1)], "overwritten from a map that does not cover it")
	assert.Equal(t, "def456", cache.generations[testKey(2)])
}

func TestAnnotateStopsWhenTheCacheCannotBeRead(t *testing.T) {
	source := &fakeSource{generation: "abc123"}
	cache := newFakeCache()
	cache.hashErr = errors.New("disk")

	_, _, err := NewAnnotator(source, cache, everywhere).Annotate(t.Context(), testStages(t, 1))

	require.ErrorIs(t, err, cache.hashErr)
	assert.Empty(t, source.asked)
}

func storedKeys(cache *fakeCache) []route.Key {
	var keys []route.Key
	for _, key := range []route.Key{testKey(1), testKey(2), testKey(3)} {
		if _, stored := cache.stored[key]; stored {
			keys = append(keys, key)
		}
	}

	return keys
}
