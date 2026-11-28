// Command initdb creates the target PostgreSQL database if it does not exist
// yet and applies all embedded TrendRadar schema migrations and seed data.
// It uses pgx directly so local psql/createdb client tools are not required.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/tping/trendradar/internal/config"
	"github.com/tping/trendradar/internal/database"
	"github.com/tping/trendradar/internal/logging"
)

func main() {
	var (
		dsnFlag   = flag.String("dsn", "", "target PostgreSQL DSN (defaults to TRENDRADAR_DATABASE_URL / .env)")
		adminFlag = flag.String("admin-dsn", os.Getenv("TRENDRADAR_POSTGRES_ADMIN_URL"), "optional superuser/maintenance DSN used only when creating a missing database")
		dumpSQL   = flag.Bool("dump-sql", false, "print the standalone SQL initialization script to stdout without connecting")
		dbName    = flag.String("db-name", "trendradar", "database name used in --dump-sql comments")
	)
	flag.Parse()

	if *dumpSQL {
		sqlText, err := database.RenderInitSQL(*dbName)
		if err != nil {
			fmt.Fprintln(os.Stderr, "render init SQL failed:", err)
			os.Exit(1)
		}
		fmt.Print(sqlText)
		return
	}

	cfg, err := config.Load()
	if err != nil {
		fmt.Fprintln(os.Stderr, "load config failed:", err)
		os.Exit(1)
	}
	targetDSN := cfg.DatabaseURL
	if *dsnFlag != "" {
		targetDSN = *dsnFlag
	}
	log := logging.New(cfg.LogLevel)

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	created, name, err := database.EnsureDatabase(ctx, targetDSN, *adminFlag, log)
	if err != nil {
		fmt.Fprintf(os.Stderr, "database initialization failed: %v\n", err)
		fmt.Fprintln(os.Stderr, "hint: ensure PostgreSQL is running and TRENDRADAR_DATABASE_URL in .env has CREATE DATABASE privileges (or pass -admin-dsn).")
		os.Exit(1)
	}
	if created {
		fmt.Printf("✓ Created database %q\n", name)
	} else {
		fmt.Printf("✓ Database %q already exists\n", name)
	}

	pool, err := database.Connect(ctx, targetDSN)
	if err != nil {
		fmt.Fprintf(os.Stderr, "connect database %q failed: %v\n", name, err)
		os.Exit(1)
	}
	defer pool.Close()

	if err := database.Migrate(ctx, pool, log); err != nil {
		fmt.Fprintf(os.Stderr, "apply migrations failed: %v\n", err)
		os.Exit(1)
	}

	var tableCount, sourceCount, headlessCount int
	_ = pool.QueryRow(ctx, `SELECT count(*) FROM information_schema.tables WHERE table_schema = 'public'`).Scan(&tableCount)
	_ = pool.QueryRow(ctx, `SELECT count(*) FROM sources`).Scan(&sourceCount)
	_ = pool.QueryRow(ctx, `SELECT count(*) FROM sources WHERE access_method = 'headless_browser'`).Scan(&headlessCount)

	fmt.Printf("✓ Schema migrations applied (%d public tables ready)\n", tableCount)
	fmt.Printf("✓ Registered sources: %d total (%d headless_browser presets ready)\n", sourceCount, headlessCount)
}
