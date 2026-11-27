// Command reclassify recomputes event categories from their linked item text.
// It is a one-off maintenance tool: run it after changing the category keyword
// tables so existing events benefit without waiting for new items.
package main

import (
	"context"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/tping/trendradar/internal/config"
	"github.com/tping/trendradar/internal/database"
	"github.com/tping/trendradar/internal/normalize"
	"github.com/tping/trendradar/internal/store"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "reclassify:", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	pool, err := database.Connect(ctx, cfg.DatabaseURL)
	if err != nil {
		return fmt.Errorf("connect database: %w", err)
	}
	defer pool.Close()

	st := store.New(pool)
	defer st.Close()

	rows, err := st.ListEventReclassifyInputs(ctx)
	if err != nil {
		return fmt.Errorf("list events: %w", err)
	}

	updates := make([]store.EventCategoryUpdate, 0, len(rows))
	counts := make(map[string]int)
	for _, row := range rows {
		text := strings.ToLower(strings.Join([]string{row.Title, row.Summary, row.ItemText}, " "))
		category := normalize.DetectCategory(text)
		counts[category]++
		if row.Category == nil || *row.Category != category {
			updates = append(updates, store.EventCategoryUpdate{ID: row.ID, Category: category})
		}
	}

	updated, err := st.UpdateEventCategories(ctx, updates)
	if err != nil {
		return fmt.Errorf("update categories: %w", err)
	}

	fmt.Printf("events scanned: %d\n", len(rows))
	fmt.Printf("events updated: %d\n", updated)
	categories := make([]string, 0, len(counts))
	for category := range counts {
		categories = append(categories, category)
	}
	sort.Strings(categories)
	for _, category := range categories {
		fmt.Printf("  %-14s %d\n", category, counts[category])
	}
	return nil
}
