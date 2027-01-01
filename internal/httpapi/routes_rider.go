package httpapi

import (
	"context"
	"fmt"
	"net/http"
	"time"

	openapi "github.com/nobbs/domestique/internal/httpapi/contract"
	"github.com/nobbs/domestique/internal/rider"
)

// The rider's own profile, which is the one settings section that is not the
// service's. It is not admin-gated and not admin-readable either: every read
// and write here is over the caller's own subject, so an administrator reads
// their own profile from this path and nobody else's.

// GetRiderProfile serves the caller's own parameters and what their recent
// rides suggest.
func (h *Handler) GetRiderProfile(writer http.ResponseWriter, request *http.Request) {
	h.writeRiderProfile(writer, request)
}

// SetRiderProfile replaces the caller's own parameters whole. Every field's
// minimum and maximum are the contract's own (api/openapi.yaml
// RiderParameters), enforced by useContractValidation before this handler
// runs at all -- not re-checked here, so a range the contract tightens or
// loosens needs no matching change on this side.
func (h *Handler) SetRiderProfile(writer http.ResponseWriter, request *http.Request) {
	body, ok := settingsBody[openapi.RiderParameters](h, writer, request)
	if !ok {
		return
	}
	profile := rider.Profile{
		MaxHeartRateBPM:               rider.FromPointer(body.MaxHeartRateBpm),
		RestingHeartRateBPM:           rider.FromPointer(body.RestingHeartRateBpm),
		ThresholdHeartRateBPM:         rider.FromPointer(body.ThresholdHeartRateBpm),
		FunctionalThresholdPowerWatts: rider.FromPointer(body.FunctionalThresholdPowerWatts),
		RiderMassKG:                   rider.FromPointer(body.RiderMassKg),
		BikeMassKG:                    rider.FromPointer(body.BikeMassKg),
		DragAreaM2:                    rider.FromPointer(body.DragAreaM2),
		RollingResistance:             rider.FromPointer(body.RollingResistance),
	}
	ctx := request.Context()
	if err := h.state.SetRiderProfile(ctx, identityOf(ctx).Subject, profile); err != nil {
		h.unavailable(writer)

		return
	}
	// Everything derived from these numbers is now worked out against values
	// nobody holds any more, so the derivation is started over this rider's own
	// targets. A refused start means that work is already happening -- but a
	// run already under way read the profile before this write committed, so
	// it still derives every ride in its own batch at the values as they
	// stood then. That is not permanent: ActivitiesAwaitingDerivation compares
	// each stored row's own inputs against the profile as it now stands, so
	// the next trigger for this target, scheduled or manual, re-derives what
	// this one left stale rather than skipping it as already done.
	if targetIDs, err := h.ownTargetIDs(ctx); err == nil {
		for _, targetID := range targetIDs {
			h.tasks.Run(TaskActivityDerive, targetID)
		}
	}
	h.writeRiderProfile(writer, request)
}

// writeRiderProfile answers a read and a write alike: what the rider now holds,
// beside what their rides suggest.
func (h *Handler) writeRiderProfile(writer http.ResponseWriter, request *http.Request) {
	ctx := request.Context()
	profile, err := h.state.RiderProfile(ctx, identityOf(ctx).Subject)
	if err != nil {
		failedBy(request, err)
		h.unavailable(writer)

		return
	}
	// The suggestions are read over the caller's own targets, which for an
	// admin is still only their own: this path is never another rider's.
	targetIDs, err := h.ownTargetIDs(ctx)
	if err != nil {
		failedBy(request, err)
		h.unavailable(writer)

		return
	}
	suggestions, err := h.state.RiderSuggestions(
		ctx, targetIDs, h.stoppingTypes, h.now().Add(-rider.SuggestionWindow),
	)
	if err != nil {
		failedBy(request, err)
		h.unavailable(writer)

		return
	}
	credentials, err := h.state.RiderCredentials(ctx, identityOf(ctx).Subject)
	if err != nil {
		failedBy(request, err)
		h.unavailable(writer)

		return
	}
	zwiftFTP, zwiftReadAt, err := h.state.RiderZwiftFTP(ctx, identityOf(ctx).Subject)
	if err != nil {
		failedBy(request, err)
		h.unavailable(writer)

		return
	}
	h.writeJSON(writer, http.StatusOK, openapi.RiderProfile{
		Profile: openapi.RiderParameters{
			MaxHeartRateBpm:               profile.MaxHeartRateBPM.Pointer(),
			RestingHeartRateBpm:           profile.RestingHeartRateBPM.Pointer(),
			ThresholdHeartRateBpm:         profile.ThresholdHeartRateBPM.Pointer(),
			FunctionalThresholdPowerWatts: profile.FunctionalThresholdPowerWatts.Pointer(),
			RiderMassKg:                   profile.RiderMassKG.Pointer(),
			BikeMassKg:                    profile.BikeMassKG.Pointer(),
			DragAreaM2:                    profile.DragAreaM2.Pointer(),
			RollingResistance:             profile.RollingResistance.Pointer(),
		},
		Suggestions: openapi.RiderSuggestions{
			MaxHeartRateBpm:               suggestions.MaxHeartRateBPM.Pointer(),
			ThresholdHeartRateBpm:         suggestions.ThresholdHeartRateBPM.Pointer(),
			FunctionalThresholdPowerWatts: suggestions.FunctionalThresholdPowerWatts.Pointer(),
			FunctionalThresholdPowerFrom:  functionalThresholdPowerFrom(&suggestions),
			Zwift:                         zwiftSuggestion(zwiftFTP, zwiftReadAt),
			Stopping:                      stoppingSuggestion(suggestions.Stopping),
		},
		Zwift: openapi.RiderCredentialState{
			EmailSet:      credentials[rider.CredentialZwiftEmail].IsSet(),
			PasswordSet:   credentials[rider.CredentialZwiftPassword].IsSet(),
			SignInRefused: rider.ZwiftRefused(credentials),
		},
		Wahoo: openapi.RiderWahooCredentialState{
			EmailSet:      credentials[rider.CredentialWahooEmail].IsSet(),
			PasswordSet:   credentials[rider.CredentialWahooPassword].IsSet(),
			SignInRefused: rider.WahooRefused(credentials),
		},
		Mywhoosh: myWhooshState(credentials),
	})
}

