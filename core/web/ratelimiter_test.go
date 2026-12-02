package web

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"golang.org/x/time/rate"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

var baseError = errors.New("underlying transport failed")

func TestRoundTrip(t *testing.T) {

	cases := []struct {
		name            string
		expectedErr     error
		cancelAdmission bool
		callsCount      int
	}{
		{"canceled admission", context.Canceled, true, 0},
		{"underlying error", baseError, false, 1},
	}

	for _, item := range cases {

		t.Run(item.name, func(t *testing.T) {

			admissionContext, cancel := context.WithCancel(context.Background())
			t.Cleanup(cancel)
			if item.cancelAdmission {
				cancel()
			}

			req, err := http.NewRequest(
				http.MethodGet, "http://it.works", nil)

			if err != nil {
				t.Fatal(err)
			}

			callsCount := 0
			base := roundTripFunc(func(req *http.Request) (*http.Response, error) {
				callsCount++
				if req.Body != nil {
					req.Body.Close()
				}
				return nil, baseError
			})

			transport := rateLimitedTransport{
				base:             base,
				limiter:          rate.NewLimiter(rate.Every(time.Millisecond), 500),
				admissionContext: admissionContext,
			}

			response, err := transport.RoundTrip(req)

			if response != nil {
				t.Errorf("expected a nil response, got %v", response)
			}

			if !errors.Is(err, item.expectedErr) {
				t.Errorf("error mismatch: expected %v, got %v",
					item.expectedErr, err)
			}

			if callsCount != item.callsCount {
				t.Errorf("delegation count mismatch: expected: %v, got %v",
					item.callsCount, callsCount)
			}

		})

	}

}
