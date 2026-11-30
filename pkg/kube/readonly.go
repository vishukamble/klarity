package kube

import (
	"errors"
	"fmt"
	"net/http"
)

// ErrMutationBlocked is returned by the read-only transport when any request
// other than GET/HEAD/OPTIONS is attempted. klarity never mutates cluster
// state; this enforces that at the HTTP layer instead of relying on
// convention, so even a future bug cannot create, patch or delete anything.
var ErrMutationBlocked = errors.New("klarity is read-only: non-GET request blocked")

type readOnlyRoundTripper struct {
	next http.RoundTripper
}

func (r readOnlyRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	switch req.Method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return r.next.RoundTrip(req)
	}
	// RoundTripper contract: always close the request body, even on error.
	if req.Body != nil {
		_ = req.Body.Close()
	}
	return nil, fmt.Errorf("%w: %s %s", ErrMutationBlocked, req.Method, req.URL.Path)
}

// ReadOnlyTransport wraps rt so only safe (read) HTTP methods reach the API
// server. It matches transport.WrapperFunc and is installed on every
// rest.Config built by this package.
func ReadOnlyTransport(rt http.RoundTripper) http.RoundTripper {
	return readOnlyRoundTripper{next: rt}
}
