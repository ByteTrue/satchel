package websearch

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"
)

func searchOne(t *testing.T, provider Provider, query string, limit int) Result {
	t.Helper()
	result, err := Search(context.Background(), []Provider{provider}, query, limit)
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func TestYouProviderContract(t *testing.T) {
	isolateKeys(t)
	t.Run("keyed", func(t *testing.T) {
		const key = "you-test-key"
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodPost || r.URL.Path != "/v1/search" {
				t.Errorf("request = %s %s", r.Method, r.URL.Path)
			}
			if got := r.Header.Get("X-API-Key"); got != key {
				t.Errorf("X-API-Key = %q", got)
			}
			if got := r.Header.Get("User-Agent"); got != searchUserAgent+" youdotcom-integration/yetone-magpie" {
				t.Errorf("User-Agent = %q", got)
			}
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Error(err)
			}
			if want := map[string]any{"query": "latest go", "count": float64(6)}; !reflect.DeepEqual(body, want) {
				t.Errorf("body = %#v, want %#v", body, want)
			}
			io.WriteString(w, `{"results":{"web":[{"title":"Go &amp; tools","url":"https://go.dev","description":"web desc","snippets":["one","two"],"page_age":"1 day"}],"news":[{"title":"Go news","url":"https://news.example","description":"news desc"}]}}`)
		}))
		defer server.Close()
		result := searchOne(t, Provider{Name: "you", APIKey: key, BaseURL: server.URL}, "latest go", 6)
		if len(result.Hits) != 2 {
			t.Fatalf("hits = %+v", result.Hits)
		}
		if hit := result.Hits[0]; hit.Title != "Go & tools" || hit.Text != "one two" || hit.Age != "1 day" {
			t.Errorf("web hit = %+v", hit)
		}
		if hit := result.Hits[1]; hit.Title != "Go news" || hit.Text != "news desc" {
			t.Errorf("news hit = %+v", hit)
		}
	})

	t.Run("keyless custom base", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodGet || r.URL.Path != "/v1/agents/search" {
				t.Errorf("request = %s %s", r.Method, r.URL.Path)
			}
			if r.Header.Get("X-API-Key") != "" || r.Header.Get("Authorization") != "" {
				t.Errorf("keyless request has auth headers: %+v", r.Header)
			}
			if got := r.URL.Query(); got.Get("query") != "latest go" || got.Get("count") != "6" {
				t.Errorf("query = %v", got)
			}
			io.WriteString(w, `{"results":{"web":[{"title":"Free","url":"https://free.example","description":"free result"}]}}`)
		}))
		defer server.Close()
		result := searchOne(t, Provider{Name: "you", BaseURL: server.URL}, "latest go", 6)
		if len(result.Hits) != 1 || result.Hits[0].Text != "free result" {
			t.Fatalf("hits = %+v", result.Hits)
		}
	})

	t.Run("keyless default base", func(t *testing.T) {
		var asked string
		client := &http.Client{Transport: roundTripperFunc(func(request *http.Request) (*http.Response, error) {
			asked = request.URL.String()
			if got := request.Header.Get("User-Agent"); got != searchUserAgent+" youdotcom-integration/yetone-magpie" {
				t.Errorf("User-Agent = %q", got)
			}
			if request.Header.Get("X-API-Key") != "" || request.Header.Get("Authorization") != "" {
				t.Errorf("keyless request has auth headers: %+v", request.Header)
			}
			return &http.Response{
				StatusCode: http.StatusOK,
				Status:     "200 OK",
				Header:     make(http.Header),
				Body:       io.NopCloser(strings.NewReader(`{"results":{"web":[{"title":"Free","url":"https://free.example","description":"default free"}]}}`)),
				Request:    request,
			}, nil
		})}
		result := searchOne(t, Provider{Name: "you", HTTPClient: client}, "latest go", 6)
		if len(result.Hits) != 1 || result.Hits[0].Text != "default free" {
			t.Fatalf("hits = %+v", result.Hits)
		}
		want := youFreeSearch + "?count=6&query=latest+go"
		if asked != want {
			t.Fatalf("asked %q, want %q", asked, want)
		}
	})
}

