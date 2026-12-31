package sync

import (
	"context"
	"errors"
	"net"
)

const (
	// reasonResponse is an answer that arrived and could not be used.
	reasonResponse = "response"
	// reasonStore is the state store failing rather than a provider.
	reasonStore = "store"
)

// failureReason is the stable reason a log carries in place of err itself,
// whose text may name a route or hold what a provider said. An adapter names
// its own through FailureReason; fallback covers one that says nothing.
func failureReason(err error, fallback string) string {
	if errors.Is(err, context.Canceled) {
		return "cancelled"
	}
	if network, ok := errors.AsType[net.Error](err); ok && network.Timeout() {
		return "timeout"
	}
	if named, ok := errors.AsType[interface {
		error
		FailureReason() string
	}](err); ok {
		return named.FailureReason()
	}

	return fallback
}
