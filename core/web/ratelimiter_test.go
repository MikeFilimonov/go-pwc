package web

import (
	"context"
	"errors"
	"io"
	"net/http"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"golang.org/x/time/rate"
)

const testUrl = "https://it.works"

var baseError = errors.New("underlying transport failed")

type roundTripFunc func(*http.Request) (*http.Response, error)

type trackedBody struct {
	isClosed bool
	io.Reader
}

func (b *trackedBody) Close() error {

	b.isClosed = true
	return nil

}

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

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
				http.MethodGet, testUrl, nil)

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

func TestRoundTripPacing(t *testing.T) {

	cases := []struct {
		name           string
		burstCapacity  int
		expectedStarts []time.Duration
		expectedError  error
	}{
		{"no burst pacing: one start per interval", 1, []time.Duration{0, time.Millisecond * 200, time.Millisecond * 400}, nil},
		{"threefold burst: three immediate starts followed by a wait", 3, []time.Duration{0, 0, 0, 200 * time.Millisecond}, nil},
	}

	for _, item := range cases {
		synctest.Test(t, func(t *testing.T) {

			start := time.Now()
			actualStarts := make([]time.Duration, 0)

			baseTransport := roundTripFunc(func(req *http.Request) (*http.Response, error) {

				actualStarts = append(actualStarts, time.Since(start))
				return &http.Response{
					StatusCode: http.StatusOK,
					Body:       http.NoBody,
				}, nil

			})

			transport := rateLimitedTransport{
				base: baseTransport,
				limiter: rate.NewLimiter(
					rate.Every(200*time.Millisecond),
					item.burstCapacity,
				),
				admissionContext: context.Background(),
			}

			for range item.expectedStarts {

				/* when limiter.Wait blocks, synctest advances
				virtual time to the next available permission, no sleep needed */

				request, err := http.NewRequest(
					http.MethodGet, testUrl, nil)

				if err != nil {
					t.Fatal(err)
				}

				response, err := transport.RoundTrip(request)
				if !errors.Is(err, item.expectedError) {
					t.Errorf("%s: error mismatch: expected %v, got %v",
						item.name, item.expectedError, err)
				}

				if response == nil {
					t.Fatalf("%s: got nil response unexpectedly", item.name)
				}
				response.Body.Close()

			}

			if !slices.Equal(actualStarts, item.expectedStarts) {
				t.Errorf("%s: expected starts differ from actual starts: expected: %v, got %v",
					item.name, item.expectedStarts, actualStarts)
			}

		})
	}

}

func TestRoundTripCancelWhileWaiting(t *testing.T) {

	type RequestResult struct {
		response *http.Response
		err      error
	}

	cases := []struct {
		name            string
		cancelAdmission bool
	}{
		{"admission context cancellation", true},
		{"request context cancellation", false},
	}

	for _, item := range cases {

		synctest.Test(t, func(t *testing.T) {

			callsCount := 0
			buffer := make(chan (RequestResult), 1)
			tryReceive := func() (RequestResult, bool) {
				select {
				case got := <-buffer:
					return got, true
				default:
					return RequestResult{}, false
				}

			}

			r8Limiter := rate.NewLimiter(rate.Every(time.Minute*5), 1)
			if !r8Limiter.Allow() {
				t.Fatalf("%s: expected the initial token", item.name)
			}

			// Go automatically gives the field name Reader, taken from io.Reader
			body := &trackedBody{Reader: http.NoBody}

			admissionContext, cancelAdmission := context.WithCancel(context.Background())
			defer cancelAdmission()
			requestContext, cancelRequest := context.WithCancel(context.Background())
			defer cancelRequest()

			request, err := http.NewRequestWithContext(requestContext,
				http.MethodGet, testUrl, body)
			if err != nil {
				t.Fatalf("%s: failed to create a request: %v", item.name, err)
			}

			baseTransport := roundTripFunc(func(req *http.Request) (*http.Response, error) {

				callsCount++
				if req.Body != nil {
					req.Body.Close()
				}

				return &http.Response{
					StatusCode: http.StatusOK,
					Body:       http.NoBody,
				}, nil

			})

			transport := rateLimitedTransport{
				base:             baseTransport,
				limiter:          r8Limiter,
				admissionContext: admissionContext,
			}

			go func() {
				resp, err := transport.RoundTrip(request)
				buffer <- RequestResult{
					response: resp,
					err:      err,
				}
			}()

			synctest.Wait()

			if result, received := tryReceive(); received {
				t.Fatalf("%s: returned before cancellation: %+v", item.name, result)
			}

			if item.cancelAdmission {
				cancelAdmission()
			} else {
				cancelRequest()
			}

			synctest.Wait()

			result, received := tryReceive()

			if callsCount != 0 {
				t.Errorf("%s: expected zero base calls, got %v", item.name, callsCount)
			}

			if !received {
				t.Fatalf("%s: still blocked after cancellation", item.name)
			}
			if !errors.Is(result.err, context.Canceled) {
				t.Errorf("%s: expected cancellation, got %v",
					item.name, result.err)

			}

			if result.response != nil {
				t.Errorf("%s: expected nil response, got %v", item.name, result.response)
			}

			if !body.isClosed {
				t.Errorf("%s: request body wasn't closed", item.name)
			}

		})

	}

}
