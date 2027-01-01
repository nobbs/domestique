package main

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nobbs/domestique/internal/route"
	"github.com/nobbs/domestique/internal/runtimeconfig"
	"github.com/nobbs/domestique/internal/task"
	"github.com/nobbs/domestique/internal/webui"
)

type sentMessage struct{ title, message string }

type fakeSender struct {
	err  error
	sent []sentMessage
}

func (s *fakeSender) Send(_ context.Context, title, message string) error {
	s.sent = append(s.sent, sentMessage{title: title, message: message})

	return s.err
}

func TestAlertsAreSentUnderTheNamesTheAdminPageShows(t *testing.T) {
	t.Parallel()

	komoot := runtimeconfig.Source{Provider: route.ProviderKomoot}
	veloplanner := runtimeconfig.Source{Provider: route.ProviderVeloPlanner}
	tests := map[string]struct {
		want         sentMessage
		announcement task.Announcement
		sources      []runtimeconfig.Source
	}{
		"a held back write names its account": {
			announcement: task.Announcement{
				Task: taskSyncTarget, Argument: "rider-a", Outcome: task.Blocked, Alert: "deletion_limit",
			},
			want: sentMessage{"Domestique: Write to Wahoo", "Held back by the deletion limit\nAccount rider-a\nRun 4f2a9c1d08ab"},
		},
		"a write over every account": {
			announcement: task.Announcement{Task: taskSyncTarget, Outcome: task.Succeeded, Alert: task.DetailSucceeded},
			want:         sentMessage{"Domestique: Write to Wahoo", "Wahoo up to date\nRun 4f2a9c1d08ab"},
		},
		"one plan": {
			announcement: task.Announcement{
				Task: taskSyncPlan, Argument: "12", Outcome: task.Succeeded, Alert: task.DetailRecovered,
			},
			want: sentMessage{"Domestique: Send plans to Wahoo", "Plan update done on a later try\nPlan 12\nRun 4f2a9c1d08ab"},
		},
		"the only library is named": {
			sources:      []runtimeconfig.Source{komoot},
			announcement: task.Announcement{Task: taskSyncSource, Alert: task.DetailStale},
			want:         sentMessage{"Domestique: Read from Komoot", "No successful read for too long\nRun 4f2a9c1d08ab"},
		},
		"two libraries are not": {
			sources:      []runtimeconfig.Source{komoot, veloplanner},
			announcement: task.Announcement{Task: taskSyncSource, Outcome: task.Blocked, Alert: "empty_source"},
			want:         sentMessage{"Domestique: Read from the source library", "Library came back empty\nRun 4f2a9c1d08ab"},
		},
		"a read of one of two libraries": {
			sources: []runtimeconfig.Source{komoot, veloplanner},
			announcement: task.Announcement{
				Task: taskSyncSource, Argument: "veloplanner", Outcome: task.Failed, Alert: "source",
			},
			want: sentMessage{"Domestique: Read from VeloPlanner", "Library could not be read\nRun 4f2a9c1d08ab"},
		},
		"a library the names file does not know": {
			sources: []runtimeconfig.Source{komoot},
			announcement: task.Announcement{
				Task: taskSyncSource, Argument: "local", Outcome: task.Failed, Alert: "source",
			},
			want: sentMessage{
				"Domestique: Read from the source library",
				"Library could not be read\nLibrary local\nRun 4f2a9c1d08ab",
			},
		},
		"an undeclared failure": {
			announcement: task.Announcement{Task: taskSyncPlan, Outcome: task.Failed, Alert: "new_reason"},
			want:         sentMessage{"Domestique: Send plans to Wahoo", "Failed: new reason\nRun 4f2a9c1d08ab"},
		},
		"an undeclared refusal": {
			announcement: task.Announcement{Task: taskSyncPlan, Outcome: task.Blocked, Alert: "new_reason"},
			want:         sentMessage{"Domestique: Send plans to Wahoo", "Held back: new reason\nRun 4f2a9c1d08ab"},
		},
		"a task without a name": {
			announcement: task.Announcement{Task: "new:task", Alert: task.DetailStale},
			want:         sentMessage{"Domestique: new:task", "stale\nRun 4f2a9c1d08ab"},
		},
	}
	names, err := webui.NewAlertNames()
	require.NoError(t, err, "NewAlertNames()")
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			sender := &fakeSender{}
			alerts := &wordedAlerts{
				sender: sender, names: names, sources: func() []runtimeconfig.Source { return test.sources },
			}
			test.announcement.Reference = "4f2a9c1d08ab"
			require.NoError(t, alerts.Notify(t.Context(), &test.announcement), "Notify()")
			assert.Equal(t, []sentMessage{test.want}, sender.sent, "sent messages")
		})
	}
}

func TestPhoneAlertsReadTheSettingsInForce(t *testing.T) {
	t.Parallel()

	settings := liveSettings(t)
	alerts, err := newPhoneAlerts(settings)
	require.NoError(t, err, "newPhoneAlerts()")
	assert.Equal(t, settings.Values().Sources, alerts.sources(), "sources")
	// Refused before any request is made: these settings hold no credentials.
	err = alerts.Notify(t.Context(), &task.Announcement{Task: taskSyncTarget, Alert: "state", Reference: "4f2a9c1d08ab"})
	assert.ErrorContains(t, err, "credentials are not set", "Notify()")
}

// The task layer must hear of a failed delivery, or it would open a
// suppression window for an alert nobody received.
func TestAnAlertThatCouldNotBeDeliveredIsReported(t *testing.T) {
	t.Parallel()

	refused := errors.New("refused")
	alerts := &wordedAlerts{
		sender: &fakeSender{err: refused}, names: &webui.AlertNames{},
		sources: func() []runtimeconfig.Source { return nil },
	}
	assert.ErrorIs(t, alerts.Notify(t.Context(), &task.Announcement{Task: taskSyncTarget, Alert: "state"}), refused)
}

// The names file and what the tasks declare hold exactly the same alerts, so a
// new alert cannot reach a phone under its raw reason.
func TestEveryDeclaredAlertHasAName(t *testing.T) {
	t.Parallel()

	names, err := webui.NewAlertNames()
	require.NoError(t, err, "NewAlertNames()")
	definitions := append(inventoryTasks(&fakeSynchronizer{}, liveSettings(t), allEnabled, twoTargets, true),
		surfaceIndexTask(&fakeIndexBuilder{}, liveSettings(t), allEnabled, time.Time{}),
		activityAnalyseTask(&fakeAnalyser{}, allEnabled, twoTargets))
	declared := make(map[string][]string)
	for index := range definitions {
		if definitions[index].Notify == nil {
			continue
		}
		for _, alert := range definitions[index].Notify.Alerts {
			declared[definitions[index].Name] = append(declared[definitions[index].Name], string(alert))
		}
	}

	require.Len(t, names.Tasks, len(declared), "named tasks")
	require.Len(t, names.Alerts, len(declared), "tasks with named alerts")
	for name, alerts := range declared {
		assert.NotEmptyf(t, names.Tasks[name], "%s has no name", name)
		named := make([]string, 0, len(names.Alerts[name]))
		for alert, label := range names.Alerts[name] {
			assert.NotEmptyf(t, label, "%s %s", name, alert)
			named = append(named, alert)
		}
		assert.ElementsMatchf(t, alerts, named, "%s alerts", name)
	}
}
