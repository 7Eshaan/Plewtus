package crawler

import (
	"bufio"
	"bytes"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// robots holds the robots.txt rules that apply to this crawler.
type robots struct {
	rules    []robotsRule
	delay    time.Duration
	sitemaps []string
}

type robotsRule struct {
	allow   bool
	pattern string
}

// allowAll is used when a site has no robots.txt or it cannot be read.
var allowAll = &robots{}

// parseRobots reads robots.txt (RFC 9309). It keeps the rules of the group
// naming agent (matched case-insensitively as a substring of the group's
// user-agent token), or else of the "*" group, plus every Sitemap line.
func parseRobots(body []byte, agent string) *robots {
	agent = strings.ToLower(agent)
	type group struct {
		agents []string
		rules  []robotsRule
		delay  time.Duration
	}
	var groups []*group
	var current *group
	inAgents := false // the previous line was a user-agent line
	r := &robots{}

	sc := bufio.NewScanner(bytes.NewReader(body))
	sc.Buffer(make([]byte, 0, 64*1024), 1<<20)
	for sc.Scan() {
		line := sc.Text()
		if i := strings.IndexByte(line, '#'); i >= 0 {
			line = line[:i]
		}
		key, value, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		key = strings.ToLower(strings.TrimSpace(key))
		value = strings.TrimSpace(value)
		switch key {
		case "user-agent":
			if !inAgents || current == nil {
				current = &group{}
				groups = append(groups, current)
			}
			current.agents = append(current.agents, strings.ToLower(value))
			inAgents = true
			continue
		case "allow", "disallow":
			if current != nil && value != "" {
				current.rules = append(current.rules, robotsRule{allow: key == "allow", pattern: value})
			}
		case "crawl-delay":
			if current != nil {
				if secs, err := strconv.ParseFloat(value, 64); err == nil && secs > 0 {
					current.delay = time.Duration(secs * float64(time.Second))
				}
			}
		case "sitemap":
			if u, err := url.Parse(value); err == nil && (u.Scheme == "http" || u.Scheme == "https") {
				r.sitemaps = append(r.sitemaps, value)
			}
		}
		inAgents = false
	}

	var chosen, star *group
	for _, g := range groups {
		for _, a := range g.agents {
			switch {
			case a == "*":
				if star == nil {
					star = g
				}
			case agent != "" && strings.Contains(a, agent) && chosen == nil:
				chosen = g
			}
		}
	}
	if chosen == nil {
		chosen = star
	}
	if chosen != nil {
		r.rules = chosen.rules
		r.delay = chosen.delay
	}
	return r
}

// allowed reports whether u may be fetched: the longest matching rule wins,
// and allow wins a tie. Without a matching rule everything is allowed.
func (r *robots) allowed(u *url.URL) bool {
	if r == nil || len(r.rules) == 0 {
		return true
	}
	path := u.EscapedPath()
	if path == "" {
		path = "/"
	}
	if u.RawQuery != "" {
		path += "?" + u.RawQuery
	}
	best, allow := -1, true
	for _, rule := range r.rules {
		if !robotsMatch(rule.pattern, path) {
			continue
		}
		n := len(rule.pattern)
		if n > best || (n == best && rule.allow) {
			best, allow = n, rule.allow
		}
	}
	return allow
}

// robotsMatch matches a robots.txt path pattern, where "*" matches any run
// of characters and a trailing "$" anchors the end.
func robotsMatch(pattern, path string) bool {
	anchored := strings.HasSuffix(pattern, "$")
	if anchored {
		pattern = pattern[:len(pattern)-1]
	}
	parts := strings.Split(pattern, "*")
	if !strings.HasPrefix(path, parts[0]) {
		return false
	}
	pos := len(parts[0])
	if len(parts) == 1 {
		return !anchored || pos == len(path)
	}
	for _, part := range parts[1 : len(parts)-1] {
		i := strings.Index(path[pos:], part)
		if i < 0 {
			return false
		}
		pos += i + len(part)
	}
	last := parts[len(parts)-1]
	if anchored {
		return len(path)-pos >= len(last) && strings.HasSuffix(path, last)
	}
	return strings.Contains(path[pos:], last)
}
