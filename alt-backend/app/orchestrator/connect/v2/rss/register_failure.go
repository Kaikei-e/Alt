package rss

import (
	"errors"
	"math"
	"strconv"

	"connectrpc.com/connect"

	"alt/domain"
	"alt/utils/security"
)

// mapRegistrationFailure returns the answer for a failure the reader can act on,
// and nil for one of our own.
func mapRegistrationFailure(err error) *connect.Error {
	var gate *domain.RateLimitedError
	if errors.As(err, &gate) {
		connectErr := connect.NewError(connect.CodeResourceExhausted, errors.New(gate.Message))
		if gate.RetryAfter > 0 {
			connectErr.Meta().Set("Retry-After", strconv.Itoa(int(math.Ceil(gate.RetryAfter.Seconds()))))
		}
		return connectErr
	}

	var rejected *domain.FeedRegistrationError
	if !errors.As(err, &rejected) {
		return nil
	}
	code := connect.CodeInvalidArgument
	switch rejected.Reason {
	case domain.FeedURLRefused, domain.FeedNotRecognized:
		return connect.NewError(code, errors.New(rejected.Message))
	case domain.FeedNotFound:
		code = connect.CodeNotFound
	case domain.FeedAccessRefused:
		code = connect.CodePermissionDenied
	case domain.FeedSiteRateLimited:
		code = connect.CodeResourceExhausted
	case domain.FeedSiteFailed, domain.FeedSiteUnreachable:
		code = connect.CodeUnavailable
	case domain.FeedSiteMisconfigured:
		code = connect.CodeFailedPrecondition
	}
	connectErr := connect.NewError(code, errors.New(rejected.Message))
	// The publisher is at fault, so the BFF must not charge its breaker for it.
	connectErr.Meta().Set("X-Alt-Failure-Scope", "host")
	return connectErr
}

func refusedURLMessage(err error) string {
	if errors.Is(err, security.ErrPrivateNetwork) {
		return "This site could not be found, or it is on a private network."
	}
	return "This URL cannot be used: " + err.Error() + "."
}
