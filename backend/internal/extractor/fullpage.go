package extractor

import (
	"bytes"
	"regexp"
	"strings"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// Full-page parsing keeps everything a reader sees on the page, minus the
// site's chrome: unlike ParseHTML it does not pick one content container or
// drop link-heavy blocks, so homepages and landing pages come back whole
// (feature grids, repository cards, testimonials, customer stories).

// fullPageDropTags never carry readable page content.
var fullPageDropTags = map[atom.Atom]bool{
	atom.Script: true, atom.Style: true, atom.Noscript: true, atom.Template: true,
	atom.Iframe: true, atom.Svg: true, atom.Canvas: true, atom.Video: true, atom.Audio: true,
	atom.Object: true, atom.Embed: true, atom.Applet: true,
	atom.Input: true, atom.Select: true, atom.Textarea: true, atom.Dialog: true,
	atom.Nav: true, atom.Aside: true,
}

// fullPageChromeTags are site chrome outside an article (inside <main> or
// <article> a header holds the title and a footer the byline).
var fullPageChromeTags = map[atom.Atom]bool{atom.Header: true, atom.Footer: true}

// fullPageChromeRoles mark site chrome.
var fullPageChromeRoles = map[string]bool{
	"navigation": true, "banner": true, "contentinfo": true, "complementary": true, "search": true,
	"menu": true, "menubar": true, "dialog": true, "alertdialog": true,
}

// fullPageNoiseTokens are class/id parts of overlays and ads.
var fullPageNoiseTokens = map[string]bool{
	"cookie": true, "cookies": true, "consent": true, "gdpr": true,
	"modal": true, "popup": true, "overlay": true,
	"advert": true, "advertisement": true, "ads": true,
}

// maxHiddenDecorationChars: aria-hidden elements with less text than this
// are decoration or duplicates of screen-reader text (icons, animated
// counters); longer ones are usually carousel slides, kept as content.
const maxHiddenDecorationChars = 40

// ParseHTMLFull parses a page for full-page output: metadata, links, and the
// <body> with only chrome, overlays, and non-content elements removed.
func ParseHTMLFull(htmlBytes []byte) (*ParsedPage, error) {
	doc, err := html.Parse(bytes.NewReader(htmlBytes))
	if err != nil {
		return nil, err
	}
	page := &ParsedPage{
		Metadata: extractMetadata(doc),
		BaseHref: findBaseHref(doc),
		Links:    collectLinks(doc),
	}
	removeLanguageMenus(doc)
	pruneFullPage(doc, false)
	page.MainNode = findBody(doc)
	return page, nil
}

func pruneFullPage(n *html.Node, inContent bool) {
	var next *html.Node
	for c := n.FirstChild; c != nil; c = next {
		next = c.NextSibling
		if c.Type == html.CommentNode {
			n.RemoveChild(c)
			continue
		}
		if c.Type != html.ElementNode {
			continue
		}
		if c.DataAtom == atom.Svg {
			// Logos and icons with a <title> or aria-label name something
			// ("FedEx"); keep the name unless the image is decorative.
			if label := svgLabel(c); label != "" {
				n.InsertBefore(&html.Node{Type: html.TextNode, Data: " " + label + " "}, c)
			}
			n.RemoveChild(c)
			continue
		}
		if fullPageNoise(c, inContent) {
			n.RemoveChild(c)
			continue
		}
		pruneFullPage(c, inContent || c.DataAtom == atom.Main || c.DataAtom == atom.Article)
	}
}

func fullPageNoise(n *html.Node, inContent bool) bool {
	if fullPageDropTags[n.DataAtom] {
		return true
	}
	if n.DataAtom == atom.Main || n.DataAtom == atom.Article || n.DataAtom == atom.Body || n.DataAtom == atom.Html {
		return false
	}
	if fullPageChromeTags[n.DataAtom] && !inContent {
		return true
	}
	if fullPageChromeRoles[strings.ToLower(strings.TrimSpace(getAttr(n, "role")))] {
		return true
	}
	if strings.EqualFold(strings.TrimSpace(getAttr(n, "aria-hidden")), "true") && countText(n) < maxHiddenDecorationChars {
		return true
	}
	return hasToken(getAttr(n, "class"), fullPageNoiseTokens) || hasToken(getAttr(n, "id"), fullPageNoiseTokens)
}

// svgLabel returns the accessible name of a meaningful inline SVG: its
// aria-label or its <title>, or "" when it is decorative (aria-hidden).
func svgLabel(svg *html.Node) string {
	if strings.EqualFold(strings.TrimSpace(getAttr(svg, "aria-hidden")), "true") {
		return ""
	}
	if label := strings.TrimSpace(getAttr(svg, "aria-label")); label != "" {
		return label
	}
	for c := svg.FirstChild; c != nil; c = c.NextSibling {
		if c.Type == html.ElementNode && c.Data == "title" {
			return strings.Join(strings.Fields(extractNodeText(c)), " ")
		}
	}
	return ""
}

// hasToken reports whether any hyphen/underscore/space-separated part of a
// class or id value is in tokens.
func hasToken(value string, tokens map[string]bool) bool {
	for _, part := range strings.FieldsFunc(strings.ToLower(value), func(r rune) bool {
		return r == ' ' || r == '-' || r == '_' || r == '\t' || r == '\n'
	}) {
		if tokens[part] {
			return true
		}
	}
	return false
}

func findBody(doc *html.Node) *html.Node {
	var body *html.Node
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if body != nil {
			return
		}
		if n.Type == html.ElementNode && n.DataAtom == atom.Body {
			body = n
			return
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)
	if body == nil {
		return doc
	}
	return body
}

// isLanguageList reports a list of links to the page in other languages
// (Wikipedia's language menu): most of its links carry hreflang.
func isLanguageList(n *html.Node) bool {
	if n.DataAtom != atom.Ul && n.DataAtom != atom.Ol {
		return false
	}
	links, translated := 0, 0
	var walk func(*html.Node)
	walk = func(x *html.Node) {
		if x.Type == html.ElementNode && x.DataAtom == atom.A {
			links++
			if getAttr(x, "hreflang") != "" {
				translated++
			}
		}
		for c := x.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(n)
	return links >= 5 && translated*10 >= links*8
}

// maxMenuExtraChars is how much text besides its list a language menu's
// container may hold (its "24 languages" label, an "Edit links" link) and
// still be removed with it.
const maxMenuExtraChars = 30

// removeLanguageMenus removes language menus with their container: the
// list itself and the label and edit links around it, but never a container
// that also holds a heading or other real text.
func removeLanguageMenus(doc *html.Node) {
	var lists []*html.Node
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode && isLanguageList(n) {
			lists = append(lists, n)
			return
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)
	for _, list := range lists {
		if list.Parent == nil {
			continue // already removed with an earlier menu
		}
		listText := countText(list)
		target := list
		for p := list.Parent; p != nil && p.Type == html.ElementNode; p = p.Parent {
			if p.DataAtom == atom.Body || p.DataAtom == atom.Html || p.DataAtom == atom.Main || p.DataAtom == atom.Article ||
				containsHeading(p) || countText(p)-listText > maxMenuExtraChars {
				break
			}
			target = p
		}
		if target.Parent != nil {
			target.Parent.RemoveChild(target)
		}
	}
}

func containsHeading(n *html.Node) bool {
	for _, h := range []atom.Atom{atom.H1, atom.H2, atom.H3, atom.H4, atom.H5, atom.H6} {
		if containsTag(n, h) {
			return true
		}
	}
	return false
}

// renderFullPageTable renders a data table as a Markdown table whose cells
// keep their links, and a layout table (one that holds other tables, or is
// marked presentational) as plain lines, one per row.
func renderFullPageTable(table *html.Node, buf *strings.Builder, state *markdownState) {
	rows := tableRows(table)
	caption := ""
	for c := table.FirstChild; c != nil; c = c.NextSibling {
		if c.Type == html.ElementNode && c.DataAtom == atom.Caption {
			caption = strings.Join(strings.Fields(renderInline(c, state)), " ")
		}
	}
	if caption != "" {
		buf.WriteString("\n\n" + caption + "\n")
	}
	if len(rows) == 0 {
		return
	}
	role := strings.ToLower(strings.TrimSpace(getAttr(table, "role")))
	if role == "presentation" || role == "none" || containsTag(table, atom.Table) {
		buf.WriteString("\n")
		for _, row := range rows {
			for _, cell := range row {
				renderChildren(cell, buf, state)
				buf.WriteString(" ")
			}
			buf.WriteString("\n")
		}
		return
	}

	var cells [][]string
	maxCols := 0
	for _, row := range rows {
		var cols []string
		for _, cell := range row {
			text := strings.Join(strings.Fields(renderInline(cell, state)), " ")
			cols = append(cols, strings.ReplaceAll(text, "|", "\\|"))
		}
		if len(cols) > maxCols {
			maxCols = len(cols)
		}
		cells = append(cells, cols)
	}
	buf.WriteString("\n\n")
	for i, cols := range cells {
		buf.WriteString("|")
		for c := 0; c < maxCols; c++ {
			val := ""
			if c < len(cols) {
				val = cols[c]
			}
			buf.WriteString(" " + val + " |")
		}
		buf.WriteString("\n")
		if i == 0 {
			buf.WriteString("|" + strings.Repeat(" --- |", maxCols) + "\n")
		}
	}
	buf.WriteString("\n")
}

// tableRows returns the cells of each row of table, not of tables nested in
// its cells.
func tableRows(table *html.Node) [][]*html.Node {
	var rows [][]*html.Node
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			if c.Type != html.ElementNode {
				continue
			}
			switch c.DataAtom {
			case atom.Thead, atom.Tbody, atom.Tfoot:
				walk(c)
			case atom.Tr:
				var row []*html.Node
				for cell := c.FirstChild; cell != nil; cell = cell.NextSibling {
					if cell.Type == html.ElementNode && (cell.DataAtom == atom.Td || cell.DataAtom == atom.Th) {
						row = append(row, cell)
					}
				}
				if len(row) > 0 {
					rows = append(rows, row)
				}
			}
		}
	}
	walk(table)
	return rows
}

func containsTag(n *html.Node, a atom.Atom) bool {
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if c.Type == html.ElementNode && (c.DataAtom == a || containsTag(c, a)) {
			return true
		}
	}
	return false
}

// backlinkText matches the text of footnote back-references ("↑", "^",
// "1", "a"): links that only jump back up the page.
var backlinkText = regexp.MustCompile(`^(↑|\^|\d{1,3}|[a-z])$`)

// isBacklink reports an in-page link that only jumps back to where a
// footnote is cited; full-page output drops it.
func isBacklink(n *html.Node, text string) bool {
	href := strings.TrimSpace(getAttr(n, "href"))
	return strings.HasPrefix(href, "#") && backlinkText.MatchString(strings.TrimSpace(text))
}
