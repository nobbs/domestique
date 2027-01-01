package main

import (
	"context"
	"fmt"
	"strings"

	"github.com/nobbs/domestique/internal/pushover"
	"github.com/nobbs/domestique/internal/runtimeconfig"
	"github.com/nobbs/domestique/internal/task"
	"github.com/nobbs/domestique/internal/webui"
)

// alertSender delivers one finished message to the operator's phone.
type alertSender interface {
	Send(ctx context.Context, title, message string) error
}

// wordedAlerts sends the task layer's announcements under the names the admin
// page gives them.
type wordedAlerts struct {
	sender  alertSender
	names   *webui.AlertNames
	sources func() []runtimeconfig.Source
}

// newPhoneAlerts sends over Pushover, with the settings in force at each send.
func newPhoneAlerts(settings *runtimeconfig.Current) (*wordedAlerts, error) {
	names, err := webui.NewAlertNames()
	if err != nil {
		return nil, fmt.Errorf("loading the alert names: %w", err)
	}
	client, err := pushover.New(&pushover.Options{
		Configuration: func() pushover.Configuration {
			snapshot := settings.Snapshot()

			return pushover.Configuration{
				BaseURL:          snapshot.Values().Notifications.PushoverBaseURL,
				ApplicationToken: snapshot.Secret(runtimeconfig.SecretPushoverApplicationToken).Bytes(),
				UserKey:          snapshot.Secret(runtimeconfig.SecretPushoverUserKey).Bytes(),
			}
		},
	})
	if err != nil {
		return nil, fmt.Errorf("configuring delivery: %w", err)
	}

	return &wordedAlerts{
		sender: client, names: names,
		sources: func() []runtimeconfig.Source { return settings.Values().Sources },
	}, nil
}

// Notify words one announcement and sends it.
func (w *wordedAlerts) Notify(ctx context.Context, announcement *task.Announcement) error {
	if err := w.sender.Send(ctx, "Domestique: "+w.taskName(announcement), w.message(announcement)); err != nil {
		return fmt.Errorf("sending an alert: %w", err)
	}

	return nil
}

// taskName is what the admin page calls the task. Reading the library is named
// after the one library read, or the only one configured.
func (w *wordedAlerts) taskName(announcement *task.Announcement) string {
	if announcement.Task == taskSyncSource {
		provider := announcement.Argument
		if sources := w.sources(); provider == "" && len(sources) == 1 {
			provider = string(sources[0].Provider)
		}
		if name, known := w.names.Reads[provider]; known {
			return name
		}
	}
	if name, known := w.names.Tasks[announcement.Task]; known {
		return name
	}

	return announcement.Task
}

// message is the alert's name, what it was about, and the run to look up.
func (w *wordedAlerts) message(announcement *task.Announcement) string {
	lines := []string{w.alertName(announcement)}
	if announcement.Argument != "" {
		switch announcement.Task {
		case taskSyncSource:
			if _, titled := w.names.Reads[announcement.Argument]; !titled {
				lines = append(lines, "Library "+announcement.Argument)
			}
		case taskSyncPlan:
			lines = append(lines, "Plan "+announcement.Argument)
		default:
			lines = append(lines, "Account "+announcement.Argument)
		}
	}

	return strings.Join(append(lines, "Run "+announcement.Reference), "\n")
}

// alertName falls back to the service's own words for a reason no task
// declared, which still goes out and then needs its outcome to make sense.
func (w *wordedAlerts) alertName(announcement *task.Announcement) string {
	if name, known := w.names.Alerts[announcement.Task][string(announcement.Alert)]; known {
		return name
	}
	reason := strings.ReplaceAll(string(announcement.Alert), "_", " ")
	if announcement.Outcome == task.Failed {
		return "Failed: " + reason
	}
	if announcement.Outcome == task.Blocked {
		return "Held back: " + reason
	}

	return reason
}
