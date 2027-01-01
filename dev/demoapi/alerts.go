package main

import (
	"context"
	"sync"

	"github.com/nobbs/domestique/internal/httpapi"
)

// demoAlerts is an alert matrix held in memory, standing in for the catalogue
// the shipped binary builds from its registered tasks.
type demoAlerts struct {
	decided map[demoAlert]bool
	mutex   sync.RWMutex
}

// demoAlert identifies one alert. It is what an alert is rather than what was
// decided about it, so a lookup cannot turn on a decision.
type demoAlert struct {
	task  string
	alert string
}

// demoAlertCatalogue mirrors what the shipped binary's tasks declare, so the
// settings section looks like the one an operator meets.
var demoAlertCatalogue = buildDemoAlertCatalogue() //nolint:gochecknoglobals // a fixture for development tooling

func buildDemoAlertCatalogue() []demoAlert {
	var catalogue []demoAlert
	declare := func(task string, alerts ...string) {
		for _, alert := range alerts {
			catalogue = append(catalogue, demoAlert{task: task, alert: alert})
		}
	}
	declare("sync:source", "succeeded", "recovered", "state", "source", "empty_source", "stale")
	declare("sync:target",
		"succeeded", "recovered", "state", "authorization", "destination", "course", "deletion_limit")
	declare("sync:clear", "succeeded", "recovered", "state", "authorization", "destination")
	declare("sync:plan",
		"succeeded", "recovered", "state", "source", "authorization", "destination", "course", "deletion_limit")
	declare("activity:analyse", "recovered", "token", "allowance", "executable", "unusable", "state")
	declare("surface:index", "build")

	return catalogue
}

func newDemoAlerts() *demoAlerts {
	return &demoAlerts{decided: make(map[demoAlert]bool)}
}

// Catalogue lists the demo's alerts and what has been decided about each.
func (a *demoAlerts) Catalogue() []httpapi.AlertSetting {
	a.mutex.RLock()
	defer a.mutex.RUnlock()

	catalogue := make([]httpapi.AlertSetting, 0, len(demoAlertCatalogue))
	for _, alert := range demoAlertCatalogue {
		enabled, decided := a.decided[alert]
		catalogue = append(catalogue, httpapi.AlertSetting{
			Task:    alert.task,
			Alert:   alert.alert,
			Enabled: !decided || enabled,
			Decided: decided,
		})
	}

	return catalogue
}

// Decide remembers what was decided.
func (a *demoAlerts) Decide(_ context.Context, decisions []httpapi.AlertDecision) error {
	a.mutex.Lock()
	defer a.mutex.Unlock()

	for _, decision := range decisions {
		a.decided[demoAlert{task: decision.Task, alert: decision.Alert}] = decision.Enabled
	}

	return nil
}
