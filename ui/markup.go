package ui

import (
	"html"
	"html/template"
	"regexp"
	"strconv"
	"strings"
)

// LinkResolver maps a quoted post id to an href. ok=false marks a dead link.
type LinkResolver func(id uint64) (href string, ok bool)

var (
	codeRe  = regexp.MustCompile(`(?is)\[code\](.*?)\[/code\]`)
	tokenRe = regexp.MustCompile(`(?i)(https?://[^\s<"]+)|(&gt;&gt;(\d+))|(\[spoiler\])|(\[/spoiler\])`)
	// A line is greentext if it starts with ">" but not ">>123".
	quoteLinkStart = regexp.MustCompile(`^&gt;&gt;\d`)
)

// Render turns raw post text into safe HTML.
//
// Supported: [code]…[/code], >greentext, >>123 links, http(s) URLs and
// [spoiler]…[/spoiler]. Everything else is escaped.
func Render(raw string, resolve LinkResolver) template.HTML {
	if raw == "" {
		return ""
	}
	raw = strings.ReplaceAll(raw, "\r\n", "\n")
	var out strings.Builder
	last := 0
	for _, m := range codeRe.FindAllStringSubmatchIndex(raw, -1) {
		out.WriteString(renderText(raw[last:m[0]], resolve))
		out.WriteString(`<pre class="code">`)
		out.WriteString(html.EscapeString(strings.Trim(raw[m[2]:m[3]], "\n")))
		out.WriteString(`</pre>`)
		last = m[1]
	}
	out.WriteString(renderText(raw[last:], resolve))
	return template.HTML(out.String())
}

// renderText handles everything except code blocks.
func renderText(s string, resolve LinkResolver) string {
	if s == "" {
		return ""
	}
	var out strings.Builder
	spoilerDepth := 0
	lines := strings.Split(s, "\n")
	for i, line := range lines {
		esc := html.EscapeString(line)
		isQuote := strings.HasPrefix(esc, "&gt;") && !quoteLinkStart.MatchString(esc)
		if isQuote {
			out.WriteString(`<span class="quote">`)
		}
		out.WriteString(tokenRe.ReplaceAllStringFunc(esc, func(tok string) string {
			m := tokenRe.FindStringSubmatch(tok)
			switch {
			case m[1] != "":
				return linkURL(m[1])
			case m[2] != "":
				id, err := strconv.ParseUint(m[3], 10, 64)
				if err != nil || resolve == nil {
					return tok
				}
				if href, ok := resolve(id); ok {
					return `<a class="quotelink" href="` + html.EscapeString(href) + `">` + tok + `</a>`
				}
				return `<span class="deadlink">` + tok + `</span>`
			case m[4] != "":
				spoilerDepth++
				return `<span class="spoiler">`
			case m[5] != "":
				if spoilerDepth == 0 {
					return tok
				}
				spoilerDepth--
				return `</span>`
			}
			return tok
		}))
		if isQuote {
			out.WriteString(`</span>`)
		}
		if i < len(lines)-1 {
			out.WriteString("<br>")
		}
	}
	// Close any spoilers left open so the page structure stays valid.
	for ; spoilerDepth > 0; spoilerDepth-- {
		out.WriteString(`</span>`)
	}
	return out.String()
}

// linkURL wraps an already-escaped URL, leaving trailing punctuation outside.
func linkURL(u string) string {
	trail := ""
	for len(u) > 0 {
		c := u[len(u)-1]
		if strings.IndexByte(".,;:!?)]", c) < 0 {
			break
		}
		trail = string(c) + trail
		u = u[:len(u)-1]
	}
	if u == "" {
		return trail
	}
	return `<a href="` + u + `" rel="nofollow noreferrer">` + u + `</a>` + trail
}
