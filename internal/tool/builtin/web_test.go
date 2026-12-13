package builtin

import "testing"

func TestHTMLToTextAndDuckDuckGoParser(t *testing.T) {
	text := htmlToText(`<html><style>x</style><body><h1>Hello</h1><script>bad()</script><p>A &amp; B</p></body></html>`)
	if text != "Hello\nA & B" {
		t.Fatalf("html text: %q", text)
	}
	page := `<a class="result__a" href="//duckduckgo.com/l/?uddg=https%3A%2F%2Fexample.com%2F">Example &amp; title</a>`
	results := parseDuckDuckGoResults(page, 5)
	if len(results) != 1 || results[0]["url"] != "https://example.com/" || results[0]["title"] != "Example & title" {
		t.Fatalf("results: %+v", results)
	}
}
