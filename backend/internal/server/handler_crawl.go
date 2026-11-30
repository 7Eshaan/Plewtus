package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"time"

	"plewtus/internal/crawler"
	"plewtus/internal/extractor"
	"plewtus/internal/model"
)

// Crawl API defaults.
const (
	defaultCrawlWindow = 25
	maxCrawlWindow     = 100
	mapTimeout         = 25 * time.Second
	scrapeTimeout      = 25 * time.Second
)

// WithCrawler serves the crawl and map endpoints:
//
//	POST   /crawl       start a crawl job (202, charged as one request)
//	GET    /crawl/{id}  progress and pages (?skip=&limit=), not charged
//	DELETE /crawl/{id}  cancel a running crawl
//	POST   /map         list a site's URLs (charged as one request)
//	POST   /scrape      read one page whole (charged as one request)
//
// They share API keys, rate limits, and quotas with /search. A crawl's page
// limit is capped by the caller's tier: PLEWTUS_CRAWL_MAX_PAGES for pro keys,
// PLEWTUS_CRAWL_FREE_MAX_PAGES for everyone else.
func (s *Server) WithCrawler(c *crawler.Crawler, jobs *crawler.Jobs) *Server {
	s.crawler, s.crawlJobs = c, jobs
	s.mux.HandleFunc("POST /crawl", s.handleCrawlStart())
	s.mux.HandleFunc("GET /crawl/{id}", s.handleCrawlStatus())
	s.mux.HandleFunc("DELETE /crawl/{id}", s.handleCrawlCancel())
	s.mux.HandleFunc("POST /map", s.handleMap())
	s.mux.HandleFunc("POST /scrape", s.handleScrape())
	return s
}

// handleScrape reads one page whole: its Markdown (or text) and metadata.
func (s *Server) handleScrape() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.authenticate(w, r) {
			return
		}
		var req model.ScrapeRequest
		if !decodeBody(w, r, &req) {
			return
		}
		req.Normalize()
		if err := req.Validate(); err != nil {
			writeValidationError(w, err)
			return
		}
		start, err := crawler.StartURL(req.URL)
		if err != nil {
			writeValidationError(w, err)
			return
		}
		if _, ok := s.chargeUsage(w, r); !ok {
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), scrapeTimeout)
		defer cancel()
		page, err := s.crawler.Scrape(ctx, start.String(), extractor.ScrapeOptions{
			Markdown: req.Wants(model.FormatMarkdown),
			Text:     req.Wants(model.FormatText),
			MaxChars: req.MaxChars,
		})
		if err != nil {
			WriteJSON(w, http.StatusBadGateway, model.ErrorResponse{
				Error:   "scrape_failed",
				Message: "Could not read " + start.String() + ": " + extractor.DescribeError(err),
				Code:    http.StatusBadGateway,
			})
			return
		}
		if !req.Wants(model.FormatLinks) {
			page.Links = nil
		}
		WriteJSON(w, http.StatusOK, page)
	}
}

func (s *Server) handleCrawlStart() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.authenticate(w, r) {
			return
		}
		var req model.CrawlRequest
		if !decodeBody(w, r, &req) {
			return
		}
		req.Normalize(s.cfg.CrawlMaxPages)
		if err := req.Validate(); err != nil {
			writeValidationError(w, err)
			return
		}
		res, ok := s.chargeUsage(w, r)
		if !ok {
			return
		}
		owner := ""
		if res != nil {
			owner = res.Identity.Key
			if res.Identity.Tier != "pro" && req.Limit > s.cfg.CrawlFreeMaxPages {
				req.Limit = s.cfg.CrawlFreeMaxPages
			}
		}

		started, err := s.crawlJobs.Start(owner, req)
		switch {
		case err == nil:
		case errors.Is(err, crawler.ErrBusy):
			w.Header().Set("Retry-After", "30")
			WriteJSON(w, http.StatusServiceUnavailable, model.ErrorResponse{Error: "crawler_busy", Message: err.Error(), Code: http.StatusServiceUnavailable})
			return
		case errors.Is(err, crawler.ErrOwnerBusy):
			WriteJSON(w, http.StatusConflict, model.ErrorResponse{Error: "crawl_in_progress", Message: err.Error(), Code: http.StatusConflict})
			return
		default:
			writeValidationError(w, err)
			return
		}
		started.URL = "/crawl/" + started.ID
		w.Header().Set("Location", started.URL)
		WriteJSON(w, http.StatusAccepted, started)
	}
}

