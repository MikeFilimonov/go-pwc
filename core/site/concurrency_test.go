package site

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/MikeFilimonov/go-pwc/core/pages"
	"github.com/MikeFilimonov/go-pwc/core/web"
)

const timeout = 5 * time.Second

func TestCrawlConcurrentRequests(t *testing.T) {

	metasite := map[string]string{
		"http://it.works/main": `<p>
			<a class="c" href="/main/a.html">A</a>
			<a class="c" href="/main/b.html">B</a>
		</p>`,
		"http://it.works/main/a.html": `<p>
			<a class="c" href="http://it.works/main/a.html">A</a>
		</p>`,
		"http://it.works/main/b.html": `<p>
			<a class="c" href="http://it.works/main/b.html">B</a>
			<a class="c" href="/main/b/c.html">C</a>		
		</p>`,
		"http://it.works/main/b/c.html": `<p>
			<a class="c" href="http://it.works/main/b/c.html">C</a>	
		</p>`,
	}

	cases := []struct {
		name           string
		maxDepth       int
		input          string
		metasite       map[string]string
		stats          pages.Stats
		expectedUrls   []string
		workerLimit    int
		urlsInProgress []string
	}{
		{"one_level_deep", 2, "http://it.works/main",
			metasite, pages.Stats{LinksFound: 0, PageCount: 0, TotalBytes: 0},
			[]string{
				"/main",
				"/main/a.html",
				"/main/b.html"}, 2, []string{"/main/a.html", "/main/b.html"}},
		{"waiting for C before A", 3, "http://it.works/main",
			metasite, pages.Stats{LinksFound: 0, PageCount: 0, TotalBytes: 0},
			[]string{
				"/main",
				"/main/a.html",
				"/main/b.html",
				"/main/b/c.html"}, 2, []string{"/main/a.html"}},
	}

	for _, item := range cases {

		t.Run(item.name, func(t *testing.T) {

			seenSet := make(map[string]struct{})
			release := make(chan struct{})
			arrivals := make(chan string, 2)
			crawlery := make(chan struct{})
			stats := &pages.Stats{}
			var failure error

			item.stats.PageCount = len(item.expectedUrls)
			item.stats.LinksFound = len(item.expectedUrls)
			item.stats.TotalBytes = totalBytes(t, item.expectedUrls, item.input, item.metasite)

			pendingChildren, children := make(map[string]struct{}), make(map[string]struct{})

			parsedInput, err := url.Parse(item.input)
			if err != nil {
				t.Fatalf("error parsing root url(%s): %v", item.input, err)
			}
			for _, path := range item.expectedUrls {
				if path != parsedInput.Path {
					pendingChildren[path] = struct{}{}
					children[path] = struct{}{}
				}
			}

			var singletone sync.Once
			ctx := context.Background()
			handler := handler(t, item.input, item.expectedUrls, item.metasite, seenSet)

			wrapper := func(w http.ResponseWriter, r *http.Request) {

				// handling children only
				if _, found := children[r.URL.Path]; found {

					select {
					case arrivals <- r.URL.Path:
					case <-release:
						//Allow cleanup to interrupt a blocked arrival notification
					}
					if slices.Contains(item.urlsInProgress, r.URL.Path) {
						<-release
					}

				}

				handler(w, r)
			}

			srv := httptest.NewServer(http.HandlerFunc(wrapper))
			defer func() {
				releaseDescendants(&singletone, release)
				srv.Close()
				select {
				case <-crawlery:
				case <-time.After(timeout):
					t.Fatalf("crawl failed to complete in %v", timeout)
				}
			}()
			destination := srv.Listener.Addr().String()

			// no ip support results into manual mapping for pseudo-dns
			transport := &http.Transport{
				DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {

					dailer := net.Dialer{}
					return dailer.DialContext(ctx, network, destination)

				},
			}

			defer transport.CloseIdleConnections()

			config := web.FetcherConfig{
				Client: &http.Client{
					Timeout:   web.DefaultFetcherTimeout,
					Transport: transport,
				},
				MaxIdleConnsPerHost: 2,
			}

			crawler := Crawler{
				buffer:   pages.Buffer{},
				maxDepth: item.maxDepth,
				startURL: item.input,
				seenSet:  pages.PagesSeen{},
				stats:    pages.Stats{},
				fetcher:  web.Fetcher{},
			}

			crawler.fetcher.Init(&config)

			timer := time.After(timeout)

			go func() {
				stats, failure = crawler.crawl(ctx, item.workerLimit)
				close(crawlery)
			}()

			for len(pendingChildren) > 0 {
				select {
				case path := <-arrivals:
					delete(pendingChildren, path)
				case <-timer:
					t.Fatalf("children requests failed to arrive in %v", timeout)

				}
			}

			releaseDescendants(&singletone, release)

			select {
			case <-crawlery:

				if failure != nil {
					t.Fatalf("unexpected error: %v", failure)
				}
				detectCrawlErrors(t, stats, item.stats)

			case <-time.After(timeout):
				t.Fatalf("crawl failed to finish after releasing handlers during %v", timeout)

			}

		})

	}

}

func TestScheduleJobsCancellation(t *testing.T) {

	synctest.Test(t, func(t *testing.T) {

		buffer := make([]pages.Item, 2)
		page0 := pages.Item{URL: "http://it.works/main/a.html", Level: 1}
		page1 := pages.Item{URL: "http://it.works/main/b.html", Level: 1}
		buffer[0] = page0
		buffer[1] = page1

		ctx, cancel_ctx := context.WithCancel(context.Background())
		defer cancel_ctx()

		source := make(chan (pages.Item))

		// channel representing worker
		jobCompletion := make(chan (struct{}), 1)

		// helps observing when scheduling returns
		schedulerDone := make(chan (struct{}))

		crawler := Crawler{
			buffer: pages.Buffer{Items: buffer},
		}

		go func() {
			scheduleJobs(ctx, &crawler, source, jobCompletion)
			close(schedulerDone)
		}()

		// unfinished job case

		received := <-source
		cancel_ctx()
		synctest.Wait()

		select {
		case <-schedulerDone:
			t.Fatal("scheduler returned before the dispatched job completed")
		default:
		}

		// simulating the worker finishing the accepted job
		jobCompletion <- struct{}{}
		synctest.Wait()

		// check if scheduler has returned

		select {
		case <-schedulerDone:
		default:
			t.Fatal("scheduler hasn't returned after the dispatched job completion")
		}

		if received != page0 {
			t.Errorf("dispatched page: expected %+v, got %+v",
				page0, received)
		}

		if len(crawler.buffer.Items) != 1 {
			t.Fatalf("queued pages: expected 1, got %d", len(crawler.buffer.Items))
		}

		if crawler.buffer.Items[0] != page1 {
			t.Errorf("remaining page mismatch: expected %+v, got %+v",
				page1, crawler.buffer.Items[0])
		}

	})

}

func releaseDescendants(singletone *sync.Once, output chan<- struct{}) {

	singletone.Do(func() {
		close(output)
	})
}
