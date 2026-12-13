package web

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"golang.org/x/time/rate"
)

func TestFetcherInit(t *testing.T) {

	cases := []struct {
		name                string
		maxIdleConnsPerHost int
		maxIdleConns        int
		client              *http.Client
	}{
		{"icph: 12, ic: 100, no client", 12, 100, nil},
		{"icph: 200, ic:200,  client", 200, 200, nil},
	}

	for _, item := range cases {

		fetcher := Fetcher{}
		fetcher.Init(&FetcherConfig{
			Client:              item.client,
			MaxIdleConnsPerHost: item.maxIdleConnsPerHost,
		})
		t.Cleanup(fetcher.Cleanup)

		transp, ok := fetcher.client.Transport.(*http.Transport)
		if !ok {
			t.Fatalf("%s: failed to get *http.Transport", item.name)
		}

		if transp.MaxIdleConnsPerHost != item.maxIdleConnsPerHost {
			t.Errorf("%s: connection capacity per host differs: expected %v, got %v",
				item.name,
				item.maxIdleConnsPerHost,
				transp.MaxIdleConnsPerHost)
		}

		if transp.MaxIdleConns != item.maxIdleConns {
			t.Errorf("%s: total idle connection capacity: expected %v, got %v",
				item.name,
				item.maxIdleConns,
				transp.MaxIdleConns)
		}

		originalClient := fetcher.client
		fetcher.Init(nil)
		if fetcher.client != originalClient {
			t.Errorf("%s Init(nil) replaced the existing client", item.name)
		}

	}

	t.Run("supplied client with limiter", func(t *testing.T) {

		defaultTimeout := 3 * time.Second

		transport := &http.Transport{}
		suppliedClient := &http.Client{
			Transport: transport,
			Timeout:   defaultTimeout,
		}

		initialLimiter := rate.NewLimiter(rate.Every(200*time.Millisecond), 1)

		config := &FetcherConfig{
			Client:  suppliedClient,
			Limiter: initialLimiter,
		}
		fetcher := &Fetcher{}
		fetcher.Init(config)

		if suppliedClient.Transport != transport {
			t.Error("Init changed the supplied client's transport")
		}

		if fetcher.client == suppliedClient {
			t.Error("Init reused the supplied client")
		}

		if fetcher.client.Timeout != defaultTimeout {
			t.Errorf("Fetcher client timeout: expected %v, got %v",
				defaultTimeout, fetcher.client.Timeout)
		}

		if fetcher.ownsTransport {
			t.Error("Fetcher claims ownership of the supplied transport")
		}

		wrapper, ok := fetcher.client.Transport.(*rateLimitedTransport)
		if !ok {
			t.Fatalf("After first Init, transport has type %T, want *rateLimitedTransport",
				fetcher.client.Transport)
		}

		if wrapper.base != transport {
			t.Error("First wrapper does not use the supplied transport")
		}

		if wrapper.limiter != initialLimiter {
			t.Error("First wrapper does not use the initial limiter")
		}

		// second init
		newLimiter := rate.NewLimiter(rate.Every(200*time.Millisecond), 1)
		fetcher.Init(&FetcherConfig{Limiter: newLimiter})

		newWrapper, ok := fetcher.client.Transport.(*rateLimitedTransport)
		if !ok {
			t.Fatalf("After second Init, transport has type %T, want *rateLimitedTransport",
				fetcher.client.Transport)
		}

		if newWrapper.base != transport {
			t.Errorf("After second Init, wrapper base has type %T, want the original transport",
				newWrapper.base)
		}

		if newWrapper.limiter != newLimiter {
			t.Error("Second Init did not set the new limiter")
		}

		backedUpClient := fetcher.client
		backedUpClientTransport := fetcher.client.Transport

		fetcher.Init(nil)
		if fetcher.client != backedUpClient {
			t.Error("Init(nil) replaced the configured client")
		}

		if fetcher.client.Transport != backedUpClientTransport {
			t.Error("Init(nil) replaced the configured transport")
		}

	})

}

