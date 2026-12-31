package photon

import (
	"context"
	"net/http"
	"strconv"
	"sync"
	"time"
)

const (
	// defaultPause follows a refusal that does not say how long to wait.
	defaultPause = time.Minute
	// maximumDoubledPause bounds how far repeated refusals lengthen the pause; a
	// geocoder that asks for longer is still given it, up to maximumPause.
	maximumDoubledPause = 15 * time.Minute
	maximumPause        = 24 * time.Hour
)

// pause stops every call once the geocoder refuses one for its rate. When it
// has passed, one call goes through as a test while the others wait on it.
type pause struct {
	until time.Time
	// test is open while the test call has no answer yet.
	test chan struct{}
	// length is the last pause taken, zero once the geocoder answers again.
	length time.Duration
	mutex  sync.Mutex
}

// limited is a call refused for its rate; status is zero where the pause itself
// refused it and nothing was asked.
func limited(status int, retryAfter time.Duration) *Error {
	return &Error{Category: FailureLimited, Status: status, RetryAfter: retryAfter}
}

// admit refuses a call while paused, and reports whether an admitted one is the
// test, whose outcome the caller owes finish.
func (p *pause) admit(ctx context.Context) (test bool, err error) {
	for {
		p.mutex.Lock()
		remaining, resumed, pending := time.Until(p.until), p.length == 0, p.test
		if remaining <= 0 && !resumed && pending == nil {
			p.test = make(chan struct{})
			p.mutex.Unlock()

			return true, nil
		}
		p.mutex.Unlock()

		switch {
		case remaining > 0:
			return false, limited(0, remaining)
		case resumed:
			return false, nil
		}
		select {
		case <-ctx.Done():
			return false, unreachable(ctx.Err(), 0)
		case <-pending:
		}
	}
}

// remaining is how long the pause has still to run, negative once it is over.
func (p *pause) remaining() time.Duration {
	p.mutex.Lock()
	defer p.mutex.Unlock()

	return time.Until(p.until)
}

// refuse starts a pause of the length asked for, or a minute where none is. A
// refused test at least doubles the last pause; a refusal of a call that was
// already under way when the pause began does not.
func (p *pause) refuse(test bool, asked time.Duration) time.Duration {
	p.mutex.Lock()
	defer p.mutex.Unlock()
	length := asked
	if length <= 0 {
		length = defaultPause
	}
	if test {
		length = max(length, min(2*p.length, maximumDoubledPause))
	} else {
		length = max(length, p.length)
	}
	p.length = length
	if until := time.Now().Add(length); until.After(p.until) {
		p.until = until
	}

	return time.Until(p.until)
}

// finish settles the test call. One that got no answer settles nothing, so the
// next call is the test again.
func (p *pause) finish(answered bool) {
	p.mutex.Lock()
	defer p.mutex.Unlock()
	if answered {
		p.length = 0
	}
	close(p.test)
	p.test = nil
}

// retryAfter reads how long a refusal asks to be left alone, in either form the
// header takes. Zero is no usable answer.
func retryAfter(header http.Header) time.Duration {
	value := header.Get("Retry-After")
	if seconds, err := strconv.ParseInt(value, 10, 32); err == nil {
		return min(time.Duration(seconds)*time.Second, maximumPause)
	}
	if at, err := http.ParseTime(value); err == nil {
		return min(time.Until(at), maximumPause)
	}

	return 0
}
