package cli

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"satchel/internal/config"
	"satchel/internal/mcpserver"
	"satchel/internal/webfetch"
	"satchel/internal/websearch"
)

func webSearch(ctx context.Context, input mcpserver.WebSearchInput) (mcpserver.WebSearchResult, error) {
	cfg, err := config.Load()
	if err != nil {
		return mcpserver.WebSearchResult{}, err
	}
	resolved, err := config.ResolveWebProviders(cfg)
	if err != nil {
		return mcpserver.WebSearchResult{}, err
	}
	providers := make([]websearch.Provider, 0, len(resolved))
	for _, provider := range resolved {
		providers = append(providers, websearch.Provider{Name: provider.Name, APIKey: provider.APIKey, BaseURL: provider.BaseURL})
	}
	result, err := websearch.SearchWithOptions(ctx, providers, input.Query, websearch.SearchOptions{
		Count: int(input.Count),
		Scope: websearch.Scope{
			AllowedDomains: input.AllowedDomains,
			BlockedDomains: input.BlockedDomains,
			RecencyDays:    int(input.RecencyDays),
			Images:         input.Images,
			ContextSize:    input.SearchContextSize,
		},
	})
	if err != nil {
		return mcpserver.WebSearchResult{}, err
	}
	return mcpserver.WebSearchResult{Text: formatSearchResult(result), Provider: result.Provider, Unverified: result.Unverified, Attempts: result.Attempts}, nil
}

func formatSearchResult(result websearch.Result) string {
	var b strings.Builder
	for i, hit := range result.Hits {
		b.WriteString(strconv.Itoa(i + 1))
		b.WriteString(". ")
		b.WriteString(hit.Title)
		b.WriteString(" — ")
		b.WriteString(hit.URL)
		b.WriteString("\n")
		if hit.Text != "" {
			b.WriteString(hit.Text)
			b.WriteString("\n")
		}
		b.WriteString("\n")
	}
	return strings.TrimSpace(b.String())
}

func webFetch(ctx context.Context, input mcpserver.WebFetchInput) (mcpserver.WebFetchResult, error) {
	cfg, err := config.Load()
	if err != nil {
		return mcpserver.WebFetchResult{}, err
	}
	proxy, err := config.ResolveWebProxy(cfg)
	if err != nil {
		return mcpserver.WebFetchResult{}, err
	}
	result, err := (webfetch.Fetcher{Proxy: proxy}).Fetch(ctx, input.URL, input.Offset, input.MaxChars)
	if err != nil {
		return mcpserver.WebFetchResult{}, err
	}
	return mcpserver.WebFetchResult{
		Text: formatFetchResult(result, input.Offset), URL: result.URL, Title: result.Title, NextOffset: result.NextOffset,
	}, nil
}

func formatFetchResult(result webfetch.Result, offset int) string {
	var b strings.Builder
	b.WriteString("URL: ")
	b.WriteString(result.URL)
	b.WriteString("\n")
	if result.Title != "" {
		b.WriteString("Title: ")
		b.WriteString(result.Title)
		b.WriteString("\n")
	}
	b.WriteString("\n")
	if result.Text == "" {
		if result.TotalChars == 0 {
			b.WriteString("(the page has no text)")
		} else {
			fmt.Fprintf(&b, "(the page has %d characters, none from offset %d)", result.TotalChars, offset)
		}
	} else {
		b.WriteString(result.Text)
	}
	if result.NextOffset > 0 {
		fmt.Fprintf(&b, "\n\n[%d more characters: call web_fetch with offset=%d to read on]", result.TotalChars-result.NextOffset, result.NextOffset)
	}
	return b.String()
}
