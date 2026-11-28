package browser

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestDetectExecutableAndInspect(t *testing.T) {
	st := Inspect(Config{Headless: true, Timeout: 30 * time.Second, MaxConcurrency: 2})
	if st.Mode == "" {
		t.Fatal("expected non-empty mode")
	}
	if st.MaxConcurrency != 2 || st.TimeoutSeconds != 30 {
		t.Fatalf("unexpected status: %+v", st)
	}
}

func TestLiveHeadlessChromeRendersDynamicJS(t *testing.T) {
	if _, err := DetectExecutable(""); err != nil {
		t.Skipf("no local Chrome/Chromium installed: %v", err)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(`<!doctype html>
<html>
<head><meta charset="utf-8"><title>Dynamic Hot Board</title></head>
<body>
  <div id="app">loading...</div>
  <script>
    setTimeout(() => {
      document.getElementById('app').innerHTML =
        '<ul class="hot-list">' +
        '<li><a href="/item/1">动态渲染热点一</a><span class="score">12.5万</span></li>' +
        '<li><a href="/item/2">动态渲染热点二</a><span class="score">8900</span></li>' +
        '</ul>';
    }, 150);
  </script>
</body>
</html>`))
	}))
	defer srv.Close()

	client := NewClient(Config{
		Headless:       true,
		Timeout:        25 * time.Second,
		MaxConcurrency: 1,
	})
	resp, err := client.FetchPage(context.Background(), FetchRequest{
		URL:          srv.URL,
		WaitSelector: ".hot-list li",
		WaitMS:       200,
		ExtractJS: `(() => Array.from(document.querySelectorAll('.hot-list li')).map((li, i) => ({
			title: li.querySelector('a').innerText.trim(),
			url: new URL(li.querySelector('a').getAttribute('href'), location.href).href,
			score: li.querySelector('.score').innerText.trim(),
			rank: i + 1
		})))()`,
	})
	if err != nil {
		t.Fatalf("FetchPage failed: %v", err)
	}
	if resp.Title != "Dynamic Hot Board" {
		t.Fatalf("unexpected page title: %q", resp.Title)
	}
	var items []struct {
		Title string `json:"title"`
		URL   string `json:"url"`
		Score string `json:"score"`
		Rank  int    `json:"rank"`
	}
	if err := json.Unmarshal(resp.Extracted, &items); err != nil {
		t.Fatalf("unmarshal extracted: %v (%s)", err, string(resp.Extracted))
	}
	if len(items) != 2 || items[0].Title != "动态渲染热点一" || items[0].Score != "12.5万" {
		t.Fatalf("unexpected extracted items: %+v", items)
	}
}
