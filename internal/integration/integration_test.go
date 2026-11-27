package integration

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/tping/trendradar/internal/api"
	"github.com/tping/trendradar/internal/collector"
	"github.com/tping/trendradar/internal/config"
	"github.com/tping/trendradar/internal/connectors"
	"github.com/tping/trendradar/internal/database"
	"github.com/tping/trendradar/internal/domain"
	"github.com/tping/trendradar/internal/normalize"
	"github.com/tping/trendradar/internal/opportunity"
	"github.com/tping/trendradar/internal/sentiment"
	"github.com/tping/trendradar/internal/source"
	"github.com/tping/trendradar/internal/store"
)

func testDSN(t *testing.T) string {
	t.Helper()
	dsn := os.Getenv("TRENDRADAR_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set TRENDRADAR_TEST_DATABASE_URL to run integration tests")
	}
	return dsn
}

func newTestStore(t *testing.T) *store.Store {
	t.Helper()
	ctx := context.Background()
	pool, err := database.Connect(ctx, testDSN(t))
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	if err := database.Migrate(ctx, pool, log); err != nil {
		pool.Close()
		t.Fatalf("migrate: %v", err)
	}
	_, err = pool.Exec(ctx, `
		TRUNCATE event_evidence, opportunity_evidence, opportunities, sentiment_results,
		  event_snapshots, event_versions, cluster_reviews, event_entities, event_items,
		  events, item_metrics, source_items, source_runs, reports, audit_logs, jobs
		RESTART IDENTITY CASCADE`)
	if err != nil {
		pool.Close()
		t.Fatalf("truncate: %v", err)
	}
	_, err = pool.Exec(ctx, `
		DELETE FROM sources WHERE code NOT IN ('rss','hackernews','github','gdelt');
		UPDATE sources SET enabled = (code <> 'rss'),
		  authorization_status = CASE WHEN code='rss' THEN 'review_required' ELSE 'approved' END,
		  automated_access_allowed = true, storage_allowed = true,
		  next_run_at=NULL, last_attempt_at=NULL, last_success_at=NULL,
		  consecutive_failures=0, last_health_status='unknown', last_error=NULL, cursor='{}'::jsonb`)
	if err != nil {
		pool.Close()
		t.Fatalf("reset sources: %v", err)
	}
	st := store.New(pool)
	t.Cleanup(func() {
		st.Close()
	})
	return st
}

func discardLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func testItem(external, title, url string, published time.Time) normalize.Item {
	raw := source.RawItem{
		ExternalID: external, Title: title, URL: url, Summary: "summary for " + title,
		Language: "en", PublishedAt: &published,
		Metrics: map[string]float64{"score": 100},
	}
	return normalize.Normalize(raw, normalize.Options{
		SourceCode: "fake", StorageAllowed: true, CollectedAt: time.Now().UTC(),
	})
}

func createEvent(t *testing.T, st *store.Store, sourceID uuid.UUID, external, title, url string, published time.Time) (*domain.Event, uuid.UUID) {
	t.Helper()
	ctx := context.Background()
	item := testItem(external, title, url, published)
	itemID, _, err := st.UpsertItem(ctx, sourceID, item)
	if err != nil {
		t.Fatalf("upsert item: %v", err)
	}
	ev, err := st.CreateEventWithItem(ctx, store.NewEvent{
		Title: title, Category: "general", LanguageGroup: "en", Region: "global",
		Keywords: item.Keywords, Status: "discovered", Confidence: 1,
		Entities: item.Entities,
	}, itemID, 1, "test")
	if err != nil {
		t.Fatalf("create event: %v", err)
	}
	return ev, itemID
}

// fakeConnector lets the runner be tested without network access.
type fakeConnector struct {
	items  []source.RawItem
	cursor source.Cursor
	fail   error
}

func (f *fakeConnector) ID() string { return "fake" }
func (f *fakeConnector) Fetch(_ context.Context, cursor source.Cursor) (source.FetchResult, error) {
	if f.fail != nil {
		return source.FetchResult{}, f.fail
	}
	result := source.FetchResult{Items: f.items, FetchedAt: time.Now().UTC()}
	next := source.Cursor{"last_run": time.Now().UTC().Format(time.RFC3339)}
	result.NextCursor = &next
	return result, nil
}
func (f *fakeConnector) HealthCheck(context.Context) source.HealthResult {
	return source.HealthResult{Status: "healthy"}
}