// SetRiderZwiftCredentials writes only the caller's own Zwift credentials that
// were typed and forgets the refusal the old ones earned; one left out keeps
// whatever is stored. Never returns a value: the answer is 204, on the same terms the write itself carries.
func (h *Handler) SetRiderZwiftCredentials(writer http.ResponseWriter, request *http.Request) {
	body, ok := settingsBody[openapi.RiderZwiftCredentialsUpdate](h, writer, request)
	if !ok {
		return
	}
	credentials := riderCredentialsSubmitted(map[rider.CredentialName]*string{
		rider.CredentialZwiftEmail:    body.Email,
		rider.CredentialZwiftPassword: body.Password,
	})
	credentials[rider.CredentialZwiftRefused] = rider.Credential{}
	if err := h.state.SetRiderCredentials(request.Context(), identityOf(request.Context()).Subject, credentials); err != nil {
		h.unavailable(writer)

		return
	}
	writer.WriteHeader(http.StatusNoContent)
}

// DeleteRiderZwiftCredentials removes both of the caller's own Zwift
// credentials, so a rider can revoke their own account from the page.
func (h *Handler) DeleteRiderZwiftCredentials(writer http.ResponseWriter, request *http.Request) {
	h.clearRiderCredentials(writer, request, rider.ZwiftCredentialNames()...)
}

// SetRiderWahooCredentials writes only the caller's own Wahoo credentials that
// were typed, and forgets the device session and refusal the old ones earned.
func (h *Handler) SetRiderWahooCredentials(writer http.ResponseWriter, request *http.Request) {
	body, ok := settingsBody[openapi.RiderWahooCredentialsUpdate](h, writer, request)
	if !ok {
		return
	}
	credentials := riderCredentialsSubmitted(map[rider.CredentialName]*string{
		rider.CredentialWahooEmail:    body.Email,
		rider.CredentialWahooPassword: body.Password,
	})
	credentials[rider.CredentialWahooSession] = rider.Credential{}
	credentials[rider.CredentialWahooRefused] = rider.Credential{}
	if err := h.state.SetRiderCredentials(request.Context(), identityOf(request.Context()).Subject, credentials); err != nil {
		h.unavailable(writer)

		return
	}
	writer.WriteHeader(http.StatusNoContent)
}

// DeleteRiderWahooCredentials removes the caller's own Wahoo credentials and
// the device session they earned.
func (h *Handler) DeleteRiderWahooCredentials(writer http.ResponseWriter, request *http.Request) {
	h.clearRiderCredentials(writer, request, rider.WahooCredentialNames()...)
}

// SetRiderMyWhooshCredentials writes only the caller's own MyWhoosh credentials
// that were typed, forgets what the last check came to, and checks the account
// now. A body naming neither asks for another check alone, which is how a rider
// who has approved the sign-in by email resumes it.
func (h *Handler) SetRiderMyWhooshCredentials(writer http.ResponseWriter, request *http.Request) {
	body, ok := settingsBody[openapi.RiderMyWhooshCredentialsUpdate](h, writer, request)
	if !ok {
		return
	}
	credentials := riderCredentialsSubmitted(map[rider.CredentialName]*string{
		rider.CredentialMyWhooshEmail:    body.Email,
		rider.CredentialMyWhooshPassword: body.Password,
	})
	credentials[rider.CredentialMyWhooshStatus] = rider.Credential{}
	ctx := request.Context()
	if err := h.state.SetRiderCredentials(ctx, identityOf(ctx).Subject, credentials); err != nil {
		h.unavailable(writer)

		return
	}
	// Saved either way: a check that cannot start now is the schedule's to make.
	if targetIDs, err := h.ownTargetIDs(ctx); err == nil {
		for _, targetID := range targetIDs {
			h.tasks.Request(TaskMyWhooshPoll, targetID)
		}
	}
	writer.WriteHeader(http.StatusNoContent)
}

