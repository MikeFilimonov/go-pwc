package web

import (
	"context"
	"net/http"

	"golang.org/x/time/rate"
)

type rateLimitedTransport struct {
	base             http.RoundTripper // performs the HTTP exchange
	limiter          *rate.Limiter
	admissionContext context.Context
}

func (r *rateLimitedTransport) CloseIdleConnections() {
	if handle, ok := r.base.(interface{ CloseIdleConnections() }); ok {
		handle.CloseIdleConnections()
	}

}

func (r *rateLimitedTransport) RoundTrip(req *http.Request) (*http.Response, error) {

	if r.admissionContext.Err() != nil {
		if req.Body != nil {
			req.Body.Close()
		}
		return nil, r.admissionContext.Err()
	}

	waitContext, cancel := context.WithCancel(req.Context())

	stop := context.AfterFunc(r.admissionContext, cancel)
	defer stop()
	defer cancel()

	err := r.limiter.Wait(waitContext)
	if err != nil {
		if req.Body != nil {
			req.Body.Close()
		}
		return nil, err
	}

	if r.admissionContext.Err() != nil {
		if req.Body != nil {
			req.Body.Close()
		}
		return nil, r.admissionContext.Err()
	}

	return r.base.RoundTrip(req)

}
