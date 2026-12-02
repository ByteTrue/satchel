package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"satchel/internal/config"
	"satchel/internal/mcpserver"
	"satchel/internal/webfetch"
	"satchel/internal/websearch"
)

func TestWebSearchAdapter(t *testing.T) {
	var body map[string]any
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/search" || r.Header.Get("Authorization") != "Bearer search-secret" {
			t.Errorf("unexpected search request: %s, %s", r.URL.Path, r.Header.Get("Authorization"))
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"results":[{"title":"Satchel result","url":"https://example.test/page","content":"useful snippet"}]}`)
	}))
	defer provider.Close()
	t.Setenv("SATCHEL_CONFIG", filepath.Join(t.TempDir(), "config.json"))
	cfg := config.Default()
	cfg.Web.Providers = []string{"tavily"}
	cfg.Web.APIKeys["tavily"] = "search-secret"
	cfg.Web.BaseURLs["tavily"] = provider.URL
	if err := config.Save(cfg); err != nil {
		t.Fatal(err)
	}
	result, err := webSearch(context.Background(), mcpserver.WebSearchInput{
		Query:          "satchel",
		Count:          9,
		AllowedDomains: []string{"example.com"},
		BlockedDomains: []string{"spam.test"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.Provider != "tavily" || !strings.Contains(result.Text, "Satchel result") || !strings.Contains(result.Text, "useful snippet") {
		t.Fatalf("search result = %+v", result)
	}
	if got := body["query"]; got != "satchel (site:example.com) -site:spam.test" {
		t.Errorf("query = %q", got)
	}
	if got := body["max_results"]; got != float64(9) {
		t.Errorf("max_results = %v, want 9", got)
	}
	if strings.Contains(result.Text, "Search provider:") || strings.Contains(result.Text, "Provider attempts:") || strings.Contains(result.Text, "Trust:") {
		t.Errorf("search text has non-Magpie decoration: %q", result.Text)
	}
}

func TestFormatSearchResultUsesPagesSaid(t *testing.T) {
	result := websearch.Result{
		Provider: "tavily",
		Hits: []websearch.Hit{
			{Title: "Go", URL: "https://go.dev", Text: "line one\nline two", Age: "2 days ago"},
			{Title: "", URL: "https://empty.example"},
		},
		Unverified: true,
		Attempts:   []string{"tavily: ok", "exa: failed"},
	}
	want := "1. Go — https://go.dev\nline one\nline two\n\n2.  — https://empty.example"
	if got := formatSearchResult(result); got != want {
		t.Errorf("formatSearchResult() = %q, want %q", got, want)
	}
	if got := formatSearchResult(websearch.Result{}); got != "" {
		t.Errorf("empty formatSearchResult() = %q", got)
	}
}

func TestFormatFetchResult(t *testing.T) {
	for _, test := range []struct {
		name   string
		result webfetch.Result
		offset int
		want   string
	}{
		{
			name:   "empty page",
			result: webfetch.Result{URL: "https://example.test"},
			want:   "URL: https://example.test\n\n(the page has no text)",
		},
		{
			name:   "past the end",
			result: webfetch.Result{URL: "https://example.test", TotalChars: 100},
			offset: 100,
			want:   "URL: https://example.test\n\n(the page has 100 characters, none from offset 100)",
		},
		{
			name:   "beyond the end",
			result: webfetch.Result{URL: "https://example.test", TotalChars: 100},
			offset: 120,
			want:   "URL: https://example.test\n\n(the page has 100 characters, none from offset 120)",
		},
		{
			name:   "title and continuation",
			result: webfetch.Result{URL: "https://example.test", Title: "Example", Text: "界", TotalChars: 5, NextOffset: 1},
			want:   "URL: https://example.test\nTitle: Example\n\n界\n\n[4 more characters: call web_fetch with offset=1 to read on]",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := formatFetchResult(test.result, test.offset); got != test.want {
				t.Errorf("formatFetchResult() = %q, want %q", got, test.want)
			}
		})
	}
}

func TestWebFetchAdapterThroughExplicitProxy(t *testing.T) {
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.RequestURI, "http://93.184.216.34:80/") {
			t.Errorf("proxy request URI = %q", r.RequestURI)
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, `<html><head><title>Proxy page</title></head><body><a href="/next">Next page</a><p>Safe fetched text.</p></body></html>`)
	}))
	defer proxy.Close()
	t.Setenv("SATCHEL_CONFIG", filepath.Join(t.TempDir(), "config.json"))
	cfg := config.Default()
	cfg.Web.Proxy = proxy.URL
	if err := config.Save(cfg); err != nil {
		t.Fatal(err)
	}
	result, err := webFetch(context.Background(), mcpserver.WebFetchInput{URL: "http://93.184.216.34/start", MaxChars: 1000})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Proxy page", "Safe fetched text.", "http://93.184.216.34/next"} {
		if !strings.Contains(result.Text, want) {
			t.Errorf("fetch result %q does not contain %q", result.Text, want)
		}
	}
}

func TestWebFetchAdapterRejectsPrivateTarget(t *testing.T) {
	t.Setenv("SATCHEL_CONFIG", filepath.Join(t.TempDir(), "config.json"))
	if err := config.Save(config.Default()); err != nil {
		t.Fatal(err)
	}
	_, err := webFetch(context.Background(), mcpserver.WebFetchInput{URL: "http://127.0.0.1/private", MaxChars: 100})
	if err == nil || !strings.Contains(err.Error(), "private") {
		t.Fatalf("private target error = %v", err)
	}
}