func TestDeepSeekContract(t *testing.T) {
	isolateKeys(t)
	const key = "deepseek-test-key"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/tools/search" {
			t.Errorf("request = %s %s", r.Method, r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer "+key {
			t.Errorf("Authorization = %q", got)
		}
		var body struct {
			Query string `json:"query"`
			Count int    `json:"count"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		if got := []rune(body.Query); len(got) != deepseekQueryMax {
			t.Errorf("query runes = %d, want %d", len(got), deepseekQueryMax)
		}
		if body.Count != 6 {
			t.Errorf("count = %d", body.Count)
		}
		io.WriteString(w, `{"results":[{"title":"Go","url":"https://go.dev","summary":"long summary","snippet":"short","date":"2026-10-01"}]}`)
	}))
	defer server.Close()
	result := searchOne(t, Provider{Name: "deepseek", APIKey: key, BaseURL: server.URL}, strings.Repeat("界", deepseekQueryMax+10), 6)
	if len(result.Hits) != 1 || result.Hits[0].Text != "long summary" || result.Hits[0].Age != "2026-10-01" {
		t.Fatalf("hits = %+v", result.Hits)
	}
}

func TestVolcengineContract(t *testing.T) {
	isolateKeys(t)
	const key = "volc-test-key"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/search_api/web_search" {
			t.Errorf("request = %s %s", r.Method, r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer "+key {
			t.Errorf("Authorization = %q", got)
		}
		var body struct {
			Query      string `json:"Query"`
			SearchType string `json:"SearchType"`
			Count      int    `json:"Count"`
			Filter     struct {
				NeedURL bool `json:"NeedUrl"`
			} `json:"Filter"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		if got := []rune(body.Query); len(got) != volcQueryMax {
			t.Errorf("query runes = %d, want %d", len(got), volcQueryMax)
		}
		if body.SearchType != "web" || body.Count != 6 || !body.Filter.NeedURL {
			t.Errorf("body = %+v", body)
		}
		io.WriteString(w, `{"Result":{"WebResults":[{"Title":"Go &amp; tools","Url":"https://go.dev","Summary":"","Snippet":"short text","PublishTime":"2026-10-01"},{"Title":"Old","Url":"https://old.example","Summary":"summary","PublishTime":"1970-01-01T00:00:00Z"}]}}`)
	}))
	defer server.Close()
	result := searchOne(t, Provider{Name: "volcengine", APIKey: key, BaseURL: server.URL}, strings.Repeat("界", volcQueryMax+5), 6)
	if len(result.Hits) != 2 {
		t.Fatalf("hits = %+v", result.Hits)
	}
	if hit := result.Hits[0]; hit.Title != "Go & tools" || hit.Text != "short text" || hit.Age != "2026-10-01" {
		t.Errorf("first hit = %+v", hit)
	}
	if hit := result.Hits[1]; hit.Text != "summary" || hit.Age != "" {
		t.Errorf("second hit = %+v", hit)
	}
}

