package updater

import (
	"html"
	"regexp"
	"strings"
)

// Link is a hyperlink of an HTML page.
type Link struct {
	Href string // resolved against the page's URL
	Text string
	Tag  string // the opening tag, to match attributes
}

var (
	linkRe  = regexp.MustCompile(`(?is)<a\s([^>]*)>(.*?)</a\s*>`)
	hrefRe  = regexp.MustCompile(`(?is)\bhref\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s>]+))`)
	tagRe   = regexp.MustCompile(`(?s)<[^>]*>`)
	spaceRe = regexp.MustCompile(`\s+`)
	trRe    = regexp.MustCompile(`(?is)<tr[\s>].*?</tr\s*>`)
	cellRe  = regexp.MustCompile(`(?is)<t([dh])[\s>].*?</t[dh]\s*>`)
	tableRe = regexp.MustCompile(`(?is)<table[\s>].*?</table\s*>`)
	cmtRe   = regexp.MustCompile(`(?s)<!--.*?-->`)
)

// Text strips the tags of an HTML fragment, unescapes entities and collapses whitespace.
func Text(fragment string) string {
	s := tagRe.ReplaceAllString(cmtRe.ReplaceAllString(fragment, ""), " ")
	return strings.TrimSpace(spaceRe.ReplaceAllString(html.UnescapeString(s), " "))
}

// Links returns the links of an HTML page, resolved against base.
func Links(page, base string) []Link {
	var out []Link
	for _, m := range linkRe.FindAllStringSubmatch(cmtRe.ReplaceAllString(page, ""), -1) {
		h := hrefRe.FindStringSubmatch(m[1])
		if h == nil {
			continue
		}
		href := html.UnescapeString(h[1] + h[2] + h[3])
		out = append(out, Link{Href: Resolve(base, href), Text: Text(m[2]), Tag: m[1]})
	}
	return out
}

// FindLink returns the first link whose resolved URL matches re.
func FindLink(page, base string, re *regexp.Regexp) (Link, bool) {
	for _, l := range Links(page, base) {
		if re.MatchString(l.Href) {
			return l, true
		}
	}
	return Link{}, false
}

// Tables returns the HTML tables of a page.
func Tables(page string) []string {
	return tableRe.FindAllString(cmtRe.ReplaceAllString(page, ""), -1)
}

// Rows returns the text of the cells of the table rows of an HTML fragment.
func Rows(fragment string) [][]string {
	var rows [][]string
	for _, tr := range trRe.FindAllString(fragment, -1) {
		var cells []string
		for _, td := range cellRe.FindAllString(tr, -1) {
			cells = append(cells, Text(td))
		}
		rows = append(rows, cells)
	}
	return rows
}
