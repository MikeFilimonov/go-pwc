package web

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"golang.org/x/time/rate"
)

const (
	DefaultFetcherTimeout = 10 * time.Second
	ContentTypeFieldName  = "content-type"
	HtmlHeaderValue       = "text/html"
)

var (
	ErrBadStatus      = errors.New("bad response")
	ErrRequestFailed  = errors.New("request failed")
	ErrUnparsableHTML = errors.New("not a parseble HTML")
)

type Fetcher struct {
	timeout       time.Duration
	client        *http.Client
	ownsTransport bool // remembers who is responsible for cleanup
}

type Page struct {
	URL  string
	Body []byte
}

type FetcherConfig struct {
	Client              *http.Client
	MaxIdleConnsPerHost int
	Limiter             *rate.Limiter
	AdmissionContext    context.Context
}

func (f *Fetcher) Cleanup() {
	if f.ownsTransport && f.client != nil {
		f.client.CloseIdleConnections()
	}
}

func (f *Fetcher) Init(config *FetcherConfig) {

	if f.timeout == 0 {
		f.timeout = DefaultFetcherTimeout
	}

	configExists := config != nil

	if configExists && config.Client != nil {

		// specifying rate-limiting adapter

		f.client = config.Client
		f.ownsTransport = false
	} else if f.client == nil {

		//own client to add more idle connections to boost efficiency
		transport := http.DefaultTransport.(*http.Transport).Clone()
		if configExists && config.MaxIdleConnsPerHost > transport.MaxIdleConnsPerHost {
			transport.MaxIdleConnsPerHost = config.MaxIdleConnsPerHost
		}

		if transport.MaxIdleConns < transport.MaxIdleConnsPerHost {
			transport.MaxIdleConns = transport.MaxIdleConnsPerHost
		}

		f.client = &http.Client{
			Timeout:   f.timeout,
			Transport: transport,
		}
		f.ownsTransport = true
	}

	if configExists && config.Limiter != nil {

		clientCopy := *f.client
		base := clientCopy.Transport
		if base == nil {
			base = http.DefaultTransport
		}
		//prevents putting another rate limiter around an existing one when Init is called again with a limiter
		if wrapped, ok := base.(*rateLimitedTransport); ok {
			base = wrapped.base
		}

		admissionCtx := config.AdmissionContext
		if admissionCtx == nil {
			admissionCtx = context.Background()
		}

		clientCopy.Transport = &rateLimitedTransport{
			base:             base,
			limiter:          config.Limiter,
			admissionContext: admissionCtx,
		}

		f.client = &clientCopy

	}

}

func (f *Fetcher) Fetch(ctx context.Context, url string) (*Page, error) {

	f.Init(nil)
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrRequestFailed, err)
	}
	resp, err := f.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrRequestFailed, err)
	}

	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%w: %d", ErrBadStatus, resp.StatusCode)
	}

	hdrValue := strings.ToLower(resp.Header.Get(ContentTypeFieldName))
	if !strings.HasPrefix(hdrValue, HtmlHeaderValue) {
		return nil, ErrUnparsableHTML
	}

	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf(" failed to read the page : %w", err)
	}

	return &Page{URL: resp.Request.URL.String(), Body: data}, nil

}
