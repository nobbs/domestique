package rider

import (
	"encoding/json"
	"time"
)

// MyWhooshStatus is what the last check of a rider's MyWhoosh account came to.
type MyWhooshStatus string

const (
	// MyWhooshConnected means the account was read.
	MyWhooshConnected MyWhooshStatus = "connected"
	// MyWhooshRefused means the sign-in was refused. It is not tried again
	// until the rider saves.
	MyWhooshRefused MyWhooshStatus = "refused"
	// MyWhooshApproval means the rider has to approve this service through an
	// email from MyWhoosh, and then ask for another check.
	MyWhooshApproval MyWhooshStatus = "approval"
	// MyWhooshBusy means another device is signed in, which is never signed out.
	MyWhooshBusy MyWhooshStatus = "busy"
	// MyWhooshUnreachable means MyWhoosh did not answer.
	MyWhooshUnreachable MyWhooshStatus = "unreachable"
	// MyWhooshChanged means MyWhoosh answered something not understood.
	MyWhooshChanged MyWhooshStatus = "changed"
)

// WaitsForRider reports whether another check would be refused the same way
// until the rider does something.
func (s MyWhooshStatus) WaitsForRider() bool {
	return s == MyWhooshRefused || s == MyWhooshApproval
}

// MyWhooshSession is the grant one rider's MyWhoosh sign-in issued.
type MyWhooshSession struct {
	AccessToken  string `json:"accessToken"`
	RefreshToken string `json:"refreshToken"`
	WhooshID     string `json:"whooshId"`
}

// String redacts a session from every formatting verb and log line.
func (MyWhooshSession) String() string { return "[redacted]" }

// GoString is the same for %#v.
func (MyWhooshSession) GoString() string { return "[redacted]" }

// MyWhooshCredentialNames are every name a removal clears.
func MyWhooshCredentialNames() []CredentialName {
	return []CredentialName{
		CredentialMyWhooshEmail, CredentialMyWhooshPassword, CredentialMyWhooshDevice,
		CredentialMyWhooshSession, CredentialMyWhooshStatus,
	}
}

type storedMyWhooshSession struct {
	Pair    string          `json:"pair"`
	Session MyWhooshSession `json:"session"`
}

type storedMyWhooshStatus struct {
	CheckedAt time.Time      `json:"checkedAt"`
	Pair      string         `json:"pair"`
	Status    MyWhooshStatus `json:"status"`
}

// NewMyWhooshSession binds a session to the MyWhoosh pair it was issued for, so
// one stored after the rider changed the pair is ignored.
func NewMyWhooshSession(credentials map[CredentialName]Credential, session MyWhooshSession) Credential {
	return marshalCredential(storedMyWhooshSession{Pair: myWhooshPair(credentials), Session: session})
}

// StoredMyWhooshSession returns the session issued for the current pair.
func StoredMyWhooshSession(credentials map[CredentialName]Credential) (MyWhooshSession, bool) {
	var stored storedMyWhooshSession
	if json.Unmarshal(credentials[CredentialMyWhooshSession].value, &stored) != nil ||
		stored.Pair != myWhooshPair(credentials) || stored.Session.AccessToken == "" {
		return MyWhooshSession{}, false
	}

	return stored.Session, true
}

// NewMyWhooshStatus records what a check of the current pair came to, and when.
func NewMyWhooshStatus(credentials map[CredentialName]Credential, status MyWhooshStatus, at time.Time) Credential {
	return marshalCredential(storedMyWhooshStatus{Pair: myWhooshPair(credentials), Status: status, CheckedAt: at.UTC()})
}

// StoredMyWhooshStatus returns what the last check of the current pair came
// to, false when there has been none.
func StoredMyWhooshStatus(credentials map[CredentialName]Credential) (status MyWhooshStatus, checkedAt time.Time, found bool) {
	var stored storedMyWhooshStatus
	if json.Unmarshal(credentials[CredentialMyWhooshStatus].value, &stored) != nil ||
		stored.Pair != myWhooshPair(credentials) {
		return "", time.Time{}, false
	}

	return stored.Status, stored.CheckedAt, true
}

// HasMyWhooshPair reports whether both the email and the password are stored.
func HasMyWhooshPair(credentials map[CredentialName]Credential) bool {
	return credentials[CredentialMyWhooshEmail].IsSet() && credentials[CredentialMyWhooshPassword].IsSet()
}

// SameMyWhooshPair reports whether both hold the same email and password.
func SameMyWhooshPair(left, right map[CredentialName]Credential) bool {
	return myWhooshPair(left) == myWhooshPair(right)
}

func myWhooshPair(credentials map[CredentialName]Credential) string {
	return pairFingerprint(credentials[CredentialMyWhooshEmail], credentials[CredentialMyWhooshPassword])
}

func marshalCredential(value any) Credential {
	encoded, err := json.Marshal(value)
	if err != nil {
		// Unreachable for the text and time these hold; unset is the safe reading.
		return Credential{}
	}

	return Credential{value: encoded}
}
