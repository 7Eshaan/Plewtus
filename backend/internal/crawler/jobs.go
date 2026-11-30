package crawler

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"log/slog"
	"sort"
	"sync"
	"time"

	"plewtus/internal/model"
)

// Job errors.
var (
	ErrBusy          = errors.New("the crawler is busy with other crawls; retry in a minute")
	ErrOwnerBusy     = errors.New("you already have a crawl running; wait for it to finish or cancel it")
	ErrJobNotFound   = errors.New("crawl not found; it may have expired")
	errCrawlTimedOut = "the crawl reached its time limit; these are the pages finished before it"
)

// maxStoredJobs bounds the finished jobs kept in memory.
const maxStoredJobs = 100

// JobOptions configures Jobs.
type JobOptions struct {
	// MaxRunning bounds crawls running at once (default 2).
	MaxRunning int
	// Timeout bounds one crawl (default 10 minutes).
	Timeout time.Duration
	// TTL is how long a finished crawl stays retrievable (default 1 hour).
	TTL    time.Duration
	Logger *slog.Logger
}

// Jobs runs crawls in the background and keeps their results in memory for
// a while; a restart loses them.
type Jobs struct {
	crawler    *Crawler
	maxRunning int
	timeout    time.Duration
	ttl        time.Duration
	logger     *slog.Logger

	mu      sync.Mutex
	jobs    map[string]*job
	running int
}

type job struct {
	id    string
	owner string
	url   string
	limit int

	mu         sync.Mutex
	status     string
	err        string
	created    time.Time
	finished   time.Time
	pages      []model.ScrapedPage
	failed     int
	discovered int
	cancel     context.CancelFunc
}

// NewJobs returns a job runner for c.
func NewJobs(c *Crawler, opts JobOptions) *Jobs {
	j := &Jobs{
		crawler:    c,
		maxRunning: opts.MaxRunning,
		timeout:    opts.Timeout,
		ttl:        opts.TTL,
		logger:     opts.Logger,
		jobs:       map[string]*job{},
	}
	if j.maxRunning <= 0 {
		j.maxRunning = 2
	}
	if j.timeout <= 0 {
		j.timeout = 10 * time.Minute
	}
	if j.ttl <= 0 {
		j.ttl = time.Hour
	}
	if j.logger == nil {
		j.logger = slog.Default()
	}
	return j
}

// Start checks req's URL and starts crawling it in the background. owner
// identifies the caller; each owner may run one crawl at a time.
func (j *Jobs) Start(owner string, req model.CrawlRequest) (*model.CrawlStarted, error) {
	start, err := StartURL(req.URL)
	if err != nil {
		return nil, err
	}
	req.URL = start.String()

	j.mu.Lock()
	j.sweepLocked(time.Now())
	if j.running >= j.maxRunning {
		j.mu.Unlock()
		return nil, ErrBusy
	}
	if owner != "" {
		for _, other := range j.jobs {
			if other.owner == owner && other.state() == model.CrawlStatusScraping {
				j.mu.Unlock()
				return nil, ErrOwnerBusy
			}
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), j.timeout)
	jb := &job{
		id:      newJobID(),
		owner:   owner,
		url:     req.URL,
		limit:   req.Limit,
		status:  model.CrawlStatusScraping,
		created: time.Now(),
		cancel:  cancel,
	}
	j.jobs[jb.id] = jb
	j.running++
	j.mu.Unlock()

	go j.run(ctx, jb, req)
	return &model.CrawlStarted{ID: jb.id, Status: model.CrawlStatusScraping, Limit: req.Limit}, nil
}

