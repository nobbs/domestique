package veloplanner

import "fmt"

// failure names the stable reason a log may carry for an error whose own text
// may not reach one.
type failure struct {
	err    error
	reason string
}

func (f *failure) Error() string { return f.err.Error() }

func (f *failure) Unwrap() error { return f.err }

// FailureReason is "unreachable", "http_" and the status answered, or
// "authentication".
func (f *failure) FailureReason() string { return f.reason }

// unreachable marks a request that got no answer.
func unreachable(err error) error { return &failure{err: err, reason: "unreachable"} }

// refusedStatus marks an answer whose HTTP status was not the one asked for.
func refusedStatus(status int, err error) error {
	return &failure{err: err, reason: fmt.Sprintf("http_%d", status)}
}
