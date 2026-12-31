package photon_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nobbs/domestique/internal/photon"
)

// keptNames is a store that outlives the clients reading it.
type keptNames struct {
	err  error
	held map[string]string
}

func (n *keptNames) PlaceName(_ context.Context, coordinate string) (name string, found bool, err error) {
	name, found = n.held[coordinate]

	return name, found, n.err
}

func (n *keptNames) StorePlaceName(_ context.Context, coordinate, name string) error {
	if n.err == nil {
		n.held[coordinate] = name
	}

	return n.err
}

func keeping(t *testing.T, names photon.Names, replies ...reply) (*photon.Client, *geocoder) {
	t.Helper()
	upstream := &geocoder{replies: replies}
	client, err := photon.New(&photon.Options{BaseURL: "https://photon.test", Names: names, Transport: upstream})
	require.NoError(t, err)

	return client, upstream
}

func TestReverseKeepsANameAcrossClients(t *testing.T) {
	t.Parallel()
	names := &keptNames{held: map[string]string{"30.0000,-40.0000": ""}}
	first, _ := keeping(t, names, named())
	_, err := first.Reverse(t.Context(), 48.99881, 8.47612)
	require.NoError(t, err)

	second, upstream := keeping(t, names, refused())
	name, err := second.Reverse(t.Context(), 48.99883, 8.47614)
	require.NoError(t, err)
	assert.Equal(t, "Turmberg", name)
	name, err = second.Reverse(t.Context(), 30, -40)
	require.NoError(t, err)
	assert.Empty(t, name, "open country is a kept answer too")
	assert.Zero(t, upstream.calls.Load())
}

func TestReverseKeepsNoFailure(t *testing.T) {
	t.Parallel()
	names := &keptNames{held: map[string]string{}}
	client, _ := keeping(t, names, refused())

	_, err := client.Reverse(t.Context(), 49, 8)

	require.Error(t, err)
	assert.Empty(t, names.held)
}

func TestReverseAnswersWithoutAStoreThatFails(t *testing.T) {
	t.Parallel()
	client, upstream := keeping(t, &keptNames{err: errors.New("disk")}, named())

	for range 2 {
		name, err := client.Reverse(t.Context(), 49, 8)
		require.NoError(t, err)
		assert.Equal(t, "Turmberg", name)
	}

	assert.Equal(t, int64(1), upstream.calls.Load(), "still held by the client itself")
}
