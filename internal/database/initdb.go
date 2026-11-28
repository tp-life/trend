package database

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

var validDBNameRE = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_-]{0,62}$`)

// EnsureDatabase ensures the target database in targetDSN exists, creating it
// via the maintenance database ("postgres" or "template1", or explicit adminDSN)
// when missing. No external psql/createdb binary is required.
func EnsureDatabase(ctx context.Context, targetDSN, adminDSN string, log *slog.Logger) (bool, string, error) {
	targetCfg, err := pgx.ParseConfig(strings.TrimSpace(targetDSN))
	if err != nil {
		return false, "", fmt.Errorf("parse target database URL: %w", err)
	}
	dbName := strings.TrimSpace(targetCfg.Database)
	if dbName == "" {
		return false, "", fmt.Errorf("database name is empty in TRENDRADAR_DATABASE_URL")
	}
	if !validDBNameRE.MatchString(dbName) {
		return false, "", fmt.Errorf("unsafe database name %q: must match %s", dbName, validDBNameRE.String())
	}

	// Fast path: try connecting directly to targetDSN first.
	probeCtx, cancelProbe := context.WithTimeout(ctx, 5*time.Second)
	conn, err := pgx.ConnectConfig(probeCtx, targetCfg)
	cancelProbe()
	if err == nil {
		_ = conn.Close(ctx)
		return false, dbName, nil
	}

	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code != "3D000" {
		// Connection/authentication error unrelated to missing database.
		return false, dbName, fmt.Errorf("connect target database %q: %w", dbName, err)
	}

	adminConn, err := connectAdmin(ctx, targetCfg, adminDSN)
	if err != nil {
		return false, dbName, err
	}
	defer func() { _ = adminConn.Close(ctx) }()

	var exists bool
	if err := adminConn.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM pg_database WHERE datname = $1)`, dbName).Scan(&exists); err != nil {
		return false, dbName, fmt.Errorf("check pg_database for %q: %w", dbName, err)
	}
	if exists {
		return false, dbName, nil
	}

	quoted := `"` + strings.ReplaceAll(dbName, `"`, `""`) + `"`
	createSQL := fmt.Sprintf("CREATE DATABASE %s WITH ENCODING 'UTF8'", quoted)
	if _, err := adminConn.Exec(ctx, createSQL); err != nil {
		return false, dbName, fmt.Errorf("create database %q: %w", dbName, err)
	}
	if log != nil {
		log.Info("database created", "database", dbName)
	}
	return true, dbName, nil
}

func connectAdmin(ctx context.Context, targetCfg *pgx.ConnConfig, adminDSN string) (*pgx.Conn, error) {
	if s := strings.TrimSpace(adminDSN); s != "" {
		cfg, err := pgx.ParseConfig(s)
		if err != nil {
			return nil, fmt.Errorf("parse admin database URL: %w", err)
		}
		conn, err := pgx.ConnectConfig(ctx, cfg)
		if err != nil {
			return nil, fmt.Errorf("connect admin database: %w", err)
		}
		return conn, nil
	}

	var lastErr error
	for _, maintDB := range []string{"postgres", "template1"} {
		cfg := targetCfg.Copy()
		cfg.Database = maintDB
		connCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
		conn, err := pgx.ConnectConfig(connCtx, cfg)
		cancel()
		if err == nil {
			return conn, nil
		}
		lastErr = err
	}
	return nil, fmt.Errorf("connect maintenance database (postgres/template1): %w", lastErr)
}

// RenderInitSQL assembles a complete standalone SQL initialization script from
// all embedded migrations, including schema_migrations bookkeeping so the Go
// API/Worker startup migrator recognizes all applied versions.
func RenderInitSQL(dbName string) (string, error) {
	if dbName == "" {
		dbName = "trendradar"
	}
	entries, err := fs.ReadDir(migrationFS, "migrations")
	if err != nil {
		return "", fmt.Errorf("read embedded migrations: %w", err)
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".sql") {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)

	var b strings.Builder
	b.WriteString("-- ============================================================================\n")
	b.WriteString("-- TrendRadar 新数据库完整初始化脚本 (PostgreSQL 16+)\n")
	b.WriteString("--\n")
	b.WriteString("-- 使用方式 A（推荐，无需安装 psql，自动建库 + 建表 + 写入初始数据源）：\n")
	b.WriteString("--   make init-db\n")
	b.WriteString("--   或 ./scripts/init-db.sh\n")
	b.WriteString("--\n")
	b.WriteString("-- 使用方式 B（在 Navicat / DBeaver / DataGrip / pgAdmin 中手动执行）：\n")
	b.WriteString("--   第 1 步：先在默认 postgres 库执行下面这句创建数据库（若已创建可跳过）：\n")
	b.WriteString(fmt.Sprintf("--     CREATE DATABASE %s WITH ENCODING 'UTF8';\n", dbName))
	b.WriteString(fmt.Sprintf("--   第 2 步：连接到新建的 %s 数据库，全选并执行本脚本全部内容。\n", dbName))
	b.WriteString("--\n")
	b.WriteString("-- 使用方式 C（命令行 psql）：\n")
	b.WriteString(fmt.Sprintf("--   psql -U postgres -c \"CREATE DATABASE %s WITH ENCODING 'UTF8';\"\n", dbName))
	b.WriteString(fmt.Sprintf("--   psql -U postgres -d %s -v ON_ERROR_STOP=1 -f scripts/init-db.sql\n", dbName))
	b.WriteString("-- ============================================================================\n\n")

	b.WriteString("BEGIN;\n\n")
	b.WriteString("CREATE TABLE IF NOT EXISTS schema_migrations (\n")
	b.WriteString("    version TEXT PRIMARY KEY,\n")
	b.WriteString("    applied_at TIMESTAMPTZ NOT NULL DEFAULT now()\n")
	b.WriteString(");\n\n")

	for _, name := range names {
		body, err := fs.ReadFile(migrationFS, "migrations/"+name)
		if err != nil {
			return "", fmt.Errorf("read migration %s: %w", name, err)
		}
		b.WriteString("-- ----------------------------------------------------------------------------\n")
		b.WriteString("-- Migration: " + name + "\n")
		b.WriteString("-- ----------------------------------------------------------------------------\n")
		b.WriteString(strings.TrimSpace(string(body)))
		b.WriteString("\n\n")
		escaped := strings.ReplaceAll(name, "'", "''")
		b.WriteString(fmt.Sprintf("INSERT INTO schema_migrations(version) VALUES ('%s') ON CONFLICT (version) DO NOTHING;\n\n", escaped))
	}

	b.WriteString("COMMIT;\n")
	return b.String(), nil
}
