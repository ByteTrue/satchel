// You, DeepSeek, Volcengine, WSA, and TinyFish response handling is
// selectively adapted from Magpie internal/gateway/search_api.go and
// internal/provider/search_api.go at commit
// 74563e10410e4e3fe3a90cad4f06fc2f5ea38707.
// Magpie is Copyright (c) 2026 yetone, MIT licensed.
package websearch

import (
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// wsaCntFor is the Cnt Yuanbao Search is asked for to find n pages: the
// fewest of the 10/20/30/40/50 it takes that covers n.
func wsaCntFor(n int) int { return min(max((n+9)/10*10, 10), 50) }

// firstRunes is s cut to at most n characters, with nothing added.
func firstRunes(s string, n int) string {
	i := 0
	for at := range s {
		if i == n {
			return s[:at]
		}
		i++
	}
	return s
}

func readYouHits(body []byte) ([]Hit, error) {
	type hit struct {
		Title       string   `json:"title"`
		URL         string   `json:"url"`
		Description string   `json:"description"`
		Snippets    []string `json:"snippets"`
		PageAge     string   `json:"page_age"`
	}
	var out struct {
		Results *struct {
			Web  []hit `json:"web"`
			News []hit `json:"news"`
		} `json:"results"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		return nil, err
	}
	if out.Results == nil {
		return nil, errors.New("no results in it")
	}
	hits := make([]Hit, 0, len(out.Results.Web)+len(out.Results.News))
	for _, h := range append(out.Results.Web, out.Results.News...) {
		if h.URL == "" {
			continue
		}
		text := strings.Join(h.Snippets, " ")
		if text == "" {
			text = h.Description
		}
		title := plain(h.Title)
		if title == "" {
			title = h.URL
		}
		hits = append(hits, Hit{Title: title, URL: h.URL, Text: clipText(plain(text), maxTextBytes), Age: h.PageAge})
	}
	return hits, nil
}

func readVolcHits(body []byte) ([]Hit, error) {
	type hit struct {
		Title       string `json:"Title"`
		URL         string `json:"Url"`
		Summary     string `json:"Summary"`
		Snippet     string `json:"Snippet"`
		PublishTime string `json:"PublishTime"`
	}
	var out struct {
		Result *struct {
			WebResults []hit `json:"WebResults"`
		} `json:"Result"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		return nil, err
	}
	if out.Result == nil {
		return nil, errors.New("no Result in it")
	}
	hits := make([]Hit, 0, len(out.Result.WebResults))
	for _, h := range out.Result.WebResults {
		if h.URL == "" {
			continue
		}
		text := h.Summary
		if strings.TrimSpace(text) == "" {
			text = h.Snippet
		}
		title := plain(h.Title)
		if title == "" {
			title = h.URL
		}
		age := h.PublishTime
		if strings.HasPrefix(age, "1970-01-01") {
			age = ""
		}
		hits = append(hits, Hit{Title: title, URL: h.URL, Text: clipText(plain(text), maxTextBytes), Age: age})
	}
	return hits, nil
}

func readWSAHits(body []byte) ([]Hit, error) {
	var out struct {
		Response *struct {
			Pages []string `json:"Pages"`
		} `json:"Response"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		return nil, err
	}
	if out.Response == nil || out.Response.Pages == nil {
		return nil, errors.New("no Response.Pages in it")
	}
	hits := make([]Hit, 0, len(out.Response.Pages))
	for _, s := range out.Response.Pages {
		var h struct {
			Title   string `json:"Title"`
			URL     string `json:"URL"`
			Date    string `json:"Date"`
			Passage string `json:"Passage"`
			Content string `json:"Content"`
		}
		if json.Unmarshal([]byte(s), &h) != nil || h.URL == "" {
			continue
		}
		text := h.Passage
		if strings.TrimSpace(plain(text)) == "" || plain(text) == plain(h.Title) {
			if content := plain(h.Content); content != "" {
				text = h.Content
			}
		}
		title := plain(h.Title)
		if title == "" {
			title = h.URL
		}
		hits = append(hits, Hit{Title: title, URL: h.URL, Text: clipText(plain(text), maxTextBytes), Age: h.Date})
	}
	return hits, nil
}

// volcSearchError is the status a Doubao Search reply stands for, and its
// error's words. It may report an error with HTTP 200.
func volcSearchError(body []byte, status int) (int, string) {
	var out struct {
		ResponseMetadata struct {
			Error *struct {
				CodeN   int
				Code    string
				Message string
			} `json:"Error"`
		} `json:"ResponseMetadata"`
	}
	if json.Unmarshal(body, &out) != nil || out.ResponseMetadata.Error == nil {
		return status, ""
	}
	e := out.ResponseMetadata.Error
	code := e.CodeN
	if code == 0 {
		code, _ = strconv.Atoi(e.Code)
	}
	message := strings.TrimSpace(fmt.Sprintf("%d %s", code, e.Message))
	switch code {
	case 10401, 10403, 10409:
		return 403, message
	case 10406, 10408, 10410, 10412:
		return 402, message
	case 700429:
		return 429, message
	}
	if status < 300 {
		status = 502
	}
	return status, message
}

// wsaSearchError is the status a Yuanbao Search reply stands for, and its
// error's words. Tencent Cloud answers 200 whenever the request was handled,
// its error in Response.Error.
func wsaSearchError(body []byte, status int) (int, string) {
	var out struct {
		Response struct {
			Error *struct {
				Code    string `json:"Code"`
				Message string `json:"Message"`
			} `json:"Error"`
		} `json:"Response"`
	}
	if json.Unmarshal(body, &out) != nil || out.Response.Error == nil || out.Response.Error.Code == "" {
		return status, ""
	}
	e := out.Response.Error
	message := strings.TrimSpace(e.Code + " " + e.Message)
	code, _, _ := strings.Cut(e.Code, ".")
	switch code {
	case "AuthFailure", "UnauthorizedOperation", "ResourceNotFound":
		return 403, message
	case "ResourceUnavailable", "LimitExceeded", "ResourceInsufficient":
		return 402, message
	case "RequestLimitExceeded":
		return 429, message
	}
	if status < 300 {
		status = 502
	}
	return status, message
}