func (j *Jobs) run(ctx context.Context, jb *job, req model.CrawlRequest) {
	defer func() {
		if p := recover(); p != nil {
			j.logger.Error("crawl panicked", slog.String("id", jb.id), slog.Any("panic", p))
			jb.finish(model.CrawlStatusFailed, "internal error")
		}
		jb.cancel()
		j.mu.Lock()
		j.running--
		j.mu.Unlock()
	}()

	started := time.Now()
	err := j.crawler.Crawl(ctx, &req, func(p model.ScrapedPage) {
		jb.mu.Lock()
		jb.pages = append(jb.pages, p)
		if p.Error != "" {
			jb.failed++
		}
		jb.mu.Unlock()
	}, func(n int) {
		jb.mu.Lock()
		jb.discovered = n
		jb.mu.Unlock()
	})

	switch {
	case err == nil:
		jb.finish(model.CrawlStatusCompleted, "")
	case errors.Is(err, context.Canceled):
		jb.finish(model.CrawlStatusCancelled, "")
	case errors.Is(err, context.DeadlineExceeded):
		jb.finish(model.CrawlStatusCompleted, errCrawlTimedOut)
	default:
		jb.finish(model.CrawlStatusFailed, err.Error())
	}
	jb.mu.Lock()
	pages, status := len(jb.pages), jb.status
	jb.mu.Unlock()
	j.logger.Info("crawl finished", slog.String("id", jb.id), slog.String("url", jb.url),
		slog.String("status", status), slog.Int("pages", pages), slog.Duration("took", time.Since(started)))
}

// Status returns a job's progress and up to limit of its pages from skip.
func (j *Jobs) Status(id string, skip, limit int) (*model.CrawlStatus, error) {
	jb := j.get(id)
	if jb == nil {
		return nil, ErrJobNotFound
	}
	return jb.snapshot(skip, limit, j.ttl), nil
}

// Cancel stops a running job; its finished pages stay retrievable.
func (j *Jobs) Cancel(id string) (*model.CrawlStatus, error) {
	jb := j.get(id)
	if jb == nil {
		return nil, ErrJobNotFound
	}
	jb.cancel()
	return jb.snapshot(0, 0, j.ttl), nil
}

// Close cancels every running crawl.
func (j *Jobs) Close() {
	j.mu.Lock()
	defer j.mu.Unlock()
	for _, jb := range j.jobs {
		jb.cancel()
	}
}

func (j *Jobs) get(id string) *job {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.sweepLocked(time.Now())
	return j.jobs[id]
}

// sweepLocked drops expired jobs, then the oldest finished ones beyond
// maxStoredJobs.
func (j *Jobs) sweepLocked(now time.Time) {
	var finished []*job
	for id, jb := range j.jobs {
		jb.mu.Lock()
		done, end := jb.status != model.CrawlStatusScraping, jb.finished
		jb.mu.Unlock()
		if !done {
			continue
		}
		if now.Sub(end) > j.ttl {
			delete(j.jobs, id)
			continue
		}
		finished = append(finished, jb)
	}
	if extra := len(j.jobs) - maxStoredJobs; extra > 0 {
		sort.Slice(finished, func(a, b int) bool { return finished[a].finishedAt().Before(finished[b].finishedAt()) })
		for i := 0; i < extra && i < len(finished); i++ {
			delete(j.jobs, finished[i].id)
		}
	}
}

func (jb *job) state() string {
	jb.mu.Lock()
	defer jb.mu.Unlock()
	return jb.status
}

func (jb *job) finishedAt() time.Time {
	jb.mu.Lock()
	defer jb.mu.Unlock()
	return jb.finished
}

func (jb *job) finish(status, msg string) {
	jb.mu.Lock()
	defer jb.mu.Unlock()
	if jb.status != model.CrawlStatusScraping {
		return
	}
	jb.status, jb.err, jb.finished = status, msg, time.Now()
}

func (jb *job) snapshot(skip, limit int, ttl time.Duration) *model.CrawlStatus {
	jb.mu.Lock()
	defer jb.mu.Unlock()
	st := &model.CrawlStatus{
		ID:         jb.id,
		Status:     jb.status,
		URL:        jb.url,
		Limit:      jb.limit,
		Completed:  len(jb.pages),
		Failed:     jb.failed,
		Discovered: jb.discovered,
		CreatedAt:  jb.created.UTC().Format(time.RFC3339),
		Error:      jb.err,
		Data:       []model.ScrapedPage{},
	}
	if !jb.finished.IsZero() {
		st.FinishedAt = jb.finished.UTC().Format(time.RFC3339)
		st.ExpiresAt = jb.finished.Add(ttl).UTC().Format(time.RFC3339)
	}
	if skip < 0 {
		skip = 0
	}
	if skip < len(jb.pages) && limit > 0 {
		end := skip + limit
		if end > len(jb.pages) {
			end = len(jb.pages)
		}
		st.Data = append(st.Data, jb.pages[skip:end]...)
		if end < len(jb.pages) {
			next := end
			st.Next = &next
		}
	}
	return st
}

func newJobID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
