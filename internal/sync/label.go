package sync

import (
	"context"
	"errors"
	"log/slog"
	"strconv"
	"time"

	"github.com/nobbs/domestique/internal/rider"
	"github.com/nobbs/domestique/internal/route"
)

const (
	// labelTimeout bounds one target's labelling, which runs while the target
	// run still holds the inventory.
	labelTimeout = 2 * time.Minute
	// maxLabelsPerRun bounds the writes one run makes; a large library is
	// labelled over successive runs.
	maxLabelsPerRun = 50

	// The steps a labelling pass can fail at, as the log names them.
	stepState   = "state"
	stepSignIn  = "sign_in"
	stepListing = "listing"
	stepWrite   = "write"
)

// DeviceRoute is one route as the Wahoo device API lists it.
type DeviceRoute struct {
	ExternalID string
	ProviderID string
	ID         int64
}

// DeviceAPI is the Wahoo API an ELEMNT signs in to, the only one that can
// write a route's provider_id.
type DeviceAPI interface {
	SignIn(ctx context.Context, email, password []byte) (token string, err error)
	Routes(ctx context.Context, token string) ([]DeviceRoute, error)
	SetProviderID(ctx context.Context, token string, routeID int64, value string) error
	IsUnauthorized(err error) bool
}

// LabelState is the durable state labelling reads and writes: whose target
// it is, and that rider's own Wahoo credentials and device session.
type LabelState interface {
	TargetOwner(ctx context.Context, targetID string) (string, error)
	RiderCredentials(ctx context.Context, subject string) (map[rider.CredentialName]rider.Credential, error)
	SetRiderCredentials(ctx context.Context, subject string, credentials map[rider.CredentialName]rider.Credential) error
}

// DeviceLabeler gives every route this service owns on a target the
// provider_id an ELEMNT keys it by, which the public API leaves empty so the
// device would otherwise keep only one of them.
type DeviceLabeler struct {
	api   DeviceAPI
	state LabelState
}

// NewDeviceLabeler builds a labeler over the device API and the store.
func NewDeviceLabeler(api DeviceAPI, state LabelState) (*DeviceLabeler, error) {
	if api == nil || state == nil {
		return nil, errors.New("sync: a device API and a state are required")
	}

	return &DeviceLabeler{api: api, state: state}, nil
}

// Label fills the empty provider_id of every owned route on one target with
// that route's own id, and never changes one already set: a device keeps the
// entry an earlier value made. It never fails a run; a rider without Wahoo
// credentials, or whose last sign-in was refused, is skipped until they save
// new ones, and anything else is logged as counts, a step and a reason.
func (l *DeviceLabeler) Label(ctx context.Context, targetID string) {
	ctx, cancel := context.WithTimeout(ctx, labelTimeout)
	defer cancel()

	subject, err := l.state.TargetOwner(ctx, targetID)
	if err != nil {
		l.logIncomplete(0, 0, stepState, err)

		return
	}
	if subject == "" {
		return
	}
	credentials, err := l.state.RiderCredentials(ctx, subject)
	if err != nil {
		l.logIncomplete(0, 0, stepState, err)

		return
	}
	email, password := credentials[rider.CredentialWahooEmail], credentials[rider.CredentialWahooPassword]
	if !email.IsSet() || !password.IsSet() || rider.WahooRefused(credentials) {
		return
	}

	token, routes, ok := l.signedInRoutes(ctx, subject, credentials)
	if !ok {
		return
	}

	labelled, failed := 0, 0
	var firstFailure error
	for _, owned := range routes {
		if !route.OwnsExternalID(owned.ExternalID) || owned.ProviderID != "" {
			continue
		}
		if labelled+failed == maxLabelsPerRun {
			break
		}
		if err := l.api.SetProviderID(ctx, token, owned.ID, strconv.FormatInt(owned.ID, 10)); err != nil {
			failed++
			if firstFailure == nil {
				firstFailure = err
			}
			if l.api.IsUnauthorized(err) {
				l.forgetSession(ctx, subject)
				l.logIncomplete(labelled, failed, stepWrite, err)

				return
			}

			continue
		}
		labelled++
	}
	switch {
	case failed > 0:
		l.logIncomplete(labelled, failed, stepWrite, firstFailure)
	case labelled > 0:
		slog.Info("device route labels written", "labelled", labelled, "failed", 0)
	}
}

// signedInRoutes lists the rider's routes with the stored session, signing in
// afresh only when there is none for the current pair or Wahoo no longer
// accepts it. A new session is stored; refused credentials are marked for the
// settings page. Both are bound to the pair read, so a write racing the rider's
// own save is ignored rather than trusted. It logs its own failure.
func (l *DeviceLabeler) signedInRoutes(
	ctx context.Context, subject string, credentials map[rider.CredentialName]rider.Credential,
) (session string, routes []DeviceRoute, ok bool) {
	if token, stored := rider.WahooSession(credentials); stored {
		listed, err := l.api.Routes(ctx, token)
		if err == nil {
			return token, listed, true
		}
		if !l.api.IsUnauthorized(err) {
			l.logIncomplete(0, 0, stepListing, err)

			return "", nil, false
		}
	}

	token, err := l.api.SignIn(ctx,
		credentials[rider.CredentialWahooEmail].Bytes(), credentials[rider.CredentialWahooPassword].Bytes())
	if err != nil {
		if !l.api.IsUnauthorized(err) {
			l.logIncomplete(0, 0, stepSignIn, err)

			return "", nil, false
		}
		if storeErr := l.state.SetRiderCredentials(ctx, subject, map[rider.CredentialName]rider.Credential{
			rider.CredentialWahooSession: {},
			rider.CredentialWahooRefused: rider.NewWahooRefusal(credentials),
		}); storeErr != nil {
			l.logIncomplete(0, 0, stepState, storeErr)

			return "", nil, false
		}

		l.logIncomplete(0, 0, stepSignIn, err)

		return "", nil, false
	}
	if storeErr := l.state.SetRiderCredentials(ctx, subject, map[rider.CredentialName]rider.Credential{
		rider.CredentialWahooSession: rider.NewWahooSession(credentials, token),
		rider.CredentialWahooRefused: {},
	}); storeErr != nil {
		l.logIncomplete(0, 0, stepState, storeErr)

		return "", nil, false
	}

	listed, err := l.api.Routes(ctx, token)
	if err != nil {
		if l.api.IsUnauthorized(err) {
			l.forgetSession(ctx, subject)
		}

		l.logIncomplete(0, 0, stepListing, err)

		return "", nil, false
	}

	return token, listed, true
}

// forgetSession drops a session Wahoo stopped accepting, so the next run signs
// in afresh rather than reusing it.
func (l *DeviceLabeler) forgetSession(ctx context.Context, subject string) {
	if err := l.state.SetRiderCredentials(ctx, subject, map[rider.CredentialName]rider.Credential{
		rider.CredentialWahooSession: {},
	}); err != nil {
		l.logIncomplete(0, 0, stepState, err)
	}
}

// logIncomplete is the one place a labelling failure is heard in the log:
// counts, the step and a stable reason, never a route, an email or a token.
func (l *DeviceLabeler) logIncomplete(labelled, failed int, step string, err error) {
	fallback := reasonResponse
	if step == stepState {
		fallback = reasonStore
	}
	reason := failureReason(err, fallback)
	if l.api.IsUnauthorized(err) {
		reason = "unauthorized"
	}
	slog.Warn("device route labelling incomplete",
		"labelled", labelled, "failed", failed, "step", step, "reason", reason)
}