func insertFakeSource(t *testing.T, st *store.Store) uuid.UUID {
	t.Helper()
	var id uuid.UUID
	err := st.Pool().QueryRow(context.Background(), `
		INSERT INTO sources(code, name, access_method, authorization_status, automated_access_allowed,
		                    storage_allowed, enabled, schedule_seconds, config)
		VALUES('fake','Fake Source','api','approved',true,true,true,600,'{}'::jsonb)
		ON CONFLICT (code) DO UPDATE SET enabled=true, authorization_status='approved'
		RETURNING id`).Scan(&id)
	if err != nil {
		t.Fatalf("insert fake source: %v", err)
	}
	return id
}

func TestRunnerAuthorizationIdempotencyAndClustering(t *testing.T) {
	st := newTestStore(t)
	ctx := context.Background()
	sourceID := insertFakeSource(t, st)

	now := time.Now().UTC()
	oldPub := now.Add(-5 * 24 * time.Hour)
	fake := &fakeConnector{items: []source.RawItem{
		{ExternalID: "1", Title: "AI startup launches new model", URL: "https://example.com/1",
			Summary: "A new model launched", Language: "en", PublishedAt: &oldPub,
			Metrics: map[string]float64{"score": 100}},
		{ExternalID: "2", Title: "AI startup launches new model", URL: "https://example.com/2",
			Summary: "More coverage of the same launch", Language: "en", PublishedAt: &oldPub,
			Metrics: map[string]float64{"score": 50}},
		{ExternalID: "3", Title: "北京发布新的交通管理政策", URL: "https://example.com/3",
			Language: "zh", PublishedAt: &now, Metrics: map[string]float64{"score": 10}},
	}}
	registry := connectors.Registry{"fake": func(source.Config) (source.Connector, error) {
		return fake, nil
	}}
	cfg := config.Config{
		UserAgent: "test-agent", SourceTimeout: 10 * time.Second,
		SchedulerTick: time.Second, JobTimeout: 30 * time.Second,
	}
	processor := collector.NewProcessor(st, sentiment.New(nil), opportunity.New(), discardLogger())
	snapshotter := collector.NewSnapshotter(st, discardLogger())
	runner := collector.NewRunner(st, registry, cfg, discardLogger(), processor, snapshotter)

	src, err := st.GetSourceByID(ctx, sourceID)
	if err != nil {
		t.Fatal(err)
	}
	if err := runner.RunSource(ctx, *src); err != nil {
		t.Fatalf("first run: %v", err)
	}

	events, _, err := st.ListEvents(ctx, store.ListEventsFilter{Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 2 {
		t.Fatalf("expected 2 events (same title merged, different story separate), got %d", len(events))
	}
	var merged *domain.Event
	for i := range events {
		if strings.Contains(events[i].Title, "AI startup") {
			merged = &events[i]
		}
	}
	if merged == nil || merged.ItemCount != 2 {
		t.Fatalf("expected merged event with 2 items, got %+v", merged)
	}
	items, err := st.ListEventItems(ctx, merged.ID, 50)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 2 {
		t.Fatalf("expected 2 linked items, got %d", len(items))
	}

	// Second identical run must be idempotent: same items, same events, no
	// duplicate event for older published items (content-time proximity).
	if err := runner.RunSource(ctx, *src); err != nil {
		t.Fatalf("second run: %v", err)
	}
	events2, _, err := st.ListEvents(ctx, store.ListEventsFilter{Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	if len(events2) != 2 {
		t.Fatalf("second run created duplicate events: %d", len(events2))
	}
	var itemCount int
	if err := st.Pool().QueryRow(ctx, `
		SELECT count(*) FROM source_items WHERE source_id=$1`, sourceID).Scan(&itemCount); err != nil {
		t.Fatal(err)
	}
	if itemCount != 3 {
		t.Fatalf("expected 3 source items after rerun, got %d", itemCount)
	}
	var reviews int
	if err := st.Pool().QueryRow(ctx, `SELECT count(*) FROM cluster_reviews`).Scan(&reviews); err != nil {
		t.Fatal(err)
	}
	if reviews != 0 {
		t.Fatalf("idempotent rerun must not create gray reviews, got %d", reviews)
	}

	runs, err := st.ListRuns(ctx, "fake", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(runs) != 2 || runs[0].Status != "success" {
		t.Fatalf("expected 2 successful runs, got %+v", runs)
	}
	var snapshots int
	if err := st.Pool().QueryRow(ctx, `SELECT count(*) FROM event_snapshots`).Scan(&snapshots); err != nil {
		t.Fatal(err)
	}
	if snapshots == 0 {
		t.Fatal("expected heat snapshots after collection")
	}
	var evidence int
	if err := st.Pool().QueryRow(ctx, `SELECT count(*) FROM event_evidence`).Scan(&evidence); err != nil {
		t.Fatal(err)
	}
	if evidence != 3 {
		t.Fatalf("expected one evidence row per linked item, got %d", evidence)
	}

	// Authorization enforcement.
	_, err = st.Pool().Exec(ctx, `UPDATE sources SET enabled=false WHERE id=$1`, sourceID)
	if err != nil {
		t.Fatal(err)
	}
	src, _ = st.GetSourceByID(ctx, sourceID)
	if err := runner.RunSource(ctx, *src); !errors.Is(err, collector.ErrNotAuthorized) {
		t.Fatalf("expected ErrNotAuthorized, got %v", err)
	}
}

func TestProcessorIsIdempotentForLinkedItem(t *testing.T) {
	st := newTestStore(t)
	ctx := context.Background()
	sourceID := insertFakeSource(t, st)
	now := time.Now().UTC()
	item := testItem("dup-1", "A unique item about widgets", "https://example.com/dup-1", now.Add(-2*time.Hour))
	itemID, _, err := st.UpsertItem(ctx, sourceID, item)
	if err != nil {
		t.Fatal(err)
	}
	processor := collector.NewProcessor(st, sentiment.New(nil), opportunity.New(), discardLogger())
	first, err := processor.AssignItem(ctx, itemID, item)
	if err != nil {
		t.Fatal(err)
	}
	second, err := processor.AssignItem(ctx, itemID, item)
	if err != nil {
		t.Fatal(err)
	}
	if first.EventID != second.EventID || second.Created {
		t.Fatalf("reprocessing must reuse the event: first=%+v second=%+v", first, second)
	}
	var links int
	if err := st.Pool().QueryRow(ctx, `
		SELECT count(*) FROM event_items WHERE source_item_id=$1`, itemID).Scan(&links); err != nil {
		t.Fatal(err)
	}
	if links != 1 {
		t.Fatalf("expected exactly one event link, got %d", links)
	}
}

func TestMergeSplitReviewAndAudit(t *testing.T) {
	st := newTestStore(t)
	ctx := context.Background()
	sourceID := insertFakeSource(t, st)
	now := time.Now().UTC()

	evA, itemA := createEvent(t, st, sourceID, "a", "Event A about widgets", "https://example.com/a", now)
	evB, itemB := createEvent(t, st, sourceID, "b", "Event B about gadgets", "https://example.com/b", now)

	merged, err := st.MergeEvents(ctx, evB.ID, evA.ID, "tester", "duplicate")
	if err != nil {
		t.Fatalf("merge: %v", err)
	}
	if merged.ItemCount != 2 || merged.SourceCount != 1 {
		t.Fatalf("unexpected merged stats: items=%d sources=%d", merged.ItemCount, merged.SourceCount)
	}
	if _, err := st.GetEvent(ctx, evB.ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("source event should be deleted, got %v", err)
	}
	var auditCount int
	if err := st.Pool().QueryRow(ctx, `
		SELECT count(*) FROM audit_logs WHERE action='event.merge'`).Scan(&auditCount); err != nil {
		t.Fatal(err)
	}
	if auditCount != 1 {
		t.Fatalf("expected merge audit, got %d", auditCount)
	}

	newEvent, err := st.SplitEvent(ctx, evA.ID, []uuid.UUID{itemA}, "Widget sub-event", "tester", "split")
	if err != nil {
		t.Fatalf("split: %v", err)
	}
	if newEvent.Title != "Widget sub-event" {
		t.Fatalf("unexpected split title %s", newEvent.Title)
	}
	evAAfter, err := st.GetEvent(ctx, evA.ID)
	if err != nil {
		t.Fatal(err)
	}
	if evAAfter.ItemCount != 1 {
		t.Fatalf("expected 1 item after split, got %d", evAAfter.ItemCount)
	}
	if err := st.Pool().QueryRow(ctx, `
		SELECT count(*) FROM audit_logs WHERE action='event.split'`).Scan(&auditCount); err != nil {
		t.Fatal(err)
	}
	if auditCount != 1 {
		t.Fatalf("expected split audit, got %d", auditCount)
	}
	_ = itemB

	// Gray-zone review: conservative event C, candidate A.
	evC, itemC := createEvent(t, st, sourceID, "c", "Event C about widgets", "https://example.com/c", now)
	candidate := evA.ID
	if err := st.CreateReview(ctx, itemC, &candidate, &evC.ID, 0.66, map[string]any{"score": 0.66}, "gray"); err != nil {
		t.Fatalf("create review: %v", err)
	}
	reviews, err := st.ListReviews(ctx, "pending", 10)
	if err != nil {
		t.Fatalf("list reviews: %v", err)
	}
	if len(reviews) != 1 || reviews[0].Item == nil || reviews[0].CandidateTitle == nil {
		t.Fatalf("unexpected reviews: %+v", reviews)
	}
	approved, err := st.ApproveReview(ctx, reviews[0].ID, "reviewer", "same event")
	if err != nil {
		t.Fatalf("approve review: %v", err)
	}
	if approved.ID != evA.ID {
		t.Fatalf("expected approval to target candidate event")
	}
	var itemInCandidate int
	if err := st.Pool().QueryRow(ctx, `
		SELECT count(*) FROM event_items WHERE event_id=$1 AND source_item_id=$2`,
		evA.ID, itemC).Scan(&itemInCandidate); err != nil {
		t.Fatal(err)
	}
	if itemInCandidate != 1 {
		t.Fatal("approved review should attach item to candidate event")
	}
	if _, err := st.GetEvent(ctx, evC.ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("auto-created event should be merged away, got %v", err)
	}
	var reviewAudit int
	if err := st.Pool().QueryRow(ctx, `
		SELECT count(*) FROM audit_logs WHERE action='cluster_review.approve'`).Scan(&reviewAudit); err != nil {
		t.Fatal(err)
	}
	if reviewAudit != 1 {
		t.Fatal("expected review audit")
	}
}

func TestEventFiltersAndCursor(t *testing.T) {
	st := newTestStore(t)
	ctx := context.Background()
	sourceID := insertFakeSource(t, st)
	now := time.Now().UTC()

	ev1, _ := createEvent(t, st, sourceID, "f1", "Filter event one", "https://example.com/f1", now)
	ev2, _ := createEvent(t, st, sourceID, "f2", "Filter event two", "https://example.com/f2", now.Add(-time.Hour))
	ev3, _ := createEvent(t, st, sourceID, "f3", "Filter event three", "https://example.com/f3", now.Add(-2*time.Hour))
	_, _ = st.Pool().Exec(ctx, `UPDATE events SET hot_score=0.9 WHERE id=$1`, ev1.ID)
	_, _ = st.Pool().Exec(ctx, `UPDATE events SET hot_score=0.5 WHERE id=$1`, ev2.ID)
	_, _ = st.Pool().Exec(ctx, `UPDATE events SET hot_score=0.1 WHERE id=$1`, ev3.ID)

	page, cursor, err := st.ListEvents(ctx, store.ListEventsFilter{Sort: "hot", Limit: 2})
	if err != nil {
		t.Fatal(err)
	}
	if len(page) != 2 || cursor == "" {
		t.Fatalf("unexpected page: %d cursor=%q", len(page), cursor)
	}
	if page[0].ID != ev1.ID || page[1].ID != ev2.ID {
		t.Fatal("hot sort order incorrect")
	}
	page2, next, err := st.ListEvents(ctx, store.ListEventsFilter{Sort: "hot", Limit: 2, Cursor: cursor})
	if err != nil {
		t.Fatal(err)
	}
	if len(page2) != 1 || page2[0].ID != ev3.ID || next != "" {
		t.Fatalf("cursor pagination incorrect: %+v next=%q", page2, next)
	}
}

func TestAPIAdminAuthorizationAndSourceApproval(t *testing.T) {
	st := newTestStore(t)
	cfg := config.Config{AdminKey: "secret-admin", AllowedOrigin: "*", RateLimitPerMin: 1000}
	router := api.NewRouter(st, cfg, discardLogger())
	server := httptest.NewServer(router)
	defer server.Close()

	do := func(method, path, key, body string) *http.Response {
		req, err := http.NewRequest(method, server.URL+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		if key != "" {
			req.Header.Set("X-Admin-Key", key)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return resp
	}

	resp := do("PATCH", "/api/v1/sources/rss", "", `{"enabled":true}`)
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 without admin key, got %d", resp.StatusCode)
	}
	resp.Body.Close()

	resp = do("PATCH", "/api/v1/sources/rss", "wrong", `{"enabled":true}`)
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 with wrong key, got %d", resp.StatusCode)
	}
	resp.Body.Close()

	resp = do("PATCH", "/api/v1/sources/rss", "secret-admin", `{"enabled":true}`)
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("enabling unapproved source must conflict, got %d", resp.StatusCode)
	}
	resp.Body.Close()

	resp = do("PATCH", "/api/v1/sources/rss", "secret-admin",
		`{"authorization_status":"approved","enabled":true,"automated_access_allowed":true,"storage_allowed":true,"reviewer_notes":"reviewed via test","reason":"test"}`)
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("approval failed: %d %s", resp.StatusCode, body)
	}
	resp.Body.Close()
	rss, err := st.GetSourceByCode(context.Background(), "rss")
	if err != nil || !rss.Enabled || rss.AuthorizationStatus != "approved" {
		t.Fatalf("rss not approved/enabled: %+v err=%v", rss, err)
	}

	resp = do("GET", "/api/v1/events", "", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("events endpoint failed: %d", resp.StatusCode)
	}
	var payload struct {
		Data []domain.Event `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()

	resp = do("GET", "/api/v1/events/not-a-uuid", "", "")
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid id, got %d", resp.StatusCode)
	}
	resp.Body.Close()
}

func TestReportUpsertAndDataset(t *testing.T) {
	st := newTestStore(t)
	ctx := context.Background()
	sourceID := insertFakeSource(t, st)
	now := time.Now().UTC()
	ev, _ := createEvent(t, st, sourceID, "r1", "Report event", "https://example.com/r1", now)
	if _, err := st.EnsureEvidenceForEvent(ctx, ev.ID); err != nil {
		t.Fatal(err)
	}
	start := now.Add(-1 * time.Hour)
	end := now.Add(1 * time.Hour)
	dataset, err := st.LoadReportDataset(ctx, "daily", start, end)
	if err != nil {
		t.Fatal(err)
	}
	if len(dataset.Events) != 1 || len(dataset.Evidence[ev.ID]) == 0 {
		t.Fatalf("unexpected dataset: events=%d evidence=%d", len(dataset.Events), len(dataset.Evidence[ev.ID]))
	}
	if dataset.MissingSources == nil {
		t.Fatal("expected missing source list")
	}

	report := domain.Report{
		ReportType: "daily", Title: "Test report", PeriodStart: &start, PeriodEnd: &end,
		ContentMarkdown: "# fact\n", Coverage: json.RawMessage(`{"event_count":1}`),
	}
	first, err := st.UpsertReport(ctx, report)
	if err != nil {
		t.Fatalf("upsert report: %v", err)
	}
	second, err := st.UpsertReport(ctx, report)
	if err != nil {
		t.Fatalf("upsert report again: %v", err)
	}
	if first.ID != second.ID {
		t.Fatal("report upsert must be idempotent for the same period")
	}
	exists, err := st.HasReportForPeriod(ctx, "daily", "", start)
	if err != nil || !exists {
		t.Fatalf("expected report for period, exists=%v err=%v", exists, err)
	}

	industry, err := st.LoadIndustryReportDataset(ctx, "report", start, end)
	if err != nil {
		t.Fatal(err)
	}
	if len(industry.Events) != 1 || industry.Topic != "report" {
		t.Fatalf("unexpected industry dataset: events=%d topic=%q", len(industry.Events), industry.Topic)
	}

	topicA, topicB := "AI", "security"
	reportA := domain.Report{
		ReportType: "industry", Topic: &topicA, Title: "AI report",
		PeriodStart: &start, PeriodEnd: &end, ContentMarkdown: "# AI\n",
		Coverage: json.RawMessage(`{"topic":"AI"}`),
	}
	reportB := reportA
	reportB.Topic = &topicB
	reportB.Title = "Security report"
	firstIndustry, err := st.UpsertReport(ctx, reportA)
	if err != nil {
		t.Fatalf("upsert industry report: %v", err)
	}
	secondIndustry, err := st.UpsertReport(ctx, reportA)
	if err != nil {
		t.Fatalf("upsert industry report again: %v", err)
	}
	if firstIndustry.ID != secondIndustry.ID {
		t.Fatal("industry report upsert must be idempotent per topic and period")
	}
	otherIndustry, err := st.UpsertReport(ctx, reportB)
	if err != nil {
		t.Fatalf("upsert second topic: %v", err)
	}
	if otherIndustry.ID == firstIndustry.ID {
		t.Fatal("different topics in the same period must produce separate reports")
	}
	if ok, err := st.HasReportForPeriod(ctx, "industry", "AI", start); err != nil || !ok {
		t.Fatalf("expected AI report, exists=%v err=%v", ok, err)
	}
}

func TestAPIReadAndAdminKeyModes(t *testing.T) {
	st := newTestStore(t)
	cfg := config.Config{APIKey: "read-key", AdminKey: "admin-key", AllowedOrigin: "*", RateLimitPerMin: 1000}
	server := httptest.NewServer(api.NewRouter(st, cfg, discardLogger()))
	defer server.Close()

	get := func(headers map[string]string) int {
		req, err := http.NewRequest(http.MethodGet, server.URL+"/api/v1/events", nil)
		if err != nil {
			t.Fatal(err)
		}
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		_, _ = io.Copy(io.Discard, resp.Body)
		return resp.StatusCode
	}

	if code := get(nil); code != http.StatusUnauthorized {
		t.Fatalf("expected 401 without read key, got %d", code)
	}
	if code := get(map[string]string{"X-API-Key": "read-key"}); code != http.StatusOK {
		t.Fatalf("expected 200 with read key, got %d", code)
	}
	if code := get(map[string]string{"X-Admin-Key": "admin-key"}); code != http.StatusOK {
		t.Fatalf("expected 200 with admin key only, got %d", code)
	}
	if code := get(map[string]string{"X-API-Key": "wrong"}); code != http.StatusUnauthorized {
		t.Fatalf("expected 401 with wrong read key, got %d", code)
	}

	req, err := http.NewRequest(http.MethodGet, server.URL+"/api/v1/sources", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("X-API-Key", "read-key")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if got := resp.Header.Get("Cache-Control"); got != "no-store" {
		t.Fatalf("API responses must not be cached, got Cache-Control %q", got)
	}
}

func TestAPIReportTypeValidationAndQueueing(t *testing.T) {
	st := newTestStore(t)
	cfg := config.Config{AllowedOrigin: "*", RateLimitPerMin: 1000}
	server := httptest.NewServer(api.NewRouter(st, cfg, discardLogger()))
	defer server.Close()

	post := func(body string) (int, map[string]any) {
		resp, err := http.Post(server.URL+"/api/v1/reports/generate", "application/json", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var out map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&out)
		return resp.StatusCode, out
	}

	if code, _ := post(`{"report_type":"bogus"}`); code != http.StatusBadRequest {
		t.Fatalf("expected 400 for unknown report type, got %d", code)
	}
	if code, _ := post(`{"report_type":"industry"}`); code != http.StatusBadRequest {
		t.Fatalf("expected 400 for industry report without topic, got %d", code)
	}
	code, out := post(`{"report_type":"industry","topic":"AI"}`)
	if code != http.StatusAccepted || out["topic"] != "AI" {
		t.Fatalf("industry queue failed: %d %#v", code, out)
	}
	if code, out := post(`{"report_type":"opportunity"}`); code != http.StatusAccepted {
		t.Fatalf("opportunity queue failed: %d %#v", code, out)
	}
	var count int
	if err := st.Pool().QueryRow(context.Background(), `
		SELECT count(*) FROM jobs WHERE kind='generate_report'`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 2 {
		t.Fatalf("expected two report jobs, got %d", count)
	}
}

func TestMergeAPIEnqueuesAnalysis(t *testing.T) {
	st := newTestStore(t)
	ctx := context.Background()
	sourceID := insertFakeSource(t, st)
	now := time.Now().UTC()
	evA, _ := createEvent(t, st, sourceID, "m1", "Merge API event A", "https://example.com/m1", now)
	evB, _ := createEvent(t, st, sourceID, "m2", "Merge API event B", "https://example.com/m2", now)

	cfg := config.Config{AdminKey: "admin-key", AllowedOrigin: "*", RateLimitPerMin: 1000}
	server := httptest.NewServer(api.NewRouter(st, cfg, discardLogger()))
	defer server.Close()

	body := `{"target_event_id":"` + evA.ID.String() + `","reason":"test merge"}`
	req, err := http.NewRequest(http.MethodPost, server.URL+"/api/v1/events/"+evB.ID.String()+"/merge-review", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Admin-Key", "admin-key")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		payload, _ := io.ReadAll(resp.Body)
		t.Fatalf("merge API failed: %d %s", resp.StatusCode, payload)
	}
	var jobCount int
	if err := st.Pool().QueryRow(ctx, `
		SELECT count(*) FROM jobs WHERE kind='analyze_event' AND event_id=$1`, evA.ID).Scan(&jobCount); err != nil {
		t.Fatal(err)
	}
	if jobCount != 1 {
		t.Fatalf("expected one analyze_event job, got %d", jobCount)
	}
}

func TestNativeStaticServing(t *testing.T) {
	st := newTestStore(t)
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "assets"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte("<!doctype html><title>SPA</title>"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "assets", "app.js"), []byte("console.log('ok')"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := config.Config{WebDir: dir, AllowedOrigin: "*", RateLimitPerMin: 1000}
	server := httptest.NewServer(api.NewRouter(st, cfg, discardLogger()))
	defer server.Close()

	get := func(path string) (int, string, string) {
		resp, err := http.Get(server.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(body), resp.Header.Get("Content-Type")
	}

	if code, body, ct := get("/"); code != http.StatusOK || body != "<!doctype html><title>SPA</title>" || !strings.Contains(ct, "text/html") {
		t.Fatalf("index failed: %d %q %q", code, body, ct)
	}
	if code, body, _ := get("/events/some-id"); code != http.StatusOK || !strings.Contains(body, "SPA") {
		t.Fatalf("SPA fallback failed: %d %q", code, body)
	}
	if code, body, ct := get("/assets/app.js"); code != http.StatusOK || body != "console.log('ok')" || !strings.Contains(ct, "javascript") {
		t.Fatalf("asset failed: %d %q %q", code, body, ct)
	}
	if code, _, ct := get("/assets/missing.js"); code != http.StatusNotFound || !strings.Contains(ct, "text/plain") {
		t.Fatalf("missing asset should 404, got %d %q", code, ct)
	}
	if code, body, ct := get("/api/v1/not-a-route"); code != http.StatusNotFound || !strings.Contains(ct, "application/json") || !strings.Contains(body, "not_found") {
		t.Fatalf("unknown API route should be JSON 404, got %d %q %q", code, body, ct)
	}
}
