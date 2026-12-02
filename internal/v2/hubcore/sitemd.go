package hubcore

import (
	"html"
	"regexp"
	"strings"
)

// Articles are written in a small Markdown: "## " and "### " headings,
// "- " and "1. " lists, "> " notes, blank lines between paragraphs, and
// **bold**, `code` and [text](https://… or /path) inside a line. Everything
// else is text: nothing the owner types becomes HTML of its own.

var (
	mdBold = regexp.MustCompile(`\*\*([^*]+)\*\*`)
	mdCode = regexp.MustCompile("`([^`]+)`")
	mdLink = regexp.MustCompile(`\[([^\]]+)\]\(([^)\s]+)\)`)
	mdOL   = regexp.MustCompile(`^\d{1,3}[.)]\s+`)
)

func mdInline(s string) string {
	s = html.EscapeString(s)
	s = mdCode.ReplaceAllString(s, "<code>$1</code>")
	s = mdBold.ReplaceAllString(s, "<strong>$1</strong>")
	s = mdLink.ReplaceAllStringFunc(s, func(m string) string {
		p := mdLink.FindStringSubmatch(m)
		u := html.UnescapeString(p[2])
		switch {
		case strings.HasPrefix(u, "https://"), strings.HasPrefix(u, "http://"):
			return `<a href="` + html.EscapeString(u) + `" rel="noopener">` + p[1] + `</a>`
		case strings.HasPrefix(u, "/") && !strings.HasPrefix(u, "//"):
			return `<a href="` + html.EscapeString(u) + `">` + p[1] + `</a>`
		}
		return p[1]
	})
	return s
}

// renderArticle turns an article's text into HTML; vars fill {brand}-style
// placeholders.
func renderArticle(body string, vars map[string]string) string {
	for k, v := range vars {
		body = strings.ReplaceAll(body, "{"+k+"}", v)
	}
	var out strings.Builder
	var para []string
	list := "" // "ul" or "ol" while inside a list
	flush := func() {
		if len(para) > 0 {
			out.WriteString("<p>" + mdInline(strings.Join(para, " ")) + "</p>\n")
			para = nil
		}
	}
	closeList := func() {
		if list != "" {
			out.WriteString("</" + list + ">\n")
			list = ""
		}
	}
	open := func(kind string) {
		if list != kind {
			closeList()
			out.WriteString("<" + kind + ">\n")
			list = kind
		}
	}
	for _, ln := range strings.Split(strings.ReplaceAll(body, "\r\n", "\n"), "\n") {
		t := strings.TrimSpace(ln)
		switch {
		case t == "":
			flush()
			closeList()
		case strings.HasPrefix(t, "### "):
			flush()
			closeList()
			out.WriteString("<h3>" + mdInline(strings.TrimPrefix(t, "### ")) + "</h3>\n")
		case strings.HasPrefix(t, "## "):
			flush()
			closeList()
			out.WriteString("<h2>" + mdInline(strings.TrimPrefix(t, "## ")) + "</h2>\n")
		case strings.HasPrefix(t, "# "):
			flush()
			closeList()
			out.WriteString("<h2>" + mdInline(strings.TrimPrefix(t, "# ")) + "</h2>\n")
		case strings.HasPrefix(t, "- "), strings.HasPrefix(t, "* "):
			flush()
			open("ul")
			out.WriteString("<li>" + mdInline(t[2:]) + "</li>\n")
		case mdOL.MatchString(t):
			flush()
			open("ol")
			out.WriteString("<li>" + mdInline(mdOL.ReplaceAllString(t, "")) + "</li>\n")
		case strings.HasPrefix(t, "> "):
			flush()
			closeList()
			out.WriteString("<blockquote>" + mdInline(strings.TrimPrefix(t, "> ")) + "</blockquote>\n")
		default:
			closeList()
			para = append(para, t)
		}
	}
	flush()
	closeList()
	return out.String()
}

// articleWords counts an article's words (for its reading time).
func articleWords(body string) int { return len(strings.Fields(body)) }
