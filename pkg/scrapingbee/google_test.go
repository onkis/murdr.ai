package scrapingbee

import (
	"encoding/json"
	"testing"
)

// Google returns rich_snippet as an object for most results and as an array for
// some, so the decoder must accept either shape or the whole search fails.
func TestGoogleSearchResultDecodesArrayRichSnippet(t *testing.T) {
	body := `{"organic_results":[
		{"url":"https://a.example","title":"A","position":1,"rich_snippet":{"top":{"extensions":["x"]}}},
		{"url":"https://b.example","title":"B","position":2,"rich_snippet":[{"top":{"extensions":["y"]}}]},
		{"url":"https://c.example","title":"C","position":3}
	]}`
	var res GoogleSearchResult
	if err := json.Unmarshal([]byte(body), &res); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(res.OrganicResults) != 3 || res.OrganicResults[1].Title != "B" {
		t.Fatalf("unexpected results: %+v", res.OrganicResults)
	}
}