func (s *Server) handleCrawlStatus() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.authenticate(w, r) {
			return
		}
		skip, err := queryInt(r, "skip", 0)
		if err != nil || skip < 0 {
			writeValidationError(w, errors.New("skip must be a non-negative integer"))
			return
		}
		limit, err := queryInt(r, "limit", defaultCrawlWindow)
		if err != nil || limit < 0 {
			writeValidationError(w, errors.New("limit must be a non-negative integer"))
			return
		}
		if limit > maxCrawlWindow {
			limit = maxCrawlWindow
		}
		st, err := s.crawlJobs.Status(r.PathValue("id"), skip, limit)
		if err != nil {
			WriteJSON(w, http.StatusNotFound, model.ErrorResponse{Error: "not_found", Message: err.Error(), Code: http.StatusNotFound})
			return
		}
		WriteJSON(w, http.StatusOK, st)
	}
}

func (s *Server) handleCrawlCancel() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.authenticate(w, r) {
			return
		}
		st, err := s.crawlJobs.Cancel(r.PathValue("id"))
		if err != nil {
			WriteJSON(w, http.StatusNotFound, model.ErrorResponse{Error: "not_found", Message: err.Error(), Code: http.StatusNotFound})
			return
		}
		WriteJSON(w, http.StatusOK, st)
	}
}

func (s *Server) handleMap() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.authenticate(w, r) {
			return
		}
		var req model.MapRequest
		if !decodeBody(w, r, &req) {
			return
		}
		req.Normalize()
		if err := req.Validate(); err != nil {
			writeValidationError(w, err)
			return
		}
		if _, err := crawler.StartURL(req.URL); err != nil {
			writeValidationError(w, err)
			return
		}
		if _, ok := s.chargeUsage(w, r); !ok {
			return
		}
		start := time.Now()
		ctx, cancel := context.WithTimeout(r.Context(), mapTimeout)
		defer cancel()
		links, err := s.crawler.Map(ctx, &req)
		if err != nil {
			WriteJSON(w, http.StatusBadGateway, model.ErrorResponse{Error: "map_failed", Message: err.Error(), Code: http.StatusBadGateway})
			return
		}
		WriteJSON(w, http.StatusOK, model.MapResponse{URL: req.URL, Links: links, TookMs: time.Since(start).Milliseconds()})
	}
}

// authenticate rejects a request with a missing (when required) or unknown
// API key.
func (s *Server) authenticate(w http.ResponseWriter, r *http.Request) bool {
	if s.usageMgr == nil {
		return true
	}
	if err := s.usageMgr.Authenticate(r); err != nil {
		WriteJSON(w, http.StatusUnauthorized, model.ErrorResponse{Error: "unauthorized", Message: err.Error(), Code: http.StatusUnauthorized})
		return false
	}
	return true
}

// decodeBody reads one JSON value of at most 1 MiB into v.
func decodeBody(w http.ResponseWriter, r *http.Request, v any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	dec := json.NewDecoder(r.Body)
	if err := dec.Decode(v); err != nil {
		WriteJSON(w, http.StatusBadRequest, model.ErrorResponse{Error: "invalid_json", Message: "Malformed JSON payload: " + err.Error(), Code: http.StatusBadRequest})
		return false
	}
	var trailing any
	if err := dec.Decode(&trailing); err != io.EOF {
		WriteJSON(w, http.StatusBadRequest, model.ErrorResponse{Error: "invalid_json", Message: "Request body must contain exactly one JSON value.", Code: http.StatusBadRequest})
		return false
	}
	return true
}

func writeValidationError(w http.ResponseWriter, err error) {
	WriteJSON(w, http.StatusBadRequest, model.ErrorResponse{Error: "validation_error", Message: err.Error(), Code: http.StatusBadRequest})
}

func queryInt(r *http.Request, key string, def int) (int, error) {
	raw := r.URL.Query().Get(key)
	if raw == "" {
		return def, nil
	}
	return strconv.Atoi(raw)
}
