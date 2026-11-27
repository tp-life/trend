package hackernews

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestFetchStories(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/topstories.json", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("[1,2]"))
	})
	mux.HandleFunc("/newstories.json", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("[2,3]"))
	})
	for id := 1; id <= 3; id++ {
		itemID := id
		mux.HandleFunc(fmt.Sprintf("/item/%d.json", id), func(w http.ResponseWriter, _ *http.Request) {
			if itemID == 3 {
				_, _ = w.Write([]byte(`{"id":3,"type":"comment","time":1767355200,"text":"ignored"}`))
				return
			}
			_, _ = w.Write([]byte(fmt.Sprintf(
				`{"id":%d,"type":"story","by":"alice","time":1767355200,"title":"Story %d","url":"https://example.com/%d","score":%d,"descendants":%d}`,
				itemID, itemID, itemID, 10*itemID, 2*itemID)))
		})
	}
	server := httptest.NewServer(mux)
	defer server.Close()

	connector := NewWithClient([]string{"topstories", "newstories"}, 30, "ua", server.Client())
	connector.base = server.URL
	result, err := connector.Fetch(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Items) != 2 {
		t.Fatalf("expected 2 stories (comment filtered), got %d", len(result.Items))
	}
	scores := map[float64]bool{}
	for _, item := range result.Items {
		scores[item.Metrics["score"]] = true
	}
	if !scores[10] || !scores[20] {
		t.Fatalf("unexpected metrics: %+v", scores)
	}
	if result.NextCursor == nil {
		t.Fatal("expected cursor")
	}
}