func TestFetcherCleanup(t *testing.T) {

	cases := []struct {
		name                string
		client              *http.Client
		ownsTransport       bool
		maxIdleConnsPerHost int
		expectedConnCount   int
		rateLimiter         *rate.Limiter
	}{
		{"injected_transport_no_limiter", &http.Client{
			Transport: http.DefaultTransport.(*http.Transport).Clone()}, false, 15, 1,
			nil},
		{"injected_transport_with_limiter", &http.Client{
			Transport: http.DefaultTransport.(*http.Transport).Clone()}, false, 15, 1,
			rate.NewLimiter(rate.Every(200*time.Millisecond), 3)},
		{"owns_transport_no_limiter", nil, true, 20, 1, nil},
		{"owns_transport_with_limiter", nil, true, 20, 1,
			rate.NewLimiter(rate.Every(200*time.Millisecond), 3)},
	}

	for _, item := range cases {

		var connectionsCount atomic.Int32
		ctx := context.Background()
		fetcher := Fetcher{}
		fetcher.Init(&FetcherConfig{
			Client:              item.client,
			MaxIdleConnsPerHost: item.maxIdleConnsPerHost,
			Limiter:             item.rateLimiter,
		})
		t.Cleanup(fetcher.Cleanup)

		if item.client != nil {
			t.Cleanup(item.client.CloseIdleConnections)
		}

		srv := httptest.NewUnstartedServer(http.HandlerFunc(
			func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set(ContentTypeFieldName, HtmlHeaderValue)
				w.Write([]byte("<p>Random</p>"))
			},
		))
		srv.Config.ConnState = func(_ net.Conn, state http.ConnState) {
			if state == http.StateNew {
				connectionsCount.Add(1)
			}
		}

		srv.Start()
		t.Cleanup(srv.Close)

		for range 2 {
			_, err := fetcher.Fetch(ctx, srv.URL)
			if err != nil {
				t.Fatalf("%s: failed to fetch data from %s", item.name, srv.URL)
			}
		}

		if got := connectionsCount.Load(); got != int32(item.expectedConnCount) {
			t.Fatalf("%s: before cleanup expected to get %d, but got %d connections",
				item.name, item.expectedConnCount, got)
		}

		fetcher.Cleanup()
		if _, err := fetcher.Fetch(ctx, srv.URL); err != nil {
			t.Fatalf("%s: failed to fetch after cleanup: %v",
				item.name, err)
		}

		expectedOpenedConnections := 1
		if item.ownsTransport {
			expectedOpenedConnections = 2
		}
		if got := connectionsCount.Load(); got != int32(expectedOpenedConnections) {
			t.Errorf("%s: idle connections mismatch after the cleanup, expected %d, got %d",
				item.name, expectedOpenedConnections, got)
		}

	}

}

func TestFetch(t *testing.T) {

	// unreachable server

	handler := func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}

	ctx := context.Background()
	failard := httptest.NewServer(http.HandlerFunc(handler))
	url := failard.URL
	failard.Close()

	fetcher := Fetcher{}
	page, err := fetcher.Fetch(ctx, url)
	if !errors.Is(err, ErrRequestFailed) {
		t.Errorf("server unreachable: unexpected error state: \"%v\", got \"%v\"",
			ErrRequestFailed, err)
	}

	// active server, various cases

	cases := []struct {
		name          string
		input         string
		outputURL     string
		expectedError error
	}{
		{"basic", "/ok", "/ok", nil},
		{"not found", "/notfound", "/notfound", ErrBadStatus},
		{"not HTML", "/json", "/json", ErrUnparsableHTML},
		{"redirect", "/redirect", "/ok", nil},
	}

	handler = func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ok":
			w.Header().Add("Content-Type", "text/html")
			w.Write([]byte(`<p><a class="c" href="/y">Y</a></p>`))
		case "/notfound":
			w.WriteHeader(http.StatusNotFound)
		case "/json":
			w.Header().Add("Content-Type", "application/json")
			w.Write([]byte(`{}`))
		case "/redirect":
			http.Redirect(w, r, "/ok", http.StatusFound)
		default:
		}

	}

	srv := httptest.NewServer(http.HandlerFunc(handler))
	defer srv.Close()

	for _, item := range cases {

		page, err = fetcher.Fetch(ctx, srv.URL+item.input)
		if !errors.Is(err, item.expectedError) {
			t.Errorf("%s: unexpected error, expected \"%v\", got \"%v\"",
				item.name, item.expectedError, err)
		}

		if page != nil && err != nil {
			t.Errorf("%s: error on fetching the page %v", item.name, err)
		}

		if page == nil {
			if err == nil {
				t.Errorf("%s: failed to get the page, returned nil", item.name)
			}
			continue
		}

		if err == nil && page.URL != srv.URL+item.outputURL {
			t.Errorf("%s: unexpected output URL, expected \"%v\", got \"%v\"",
				item.name, item.outputURL, page.URL)
		}

	}

}