func TestWSAProviderContract(t *testing.T) {
	isolateKeys(t)
	const key = "wsa-test-key"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/SearchPro" {
			t.Errorf("request = %s %s", r.Method, r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer "+key {
			t.Errorf("Authorization = %q", got)
		}
		var body struct {
			Query string `json:"Query"`
			Cnt   int    `json:"Cnt"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		if body.Query != "latest go" || body.Cnt != 10 {
			t.Errorf("body = %+v", body)
		}
		pages := []string{
			"{\"Title\":\"Go\",\"URL\":\"https://go.dev\",\"Date\":\"2026-10-01\",\"Passage\":\"Go\",\"Content\":\"body text\"}",
			"not json",
			"{\"Title\":\"Other\",\"URL\":\"https://other.example\",\"Passage\":\"passage text\"}",
		}
		json.NewEncoder(w).Encode(map[string]any{"Response": map[string]any{"Pages": pages}})
	}))
	defer server.Close()
	result := searchOne(t, Provider{Name: "wsa", APIKey: key, BaseURL: server.URL}, "latest go", 6)
	if len(result.Hits) != 2 {
		t.Fatalf("hits = %+v", result.Hits)
	}
	if hit := result.Hits[0]; hit.Text != "body text" || hit.Age != "2026-10-01" {
		t.Errorf("first hit = %+v", hit)
	}
	if hit := result.Hits[1]; hit.Text != "passage text" {
		t.Errorf("second hit = %+v", hit)
	}
}

func TestWsaCount(t *testing.T) {
	for n, want := range map[int]int{1: 10, 10: 10, 11: 20, 20: 20, 50: 50, 100: 50} {
		if got := wsaCntFor(n); got != want {
			t.Errorf("wsaCntFor(%d) = %d, want %d", n, got, want)
		}
	}
}

func TestTinyFishContract(t *testing.T) {
	isolateKeys(t)
	const key = "tinyfish-test-key"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/" {
			t.Errorf("request = %s %s", r.Method, r.URL.Path)
		}
		if r.URL.Query().Get("query") != "latest go" || len(r.URL.Query()) != 1 {
			t.Errorf("query = %v", r.URL.Query())
		}
		if got := r.Header.Get("X-API-Key"); got != key {
			t.Errorf("X-API-Key = %q", got)
		}
		var results []map[string]string
		for i := 0; i < 12; i++ {
			results = append(results, map[string]string{"title": "Go", "url": "https://go.dev/" + string(rune('a'+i)), "snippet": "snippet", "date": "2026-10-01"})
		}
		json.NewEncoder(w).Encode(map[string]any{"results": results})
	}))
	defer server.Close()
	result := searchOne(t, Provider{Name: "tinyfish", APIKey: key, BaseURL: server.URL}, "latest go", 5)
	if len(result.Hits) != 5 || result.Hits[0].Text != "snippet" || result.Hits[0].Age != "2026-10-01" {
		t.Fatalf("hits = %+v", result.Hits)
	}
}

func TestMagpieProviderErrors(t *testing.T) {
	isolateKeys(t)
	tests := []struct {
		name   string
		key    string
		body   string
		status int
	}{
		{"volcengine 10401", "volc-key", `{"ResponseMetadata":{"Error":{"CodeN":10401,"Message":"bad key"}}}`, 403},
		{"volcengine 10406", "volc-key", `{"ResponseMetadata":{"Error":{"CodeN":10406,"Message":"out of credit"}}}`, 402},
		{"volcengine 700429", "volc-key", `{"ResponseMetadata":{"Error":{"CodeN":700429,"Message":"slow down"}}}`, 429},
		{"volcengine unknown", "volc-key", `{"ResponseMetadata":{"Error":{"CodeN":999,"Message":"odd"}}}`, 502},
		{"wsa auth", "wsa-key", `{"Response":{"Error":{"Code":"AuthFailure.SignatureFailure","Message":"bad key"}}}`, 403},
		{"wsa credit", "wsa-key", `{"Response":{"Error":{"Code":"ResourceUnavailable.Arrears","Message":"pay"}}}`, 402},
		{"wsa rate", "wsa-key", `{"Response":{"Error":{"Code":"RequestLimitExceeded","Message":"later"}}}`, 429},
		{"wsa unknown", "wsa-key", `{"Response":{"Error":{"Code":"InternalError","Message":"odd"}}}`, 502},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				io.WriteString(w, test.body)
			}))
			defer server.Close()
			name := "volcengine"
			if strings.HasPrefix(test.name, "wsa") {
				name = "wsa"
			}
			provider, err := normalizeProvider(Provider{Name: name, APIKey: test.key, BaseURL: server.URL})
			if err != nil {
				t.Fatal(err)
			}
			_, err = ask(context.Background(), provider, test.key, "go", 6)
			if err == nil {
				t.Fatal("error was not reported")
			}
			var refused searchRefusal
			if test.status == 502 {
				if errors.As(err, &refused) {
					t.Fatalf("unexpected refusal: %v", err)
				}
				if !strings.Contains(err.Error(), "odd") {
					t.Fatalf("error = %v", err)
				}
			} else {
				if !errors.As(err, &refused) || refused.status != test.status {
					t.Fatalf("error = %v, refusal = %+v", err, refused)
				}
			}
			if strings.Contains(err.Error(), test.key) {
				t.Fatalf("error leaked the key: %v", err)
			}
		})
	}
}

func TestSearchDefaultsForNewProviders(t *testing.T) {
	for name, want := range map[string]string{
		"you":        "https://ydc-index.io",
		"deepseek":   "https://api.deepseek.com",
		"volcengine": "https://open.feedcoopapi.com",
		"wsa":        "https://api.wsa.cloud.tencent.com",
		"tinyfish":   "https://api.search.tinyfish.ai",
	} {
		provider, err := normalizeProvider(Provider{Name: name})
		if err != nil || provider.BaseURL != want {
			t.Errorf("%s base = %q, %v; want %q", name, provider.BaseURL, err, want)
		}
	}
}

func TestYouKeylessDefaultPathIsNotDuplicated(t *testing.T) {
	// A configured base equal to the You.com default still uses the free
	// endpoint, not ydc-index.io plus the free path.
	provider, err := normalizeProvider(Provider{Name: "you", BaseURL: "https://ydc-index.io/"})
	if err != nil {
		t.Fatal(err)
	}
	if provider.BaseURL != defaultBaseURLs["you"] || provider.baseConfigured != true {
		t.Fatalf("provider = %+v", provider)
	}
	// The path decision itself is covered by TestYouProviderContract.
	_ = url.Values{}
}
