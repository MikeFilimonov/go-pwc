package site

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MikeFilimonov/go-pwc/core/links"
	"github.com/MikeFilimonov/go-pwc/core/pages"
	"github.com/MikeFilimonov/go-pwc/core/web"
)

func BenchmarkCrawl(b *testing.B) {

	bmarks := []struct {
		name                string
		childrenCount       int
		delay               time.Duration
		maxIdleConnsPerhost int
		workerCount         int
	}{
		//ic = idle connections
		{"small, fast, 2ic", 2, 0, 2, 4},
		{"wide, fast, 12ic", 36, 0, 12, 4},
		{"wide, waiting 2ic", 36, 10 * time.Millisecond, 2, 12},
		{"wide, waiting, 12ic", 36, 10 * time.Millisecond, 12, 12},
		{"wide, fast, 2ic", 36, 0, 2, 2},
	}

	for _, bmark := range bmarks {

		b.Run(bmark.name, func(b *testing.B) {

			childrenCount := bmark.childrenCount
			metasite, paths := metasite(childrenCount)

			setup := struct {
				maxDepth     int
				input        string
				metasite     map[string]string
				stats        pages.Stats
				expectedUrls []string
			}{2, "http://it.works/main",
				metasite, pages.Stats{LinksFound: 0, PageCount: 0, TotalBytes: 0},
				paths}

			stats := pages.Stats{
				LinksFound: len(setup.expectedUrls),
				TotalBytes: totalBytes(b, setup.expectedUrls, setup.input, metasite),
				PageCount:  len(setup.expectedUrls),
			}

			handler := func(w http.ResponseWriter, r *http.Request) {

				fullURL, err := links.Complete(setup.input, r.URL.Path)
				if err != nil {
					http.NotFound(w, r)
					return
				}
				data, found := metasite[fullURL.String()]

				if !found {
					http.NotFound(w, r)
					return
				}

				// simulating busy server work
				time.Sleep(time.Duration(bmark.delay))

				w.Header().Add(web.ContentTypeFieldName, web.HtmlHeaderValue)
				w.Write([]byte(data))
			}

			srv := httptest.NewServer(http.HandlerFunc(handler))
			destination := srv.Listener.Addr().String()

			b.Cleanup(func() {
				srv.Close()
			})

			bmarks := []struct {
				name        string
				workerLimit int
			}{
				{name: "single", workerLimit: 1},
				{name: "duo", workerLimit: 2},
				{name: "four-pack", workerLimit: 4},
				{name: "dozen", workerLimit: 12},
			}

			for _, item := range bmarks {

				b.Run(item.name, func(b *testing.B) {

					b.ReportAllocs()
					var dialContexCounter atomic.Int64

					// no ip support results into manual mapping for pseudo-dns
					transport := &http.Transport{
						// check if idle connection pool reduces allocations, dialing, elapsed time
						MaxIdleConnsPerHost: bmark.maxIdleConnsPerhost,
						DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {

							dialContexCounter.Add(1)
							dailer := net.Dialer{}
							return dailer.DialContext(ctx, network, destination)

						},
					}

					config := web.FetcherConfig{
						Client: &http.Client{
							Timeout:   web.DefaultFetcherTimeout,
							Transport: transport,
						},
						MaxIdleConnsPerHost: 2}

					b.Cleanup(func() {
						transport.CloseIdleConnections()
					})

					for b.Loop() {

						crawler := Crawler{
							buffer:   pages.Buffer{},
							maxDepth: setup.maxDepth,
							startURL: setup.input,
							seenSet:  pages.PagesSeen{},
							stats:    pages.Stats{},
							fetcher:  web.Fetcher{},
						}

						crawler.fetcher.Init(&config)
						ctx := context.Background()
						results, err := crawler.crawl(ctx, item.workerLimit)

						if err != nil {
							b.Fatalf("unexpected error: %v", err)
						} else {
							detectCrawlErrors(b, results, stats)
						}

					}

					b.ReportMetric(float64(dialContexCounter.Load())/float64((b.N)), "dial/op")

				})

			}
		})

	}

}

func metasite(childrenCount int) (map[string]string, []string) {

	baseUrl := "http://it.works"
	basePath := "/main"
	bodySample := `<p>Generic</p>`
	bodies := make(map[string]string)

	paths := make([]string, 0, childrenCount+1)
	paths = append(paths, basePath)

	var rootHTML strings.Builder
	rootHTML.WriteString(`<p>`)

	for v := range childrenCount {

		newPath := fmt.Sprintf("/main/page-%s.html", strconv.Itoa(v))
		fmt.Fprintf(&rootHTML, `<a href="%s">Generic</a>`, newPath)
		bodies[fmt.Sprintf("%s%s", baseUrl, newPath)] = bodySample
		paths = append(paths, newPath)

	}
	rootHTML.WriteString(`</p>`)
	bodies[fmt.Sprintf("%s%s", baseUrl, basePath)] = rootHTML.String()

	return bodies, paths

}
