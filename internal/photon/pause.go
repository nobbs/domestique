package photon

import (
	"context"
	"errors"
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
	// test is the test call under way, if any.
	test *testCall
	// length is the last pause taken, zero once the geocoder answers again.
	length time.Duration
	mutex  sync.Mutex
}

// testCall is what the calls waiting on a test learn of it once done is closed:
// failure is set where they fail with it.
type testCall struct {
	done    chan struct{}
	failure error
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
			p.test = &testCall{done: make(chan struct{})}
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
		case <-pending.done:
			if pending.failure != nil {
				return false, pending.failure
			}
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

// finish settles the test call. One that got no answer leaves the next call to
// be the test, and fails the calls waiting on it: each taking its turn at a
// silent geocoder would add a whole timeout to the wait of the ones behind. A
// test only its own caller abandoned says nothing, so a waiting call takes over.
func (p *pause) finish(answered bool, err error) {
	p.mutex.Lock()
	defer p.mutex.Unlock()
	if answered {
		p.length = 0
	} else if time.Until(p.until) <= 0 && !errors.Is(err, context.Canceled) {
		p.test.failure = err
	}
	close(p.test.done)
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
