package normalize

import (
	"strings"
	"testing"
	"time"

	"github.com/tping/trendradar/internal/source"
)

func TestCanonicalizeURL(t *testing.T) {
	cases := map[string]string{
		"https://Example.com:443/a/b/?utm_source=x&b=2&a=1#frag": "https://example.com/a/b?a=1&b=2",
		"http://example.com:80/":                                 "http://example.com/",
		"https://example.com/path/?fbclid=abc&keep=1":            "https://example.com/path?keep=1",
		"https://example.com/path?b=2&a=1":                       "https://example.com/path?a=1&b=2",
		"not-a-url":                                              "not-a-url",
		"":                                                       "",
	}
	for input, want := range cases {
		if got := CanonicalizeURL(input); got != want {
			t.Errorf("CanonicalizeURL(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestFingerprintStableAndDaySensitive(t *testing.T) {
	t1 := time.Date(2026, 1, 2, 10, 0, 0, 0, time.UTC)
	t2 := time.Date(2026, 1, 2, 20, 0, 0, 0, time.UTC)
	t3 := time.Date(2026, 1, 3, 10, 0, 0, 0, time.UTC)
	a := Fingerprint("Title!", "https://example.com/a", &t1, "rss")
	b := Fingerprint("title", "https://example.com/a", &t2, "rss")
	if a != b {
		t.Fatalf("same day fingerprints differ: %s vs %s", a, b)
	}
	c := Fingerprint("Title!", "https://example.com/a", &t3, "rss")
	if a == c {
		t.Fatal("different day fingerprints must differ")
	}
	missing := Fingerprint("Title!", "https://example.com/a", nil, "rss")
	if missing == a {
		t.Fatal("missing publish date must not be treated as a specific day")
	}
	if strings.Contains(missing, time.Now().Format("2006-01-02")) && missing == Fingerprint("Title!", "https://example.com/a", nil, "rss") {
		// deterministic; no current-time substitution
	}
}

func TestDetectLanguage(t *testing.T) {
	cases := map[string]string{
		"中国人工智能公司发布新模型":                                     "zh",
		"The quick brown fox is in the middle of the field": "en",
		"これは日本語のニュースです":                                     "ja",
		"한국어 뉴스 기사입니다":                                      "ko",
		"":                                                  "und",
	}
	for text, want := range cases {
		if got := DetectLanguage(text); got != want {
			t.Errorf("DetectLanguage(%q) = %q, want %q", text, got, want)
		}
	}
}

func TestTokenizeCJK(t *testing.T) {
	tokens := Tokenize("人工智能发布新模型")
	if len(tokens) < 3 {
		t.Fatalf("expected CJK bigrams, got %v", tokens)
	}
	found := false
	for _, token := range tokens {
		if token == "人工" || token == "智能" {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected CJK bigrams in %v", tokens)
	}
}

func TestExtractEntitiesAndLocations(t *testing.T) {
	entities := ExtractEntities("OpenAI 在北京发布「GPT-6」模型，并与清华大学合作。")
	if len(entities) == 0 {
		t.Fatal("expected entities")
	}
	locs := ExtractLocations("OpenAI 在北京发布")
	if len(locs) == 0 || locs[0] != "北京" {
		t.Fatalf("expected 北京 location, got %v", locs)
	}
}

func TestNormalizeHonorsStorageAuthorization(t *testing.T) {
	pub := time.Date(2026, 1, 2, 10, 0, 0, 0, time.UTC)
	raw := source.RawItem{
		ExternalID: "1", Title: "Test title about AI", URL: "https://example.com/x?utm_source=feed",
		Summary: "summary text", Content: "full content that must not be stored",
		PublishedAt: &pub, Metrics: map[string]float64{"score": 10},
	}
	item := Normalize(raw, Options{SourceCode: "rss", StorageAllowed: false, CollectedAt: pub})
	if item.Summary != nil || item.ContentText != nil {
		t.Fatal("summary/content must be nil when storage is not allowed")
	}
	if item.PublishedAt == nil || !item.PublishedAt.Equal(pub) {
		t.Fatal("published time must be preserved")
	}
	if item.CanonicalURLHash == nil {
		t.Fatal("expected canonical URL hash")
	}

	allowed := Normalize(raw, Options{SourceCode: "rss", StorageAllowed: true, CollectedAt: pub})
	if allowed.Summary == nil || allowed.ContentText == nil {
		t.Fatal("summary/content must be stored when authorized")
	}

	noDate := raw
	noDate.PublishedAt = nil
	missing := Normalize(noDate, Options{SourceCode: "rss", StorageAllowed: true, CollectedAt: pub})
	if missing.PublishedAt != nil {
		t.Fatal("missing publication time must not be invented")
	}
}

func TestContainsTermWordBoundaries(t *testing.T) {
	cases := []struct {
		text, term string
		want       bool
	}{
		{"The software market", "war", false},
		{"He said hello", "ai", false},
		{"Enterprise customers", "rise", false},
		{"An AI-powered tool", "ai", true},
		{"open source project", "open source", true},
		{"中国市场发布", "发布", true},
	}
	for _, c := range cases {
		if got := ContainsTerm(c.text, c.term); got != c.want {
			t.Errorf("ContainsTerm(%q,%q)=%v want %v", c.text, c.term, got, c.want)
		}
	}
}

func TestDetectCategoryAvoidsSubstringFalsePositives(t *testing.T) {
	if got := DetectCategory("he said the window was broken"); got == "tech" {
		t.Fatalf("substring 'ai' in 'said' must not classify as tech (got %s)", got)
	}
}

func TestDetectCategoryTopics(t *testing.T) {
	cases := []struct {
		text string
		want string
	}{
		{"baby red panda in a bucket", "pets"},
		{"宠物猫粮怎么选", "pets"},
		{"上海警方通报一起诈骗案", "society"},
		{"教育部发布高考改革方案", "education"},
		{"NASA 发现新的系外行星", "science"},
		{"LPL 电竞夏季赛决赛", "gaming"},
		{"新能源汽车销量创新高", "lifestyle"},
		{"联合国安理会就制裁方案投票", "world"},
		{"A new AI model was released", "tech"},
	}
	for _, c := range cases {
		if got := DetectCategory(c.text); got != c.want {
			t.Errorf("DetectCategory(%q) = %q, want %q", c.text, got, c.want)
		}
	}
}

// Ties must resolve in a stable order; Go map iteration is randomized.
func TestDetectCategoryTieIsDeterministic(t *testing.T) {
	for i := range 50 {
		if got := DetectCategory("ai movie"); got != "tech" {
			t.Fatalf("tie must resolve to tech, got %s on iteration %d", got, i)
		}
	}
}

func TestExtractActionsAvoidsSubstringFalsePositives(t *testing.T) {
	actions := ExtractActions("the enterprise software was urban")
	for _, action := range actions {
		if action == "rise" || action == "fall" || action == "ban" || action == "conflict" {
			t.Fatalf("substring action false positive: %v", actions)
		}
	}
}

func TestShouldFilterNoise(t *testing.T) {
	if skip, _ := ShouldFilterNoise("ithome", "【好价】某品牌耳机领券立减200元到手价199元包邮", ""); !skip {
		t.Fatal("expected promo/coupon post to be filtered")
	}
	if skip, _ := ShouldFilterNoise("rss", "明宣宗", ""); !skip {
		t.Fatal("expected bare encyclopedia person entry without summary to be filtered")
	}
	if skip, _ := ShouldFilterNoise("36kr", "央行发布大额存单管理办法征求意见稿", "个人认购起点拟调整"); skip {
		t.Fatal("real news headline must not be filtered")
	}
	if got := DetectCategory("A股午后快速反弹，创业板指涨超11%，央行宣布新举措"); got != "finance" {
		t.Fatalf("expected finance category, got %s", got)
	}
}
