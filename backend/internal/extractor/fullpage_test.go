package extractor

import (
	"context"
	"strings"
	"testing"
)

const landingHTML = `<!doctype html><html lang="en"><head><title>Acme · Build things</title></head><body>
<header><nav><a href="/pricing">Pricing</a><a href="/login">Sign in</a></nav></header>
<div class="cookie-banner">We use cookies. <button>Accept</button></div>
<a href="#main" class="skip">Skip to content</a>
<main id="main">
  <section><h1>Software still starts with you</h1>
    <div><a href="/start">Get started</a><a href="/docs">Learn more</a></div>
    <svg aria-hidden="true"><title>arrow icon</title></svg>
  </section>
  <section><h2>Featured repositories</h2>
    <a href="/a/one"><div>a / one</div><div>First repository.</div><div>12 new stars</div></a>
    <a href="/b/two"><div>b / two</div><div>Second repository.</div><div>34 new stars</div></a>
    <a href="/c/three"><div>c / three</div><div>Third repository.</div><div>56 new stars</div></a>
  </section>
  <section><h2>Companies</h2><svg><title>FedEx</title><path d="M0"/></svg><svg aria-label="Duolingo"></svg></section>
  <section><h2>Numbers</h2><span aria-hidden="true">225M+</span><span>225M+ developers</span></section>
  <div aria-hidden="true" class="slide"><blockquote>A testimonial that is long enough to be a carousel slide, not decoration.</blockquote></div>
  <h5>Small heading</h5>
</main>
<footer><a href="/terms">Terms</a> © Acme</footer>
<script>var x = 1;</script>
</body></html>`

func scrapeHTMLPage(t *testing.T, body string) string {
	t.Helper()
	page, err := newScrapeExtractor(200, body).Scrape(context.Background(), "https://acme.test/", ScrapeOptions{Markdown: true})
	if err != nil {
		t.Fatal(err)
	}
	return page.Markdown
}

func TestFullPageKeepsWholePageWithoutChrome(t *testing.T) {
	md := scrapeHTMLPage(t, landingHTML)
	for _, want := range []string{
		"Skip to content",
		"# Software still starts with you",
		"[Get started](https://acme.test/start) [Learn more](https://acme.test/docs)",
		"## Featured repositories",
		"[a / one",
		"[c / three",
		"Third repository.",
		"FedEx",
		"Duolingo",
		"225M+ developers",
		"carousel slide",
		"##### Small heading",
	} {
		if !strings.Contains(md, want) {
			t.Errorf("markdown lacks %q:\n%s", want, md)
		}
	}
	for _, unwanted := range []string{"Pricing", "Sign in", "cookies", "Terms", "var x", "arrow icon", "225M+225M+", "Acme · Build things", "\n\n\n"} {
		if strings.Contains(md, unwanted) {
			t.Errorf("markdown keeps %q:\n%s", unwanted, md)
		}
	}
}

func TestFullPageDropsLanguageMenus(t *testing.T) {
	var langs strings.Builder
	for _, l := range []string{"de", "fr", "es", "it", "nl", "pl"} {
		langs.WriteString(`<li><a href="https://` + l + `.example.org/x" hreflang="` + l + `">` + l + `</a></li>`)
	}
	md := scrapeHTMLPage(t, `<html><body><ul class="langs">`+langs.String()+`</ul>
		<p>The article text is long enough to be the readable part of this page for the checks.</p>
		<ul><li><a href="/a">A</a></li><li><a href="/b">B</a></li><li><a href="/c">C</a></li><li><a href="/d">D</a></li><li><a href="/e">E</a></li></ul>
		</body></html>`)
	if strings.Contains(md, "fr.example.org") {
		t.Errorf("language menu kept:\n%s", md)
	}
	if !strings.Contains(md, "[E](https://acme.test/e)") {
		t.Errorf("ordinary link list dropped:\n%s", md)
	}
}