func TestFetcherRateLimiting(t *testing.T) {

	synctest.Test(t, func(t *testing.T) {

		fetcherCallsCount := 3
		start := time.Now()
		starts := make(chan time.Duration, fetcherCallsCount)
		results := make(chan error, fetcherCallsCount)

		fakeTransport := roundTripFunc(func(request *http.Request) (*http.Response, error) {

			starts <- time.Since(start)

			header := make(http.Header)
			header.Set(ContentTypeFieldName, HtmlHeaderValue)

			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     header,
				Body:       http.NoBody,
				Request:    request,
			}, nil

		})

		fetcherConfig := FetcherConfig{
			Client: &http.Client{
				Transport: fakeTransport,
			},
			Limiter:          rate.NewLimiter(rate.Every(time.Millisecond*200), 1),
			AdmissionContext: context.Background(),
		}

		fetcher := Fetcher{}
		fetcher.Init(&fetcherConfig)

		for range fetcherCallsCount {
			go func() {

				_, err := fetcher.Fetch(context.Background(), testUrl)
				results <- err

			}()

		}

		for range fetcherCallsCount {
			if err := <-results; err != nil {
				t.Errorf("Fetch failed: %v", err)
			}
		}

		if len(starts) != fetcherCallsCount {
			t.Fatalf("recorded starts mismatch - expected : %v, got: %v",
				fetcherCallsCount, len(starts))
		}

		actualStarts := make([]time.Duration, 0, fetcherCallsCount)

		for range fetcherCallsCount {
			actualStarts = append(actualStarts, <-starts)
		}

		expectedStarts := []time.Duration{
			0,
			200 * time.Millisecond,
			400 * time.Millisecond,
		}

		if !slices.Equal(actualStarts, expectedStarts) {
			t.Errorf("start times mismatch: expected %v, got %v", expectedStarts, actualStarts)
		}

	})

}

func TestRoundTripAdmissionCancellationAfterDelegation(t *testing.T) {

	/*
		Request reaches the underlying transport
		→ cancel admission
		→ active request stays running
		→ cancel the request’s own context
		→ active request returns context.Canceled */

	synctest.Test(t, func(t *testing.T) {

		admissionCtx, cancelAdmission := context.WithCancel(context.Background())
		defer cancelAdmission()
		requestCtx, cancelRequest := context.WithCancel(context.Background())
		defer cancelRequest()

		r8Limiter := rate.NewLimiter(rate.Every(time.Millisecond*200), 1)

		started := make(chan context.Context, 1)
		results := make(chan error, 1)

		fakeTransport := roundTripFunc(func(request *http.Request) (*http.Response, error) {
			started <- request.Context()
			<-request.Context().Done()
			return nil, request.Context().Err()
		})

		request, err := http.NewRequestWithContext(
			requestCtx, http.MethodGet, testUrl, nil,
		)

		if err != nil {
			t.Fatal(err)
		}

		transport := rateLimitedTransport{
			base:             fakeTransport,
			limiter:          r8Limiter,
			admissionContext: admissionCtx,
		}

		go func() {
			_, err := transport.RoundTrip(request)
			results <- err
		}()

		delegatedCtx := <-started
		cancelAdmission()
		synctest.Wait()
		if err := delegatedCtx.Err(); err != nil {
			t.Errorf("admission cancellation affected active request: %v", err)
		}

		select {
		case err := <-results:
			t.Fatalf("request returned after admission cancellation: %v", err)
		default:
		}

		cancelRequest()
		synctest.Wait()

		select {
		case err := <-results:
			if !errors.Is(err, context.Canceled) {
				t.Errorf("expected request cancellation, got %v", err)
			}
		default:
			t.Fatal("request failed to return after request cancellation")
		}

	})

}
