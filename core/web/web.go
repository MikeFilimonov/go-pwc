package web

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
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
		f.client = config.Client
		f.ownsTransport = false
		return
	}

	// create a new client only when the one is missing
	if f.client != nil {
		return
	}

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
