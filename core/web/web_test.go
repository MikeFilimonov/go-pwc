package web

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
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
			t.Errorf("%s: connection capacity per host differs: expected %v, got %v",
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

}

func TestFetcherCleanup(t *testing.T) {

	cases := []struct {
		name                string
		client              *http.Client
		ownsTransport       bool
		maxIdleConnsPerHost int
		expectedConnCount   int
	}{
		{"injected_transport", &http.Client{
			Transport: http.DefaultTransport.(*http.Transport).Clone()}, false, 15, 1},
		{"owns_transport", nil, true, 20, 1},
	}

	for _, item := range cases {

		var connectionsCount atomic.Int32
		ctx := context.Background()
		fetcher := Fetcher{}
		fetcher.Init(&FetcherConfig{
			Client:              item.client,
			MaxIdleConnsPerHost: item.maxIdleConnsPerHost,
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
