package rider_test

import (
	"fmt"
	"maps"
	"testing"
	"time"

	"github.com/nobbs/domestique/internal/rider"
	"github.com/stretchr/testify/assert"
)

func TestMyWhooshSessionAndStatusHoldOnlyForThePairTheyWereStoredFor(t *testing.T) {
	t.Parallel()
	credentials := map[rider.CredentialName]rider.Credential{
		rider.CredentialMyWhooshEmail: rider.NewCredential([]byte("rider@example.test")),
	}
	assert.False(t, rider.HasMyWhooshPair(credentials), "an email alone")
	credentials[rider.CredentialMyWhooshPassword] = rider.NewCredential([]byte("old"))
	assert.True(t, rider.HasMyWhooshPair(credentials))
	_, found := rider.StoredMyWhooshSession(credentials)
	assert.False(t, found, "nothing stored")

	issued := rider.MyWhooshSession{AccessToken: "access", RefreshToken: "refresh", WhooshID: "whoosh"}
	at := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	credentials[rider.CredentialMyWhooshSession] = rider.NewMyWhooshSession(credentials, issued)
	credentials[rider.CredentialMyWhooshStatus] = rider.NewMyWhooshStatus(credentials, rider.MyWhooshBusy, at)

	session, found := rider.StoredMyWhooshSession(credentials)
	assert.True(t, found)
	assert.Equal(t, issued, session)
	status, checkedAt, found := rider.StoredMyWhooshStatus(credentials)
	assert.True(t, found)
	assert.Equal(t, rider.MyWhooshBusy, status)
	assert.Equal(t, at, checkedAt)

	changed := map[rider.CredentialName]rider.Credential{}
	maps.Copy(changed, credentials)
	changed[rider.CredentialMyWhooshPassword] = rider.NewCredential([]byte("new"))
	assert.False(t, rider.SameMyWhooshPair(credentials, changed))
	_, found = rider.StoredMyWhooshSession(changed)
	assert.False(t, found, "a session issued for the old password")
	_, _, found = rider.StoredMyWhooshStatus(changed)
	assert.False(t, found, "a status found for the old password")
}

func TestMyWhooshSessionRedactsItself(t *testing.T) {
	t.Parallel()
	session := rider.MyWhooshSession{AccessToken: "opensesame"}
	for _, verb := range []string{"%v", "%+v", "%#v", "%s"} {
		assert.Equal(t, "[redacted]", fmt.Sprintf(verb, session), verb)
	}
}

func TestOnlyARefusalAndAnApprovalWaitForTheRider(t *testing.T) {
	t.Parallel()
	for status, want := range map[rider.MyWhooshStatus]bool{
		rider.MyWhooshRefused: true, rider.MyWhooshApproval: true,
		rider.MyWhooshConnected: false, rider.MyWhooshBusy: false,
		rider.MyWhooshUnreachable: false, rider.MyWhooshChanged: false,
	} {
		assert.Equal(t, want, status.WaitsForRider(), string(status))
	}
}
