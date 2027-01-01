package webui

import (
	_ "embed"
	"encoding/json"
	"fmt"
)

// The app imports the same file, so its alert switches and the messages the
// service sends cannot name one alert two ways.
//
//go:embed app/src/lib/alertNames.json
var alertNames []byte

// AlertNames is what a reader sees the alerts, and the tasks raising them, called.
type AlertNames struct {
	// Tasks holds each task's name, by its registered name.
	Tasks map[string]string `json:"tasks"`
	// Reads holds what reading one library is called, by its provider.
	Reads map[string]string `json:"reads"`
	// Alerts holds each alert's name, by task and then by stable reason.
	Alerts map[string]map[string]string `json:"alerts"`
}

// NewAlertNames reads the names the browser UI was built with.
func NewAlertNames() (*AlertNames, error) {
	return parseAlertNames(alertNames)
}

func parseAlertNames(raw []byte) (*AlertNames, error) {
	names := &AlertNames{}
	if err := json.Unmarshal(raw, names); err != nil {
		return nil, fmt.Errorf("reading the alert names: %w", err)
	}

	return names, nil
}
