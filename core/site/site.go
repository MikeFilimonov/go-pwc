package site

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/MikeFilimonov/go-pwc/core/links"
	"github.com/MikeFilimonov/go-pwc/core/pages"
	"github.com/MikeFilimonov/go-pwc/core/web"
	"golang.org/x/time/rate"
)

const (
	initialLevel         = 0
	workerLimitByDefault = 9
)

type Crawler struct {
	buffer             pages.Buffer
	maxDepth           int
	startURL           string
	seenSet            pages.PagesSeen
	stats              pages.Stats
	timeout            time.Duration
	fetcher            web.Fetcher
	mtx                sync.Mutex
	ratelimitingParams RateLimitingParams
}

type RateLimitingParams struct {
	RequestInterval time.Duration
	BurstCapacity   int
}

func Crawl(ctx context.Context, input string, maxDepth int, shutdownTimeout time.Duration, rateLimitingConfig RateLimitingParams) (*pages.Stats, error) {

	if rateLimitingConfig.RequestInterval <= 0 || rateLimitingConfig.BurstCapacity <= 0 {
		return nil, fmt.Errorf("request interval and burst capacity should be greater than zero")
	}

	crawler := Crawler{
		buffer:             pages.Buffer{},
		maxDepth:           maxDepth,
		timeout:            shutdownTimeout,
		startURL:           input,
		seenSet:            pages.PagesSeen{},
		stats:              pages.Stats{},
		fetcher:            web.Fetcher{},
		ratelimitingParams: rateLimitingConfig,
	}

	return crawler.crawl(ctx, workerLimitByDefault)

}

func (crawler *Crawler) crawl(ctx context.Context, workerLimit int) (*pages.Stats, error) {

	if workerLimit <= 0 {
		workerLimit = workerLimitByDefault
	}

	completed := make(chan (struct{}))
	graceDuration := crawler.timeout

	requestCtx := context.WithoutCancel(ctx)
	cancellationContext, cancelFunc := context.WithCancel(requestCtx)
	defer cancelFunc()
	source := make(chan (pages.Item))
	var workerTracker sync.WaitGroup

	jobCompletions := make(chan struct{}, workerLimit)

	var rateLimiter *rate.Limiter
	params := crawler.ratelimitingParams
	if params.BurstCapacity > 0 && params.RequestInterval > 0 {
		rateLimiter = rate.NewLimiter(
			rate.Every(params.RequestInterval),
			params.BurstCapacity,
		)
	}

	crawler.handleURL(crawler.startURL, crawler.startURL, initialLevel)
	crawler.fetcher.Init(&web.FetcherConfig{
		MaxIdleConnsPerHost: workerLimit,
		Limiter:             rateLimiter,
		AdmissionContext:    ctx,
	})

	workerTracker.Go(func() {
		watcher(ctx, completed, graceDuration, cancelFunc)
	})

	for range workerLimit {

		workerTracker.Go(func() {

			for page := range source {

				if ctx.Err() == nil {
					crawler.processPage(cancellationContext, &page)
				}
				jobCompletions <- struct{}{}
			}
		})

	}

	scheduleJobs(ctx, crawler, source, jobCompletions)
	close(source)
	close(completed)
	workerTracker.Wait()
	crawler.fetcher.Cleanup()
	// cleanup after a graceful shutdown termination
	crawler.buffer = pages.Buffer{}
	crawler.stats.LinksFound = crawler.seenSet.Len()

	return &crawler.stats, ctx.Err()

}

// handleURL resolves, filters and enqueues one link found on a page
func (c *Crawler) handleURL(baseURL, href string, parentLevel int) {

	completed, err := links.Complete(baseURL, href)
	if err != nil {
		return
	}

	normalized := links.Normalize(completed)
	if len(normalized) == 0 {
		return
	}
	isFromSameDomain, err := links.IsFromSameZone(c.startURL, normalized)
	if err != nil || !isFromSameDomain {
		return
	}

	c.mtx.Lock()
	defer c.mtx.Unlock()
	if c.seenSet.Has(normalized) {
		return
	}

	c.seenSet.Add(normalized)
	item := pages.Item{URL: normalized, Level: parentLevel + 1}
	c.buffer.Enqueue(item)

}

func watcher(stopContext context.Context, completed <-chan struct{}, graceTimeout time.Duration, cancelCallback context.CancelFunc) {

	select {
	case <-completed:
		return
		//no default needed, waiting is intentional
	case <-stopContext.Done():
	}

	timer := time.NewTimer(graceTimeout)
	defer timer.Stop()

	select {
	case <-completed:
		return
	case <-timer.C:
		cancelCallback()
	}

}

func scheduleJobs(ctx context.Context, crawler *Crawler, source chan (pages.Item), jobCompletions chan (struct{})) {

	unfinishedJobsCount := 0
	for {

		var next pages.Item
		var jobsToWorkers chan<- pages.Item

		crawler.mtx.Lock()
		hasQueuedJobs := len(crawler.buffer.Items) > 0
		if hasQueuedJobs {
			next = crawler.buffer.Items[0]
			jobsToWorkers = source
		}
		crawler.mtx.Unlock()

		if unfinishedJobsCount == 0 && !hasQueuedJobs {
			return
		}

		select {
		case jobsToWorkers <- next:

			crawler.mtx.Lock()
			crawler.buffer.Dequeue()
			crawler.mtx.Unlock()
			unfinishedJobsCount++

		case <-jobCompletions:

			unfinishedJobsCount--

		case <-ctx.Done():

			for unfinishedJobsCount > 0 {

				<-jobCompletions
				unfinishedJobsCount--

			}
			return

		}

	}

}
