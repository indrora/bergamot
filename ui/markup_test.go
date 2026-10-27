package ui

import (
	"strings"
	"testing"
)

func resolveAll(id uint64) (string, bool) {
	if id == 404 {
		return "", false
	}
	return "#p" + string(rune('0'+id)), true
}

func TestRender(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want []string
		not  []string
	}{
		{"escape", `<b>x</b> & "y"`, []string{"&lt;b&gt;x&lt;/b&gt; &amp; &#34;y&#34;"}, []string{"<b>"}},
		{"greentext", ">implying\nnot", []string{`<span class="quote">&gt;implying</span><br>not`}, nil},
		{"quotelink", ">>1 hi", []string{`<a class="quotelink" href="#p1">&gt;&gt;1</a> hi`}, []string{`class="quote"`}},
		{"deadlink", ">>404", []string{`<span class="deadlink">&gt;&gt;404</span>`}, nil},
		{"url", "see http://a.b/c?d=1&e=2.", []string{`<a href="http://a.b/c?d=1&amp;e=2" rel="nofollow noreferrer">http://a.b/c?d=1&amp;e=2</a>.`}, nil},
		{"spoiler", "[spoiler]x[/spoiler]", []string{`<span class="spoiler">x</span>`}, nil},
		{"spoiler unclosed", "[spoiler]x\ny", []string{`<span class="spoiler">x<br>y</span>`}, nil},
		{"spoiler stray close", "x[/spoiler]", []string{`x[/spoiler]`}, []string{"</span>"}},
		{"code", "a [code]<x>\n>y[/code] b", []string{"a <pre class=\"code\">&lt;x&gt;\n&gt;y</pre> b"}, []string{`class="quote"`}},
		{"crlf", "a\r\nb", []string{"a<br>b"}, []string{"\r"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := string(Render(c.in, resolveAll))
			for _, w := range c.want {
				if !strings.Contains(got, w) {
					t.Errorf("want %q in %q", w, got)
				}
			}
			for _, n := range c.not {
				if strings.Contains(got, n) {
					t.Errorf("did not want %q in %q", n, got)
				}
			}
		})
	}
}

func TestParseName(t *testing.T) {
	n, tr := ParseName("Anon", "s")
	if n != "Anon" || tr != "" {
		t.Fatalf("plain: %q %q", n, tr)
	}
	n, tr = ParseName("Anon#key", "s")
	if n != "Anon" || !strings.HasPrefix(tr, "!") || strings.HasPrefix(tr, "!!") || len(tr) != 11 {
		t.Fatalf("trip: %q %q", n, tr)
	}
	n, tr2 := ParseName("Anon##key", "s")
	if n != "Anon" || !strings.HasPrefix(tr2, "!!") || len(tr2) != 12 {
		t.Fatalf("secure: %q %q", n, tr2)
	}
	if _, tr3 := ParseName("Anon##key", "other"); tr3 == tr2 {
		t.Fatal("secure trip must depend on secret")
	}
	if _, tr4 := ParseName("Other#key", "s"); tr4 != tr {
		t.Fatal("public trip must not depend on name")
	}
	if n, tr := ParseName("#", "s"); n != "" || tr != "" {
		t.Fatalf("empty key: %q %q", n, tr)
	}
}