// DeleteRiderMyWhooshCredentials removes the caller's own MyWhoosh credentials,
// session and device id.
func (h *Handler) DeleteRiderMyWhooshCredentials(writer http.ResponseWriter, request *http.Request) {
	h.clearRiderCredentials(writer, request, rider.MyWhooshCredentialNames()...)
}

// myWhooshState is what the account page is told: what is set, and what the last
// check came to, never whether a session is held.
func myWhooshState(credentials map[rider.CredentialName]rider.Credential) openapi.RiderMyWhooshCredentialState {
	state := openapi.RiderMyWhooshCredentialState{
		EmailSet:    credentials[rider.CredentialMyWhooshEmail].IsSet(),
		PasswordSet: credentials[rider.CredentialMyWhooshPassword].IsSet(),
	}
	if status, checkedAt, found := rider.StoredMyWhooshStatus(credentials); found {
		lastCheck := openapi.RiderMyWhooshCredentialState_LastCheck(status)
		state.LastCheck, state.CheckedAt = &lastCheck, &checkedAt
	}

	return state
}

// clearRiderCredentials removes only the named credentials of the caller, so
// revoking one account leaves another stored.
func (h *Handler) clearRiderCredentials(writer http.ResponseWriter, request *http.Request, names ...rider.CredentialName) {
	credentials := make(map[rider.CredentialName]rider.Credential, len(names))
	for _, name := range names {
		credentials[name] = rider.Credential{}
	}
	if err := h.state.SetRiderCredentials(request.Context(), identityOf(request.Context()).Subject, credentials); err != nil {
		h.unavailable(writer)

		return
	}
	writer.WriteHeader(http.StatusNoContent)
}

// riderCredentialsSubmitted collects the credentials an edit actually carried.
// One left out is absent here rather than empty, because absent keeps what is
// stored and empty removes it.
func riderCredentialsSubmitted(values map[rider.CredentialName]*string) map[rider.CredentialName]rider.Credential {
	credentials := make(map[rider.CredentialName]rider.Credential, len(values))
	for name, value := range values {
		if value != nil {
			credentials[name] = rider.NewCredential([]byte(*value))
		}
	}

	return credentials
}

// ownTargetIDs are the caller's own targets, an admin's included. targetIDs
// widens an admin to every target, which is right where the answer is about the
// service and wrong where it is about one rider's own body.
func (h *Handler) ownTargetIDs(ctx context.Context) ([]string, error) {
	subject := identityOf(ctx).Subject
	ids := []string{}
	if err := h.state.ForEachTarget(ctx, func(id, _, ownerSubject string) error {
		if ownerSubject == subject {
			ids = append(ids, id)
		}

		return nil
	}); err != nil {
		return nil, fmt.Errorf("listing targets: %w", err)
	}

	return ids, nil
}

// functionalThresholdPowerFrom is only ever present alongside the suggestion
// it dates.
func functionalThresholdPowerFrom(suggestions *rider.Suggestions) *time.Time {
	if !suggestions.FunctionalThresholdPowerWatts.Set {
		return nil
	}

	return &suggestions.FunctionalThresholdPowerFrom
}

// zwiftSuggestion renders the FTP the last Zwift poll read, absent when the
// rider has no Zwift credentials or Zwift sent no positive FTP.
func zwiftSuggestion(watts rider.Value, readAt time.Time) *openapi.RiderZwiftSuggestion {
	if !watts.Set {
		return nil
	}

	return &openapi.RiderZwiftSuggestion{FunctionalThresholdPowerWatts: watts.Number, ReadAt: readAt}
}

// stoppingSuggestion renders the measured habit the way an optional object is
// rendered: absent, rather than a set of zeroes, until enough rides carry it.
func stoppingSuggestion(stopping rider.Stopping) *openapi.StoppingSuggestion {
	if !stopping.Set {
		return nil
	}

	return &openapi.StoppingSuggestion{
		MedianSecondsPerHour:        stopping.MedianSecondsPerHour,
		LowerQuartileSecondsPerHour: stopping.LowerQuartileSecondsPerHour,
		UpperQuartileSecondsPerHour: stopping.UpperQuartileSecondsPerHour,
		Rides:                       stopping.Rides,
	}
}
