package sync

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nobbs/domestique/internal/route"
)

// privateText stands in for what an upstream error's own text may carry.
const privateText = "Evening loop past home"

type reasonedError struct{ reason string }

func (e reasonedError) Error() string         { return privateText }
func (e reasonedError) FailureReason() string { return e.reason }

// These tests capture the default logger, so none may run in parallel.
func TestServiceLogsOneLineWithTheCauseOfAFailedSourceRead(t *testing.T) {
	for name, test := range map[string]struct {
		source  *fakeSource
		prepare func(*fakeState)
		want    string
	}{
		"named by the adapter": {
			source: &fakeSource{err: fmt.Errorf("listing: %w", reasonedError{reason: "http_503"})},
			want:   "provider=veloplanner category=source reason=http_503",
		},
		"timeout": {
			source: &fakeSource{err: fmt.Errorf("%s: %w", privateText, context.DeadlineExceeded)},
			want:   "provider=veloplanner category=source reason=timeout",
		},
		"cancelled": {
			source: &fakeSource{err: fmt.Errorf("%s: %w", privateText, context.Canceled)},
			want:   "provider=veloplanner category=source reason=cancelled",
		},
		"unusable answer": {
			source: &fakeSource{err: errors.New(privateText)},
			want:   "provider=veloplanner category=source reason=response",
		},
		"own plans": {
			source: &fakeSource{provider: route.ProviderLocal, err: errors.New(privateText)},
			want:   "provider=local category=source reason=store",
		},
		"another provider's route": {
			source: &fakeSource{provider: route.ProviderKomoot, stages: []route.Route{testStage(t, 1, 1, "revision", "hash")}},
			want:   "provider=komoot category=source reason=response",
		},
		"a route listed twice": {
			source: &fakeSource{stages: []route.Route{
				testStage(t, 1, 1, "revision", "hash"), testStage(t, 1, 1, "revision", "hash"),
			}},
			want: "provider=veloplanner category=source reason=response",
		},
		"stored count unreadable": {
			source:  &fakeSource{},
			prepare: func(state *fakeState) { state.trustedCountErr = errors.New(privateText) },
			want:    "provider=veloplanner category=state reason=store",
		},
		"not stored": {
			source:  &fakeSource{},
			prepare: func(state *fakeState) { state.storeErr = errors.New(privateText) },
			want:    "provider=veloplanner category=state reason=store",
		},
	} {
		t.Run(name, func(t *testing.T) {
			logged := captureLogs(t)
			state := newFakeState("a")
			if test.prepare != nil {
				test.prepare(state)
			}
			service := newService(t, state, test.source, &fakeEncoder{}, newFakeTarget(), false)

			assert.Equal(t, OutcomeFailed, service.RunSource(t.Context()).Outcome)

			assert.Equal(t, 1, strings.Count(logged.String(), "\n"), logged.String())
			assert.Contains(t, logged.String(), `level=WARN msg="source read failed" `+test.want)
			assert.NotContains(t, logged.String(), privateText)
		})
	}
}

func TestServiceLogsAnUnreadLibraryItCouldNotDrop(t *testing.T) {
	for name, prepare := range map[string]func(*fakeState){
		"count": func(state *fakeState) { state.trustedCountErr = errors.New(privateText) },
		"store": func(state *fakeState) { state.storeErr = errors.New(privateText) },
	} {
		t.Run(name, func(t *testing.T) {
			logged := captureLogs(t)
			state := newFakeState("a")
			state.trusted = []route.Route{testStage(t, 1, 1, "revision", "hash")}
			prepare(state)
			options := syncOptions(false, nil, "a")
			options.Unread = func() []route.Provider { return []route.Provider{route.ProviderVeloPlanner} }
			service, err := New(options, state, identityProcessor{}, &fakeEncoder{}, newFakeTarget(), nil, nil)
			require.NoError(t, err, "New()")

			assert.Equal(t, OutcomeFailed, service.RunSource(t.Context()).Outcome)
			assert.Contains(t, logged.String(), "provider=veloplanner category=state reason=store")
			assert.NotContains(t, logged.String(), privateText)
		})
	}
}

func TestServiceLogsALibraryItCouldNotBuild(t *testing.T) {
	logged := captureLogs(t)
	options := syncOptions(false, nil, "a")
	options.SourceFor = func(route.Provider) (Source, bool, error) { return nil, false, errors.New(privateText) }
	service, err := New(options, newFakeState("a"), identityProcessor{}, &fakeEncoder{}, newFakeTarget(), nil, nil)
	require.NoError(t, err, "New()")

	assert.Equal(t, OutcomeFailed, service.RunSourceProvider(t.Context(), route.ProviderKomoot).Outcome)
	assert.Contains(t, logged.String(), "provider=komoot category=state reason=store")
	assert.NotContains(t, logged.String(), privateText)
}

func TestLabelerLogsTheStepThatFailedAndWhy(t *testing.T) {
	for name, test := range map[string]struct {
		prepare func(*fakeDeviceAPI, *fakeLabelState)
		session string
		want    string
	}{
		"owner": {
			prepare: func(_ *fakeDeviceAPI, state *fakeLabelState) { state.stateErr = errors.New(privateText) },
			want:    "labelled=0 failed=0 step=state reason=store",
		},
		"credentials": {
			prepare: func(_ *fakeDeviceAPI, state *fakeLabelState) { state.credentialsErr = errors.New(privateText) },
			want:    "labelled=0 failed=0 step=state reason=store",
		},
		"listing": {
			session: "stored",
			prepare: func(api *fakeDeviceAPI, _ *fakeLabelState) {
				api.routesErr = map[string]error{"stored": reasonedError{reason: "http_502"}}
			},
			want: "labelled=0 failed=0 step=listing reason=http_502",
		},
		"sign-in": {
			prepare: func(api *fakeDeviceAPI, _ *fakeLabelState) { api.signInErr = reasonedError{reason: "unreachable"} },
			want:    "labelled=0 failed=0 step=sign_in reason=unreachable",
		},
		"refused": {
			prepare: func(api *fakeDeviceAPI, _ *fakeLabelState) { api.signInErr = errDeviceUnauthorized },
			want:    "labelled=0 failed=0 step=sign_in reason=unauthorized",
		},
		"session not stored": {
			prepare: func(_ *fakeDeviceAPI, state *fakeLabelState) { state.setErr = errors.New(privateText) },
			want:    "labelled=0 failed=0 step=state reason=store",
		},
		"write": {
			session: "stored",
			prepare: func(api *fakeDeviceAPI, _ *fakeLabelState) {
				api.writeErr = map[int64]error{11: reasonedError{reason: "http_422"}}
			},
			want: "labelled=0 failed=1 step=write reason=http_422",
		},
		"session rejected midway": {
			session: "stored",
			prepare: func(api *fakeDeviceAPI, _ *fakeLabelState) {
				api.writeErr = map[int64]error{11: errDeviceUnauthorized}
			},
			want: "labelled=0 failed=1 step=write reason=unauthorized",
		},
	} {
		t.Run(name, func(t *testing.T) {
			logged := captureLogs(t)
			labeler, api, state := newLabelFixture(t, wahooCredentials(test.session))
			test.prepare(api, state)

			labeler.Label(t.Context(), "a")

			assert.Equal(t, 1, strings.Count(logged.String(), "\n"), logged.String())
			assert.Contains(t, logged.String(), `level=WARN msg="device route labelling incomplete" `+test.want)
			assert.NotContains(t, logged.String(), privateText)
		})
	}
}