func TestFullPageTables(t *testing.T) {
	md := scrapeHTMLPage(t, `<html><body>
		<table id="layout"><tr><td><b>Site</b></td><td>
			<table><tr><th>Rank</th><th>Name</th></tr><tr><td>1</td><td><a href="/p/1">First | one</a></td></tr></table>
		</td></tr></table>
		<p>Enough text on this page to count as readable content for the extractor's checks here.</p>
		</body></html>`)
	if !strings.Contains(md, "| Rank | Name |") || !strings.Contains(md, "| 1 | [First \\| one](https://acme.test/p/1) |") {
		t.Errorf("data table lost its rows or links:\n%s", md)
	}
	if strings.Contains(md, "| **Site**") {
		t.Errorf("layout table rendered as a Markdown table:\n%s", md)
	}
}

func TestFullPageWikipediaDetails(t *testing.T) {
	var langs strings.Builder
	for _, l := range []string{"de", "fr", "es", "it", "nl", "pl"} {
		langs.WriteString(`<li><a href="https://` + l + `.example.org/x" hreflang="` + l + `">` + l + `</a></li>`)
	}
	md := scrapeHTMLPage(t, `<html><body>
		<div class="page-heading"><h1>List of things</h1>
		  <div id="p-lang"><label>6 languages</label><div><ul>`+langs.String()+`</ul></div>
		    <div class="after"><a href="https://www.wikidata.org/wiki/Q1">Edit links</a></div></div></div>
		<p>Some text that cites a source.<sup><a href="#cite_note-1">[1]</a></sup> Enough words to be readable here.</p>
		<table><caption>Breakdown by country</caption><tr><th>Rank</th><th>Country</th></tr><tr><td>1</td><td>Spain</td></tr></table>
		<ol class="references">
		  <li id="cite_note-1"><a href="#cite_ref-1">↑</a> Smith, <a href="https://example.org/report">"Report"</a>.</li>
		  <li id="cite_note-2">Jump up to: <a href="#cite_ref-2a">1</a> <a href="#cite_ref-2b">2</a> <a href="#cite_ref-2c">a</a> <a href="https://example.org/f">"Fortune"</a>.</li>
		</ol>
		</body></html>`)
	for _, want := range []string{"# List of things", "[1]", "Breakdown by country\n\n| Rank | Country |", "Smith, [\"Report\"]", "[\"Fortune\"]"} {
		if !strings.Contains(md, want) {
			t.Errorf("markdown lacks %q:\n%s", want, md)
		}
	}
	for _, unwanted := range []string{"Edit links", "6 languages", "fr.example.org", "↑", "cite_ref", "Jump up to: 1 2"} {
		if strings.Contains(md, unwanted) {
			t.Errorf("markdown keeps %q:\n%s", unwanted, md)
		}
	}
}

func TestScrapeWarnsOnlyForScriptDrivenPages(t *testing.T) {
	short := `<html><head><title>Example Domain</title><script src=/s.js></script></head><body><h1>Example Domain</h1><p>This domain is for use in documentation examples.</p></body></html>`
	page, err := newScrapeExtractor(200, short).Scrape(context.Background(), "https://example.com/", ScrapeOptions{Markdown: true})
	if err != nil {
		t.Fatal(err)
	}
	if page.Warning != "" || !strings.Contains(page.Markdown, "documentation examples") {
		t.Errorf("short static page: warning %q, markdown %q", page.Warning, page.Markdown)
	}
}

func TestScrapeWarnsForAppShells(t *testing.T) {
	for name, body := range map[string]string{
		"react mount": `<html><head><title>App</title></head><body><noscript>You need to enable JavaScript to run this app.</noscript><div id="root"></div><script src="/main.js"></script></body></html>`,
		"large shell": `<html><head><title>App</title><script>` + strings.Repeat("var a=1;", 2000) + `</script></head><body><div id="page"></div></body></html>`,
	} {
		page, err := newScrapeExtractor(200, body).Scrape(context.Background(), "https://app.test/", ScrapeOptions{Markdown: true})
		if err != nil {
			t.Fatal(err)
		}
		if page.Warning != JSRenderingWarning {
			t.Errorf("%s: no JavaScript warning", name)
		}
	}
}
