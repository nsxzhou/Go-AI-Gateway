package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	"github.com/nsxzhou/go-ai-mcp-gateway/migrations"
)

func openMigrationProvider(ctx context.Context, dsn string) (*sql.DB, *goose.Provider, error) {
	if strings.TrimSpace(dsn) == "" {
		return nil, nil, errors.New("postgres dsn must not be empty")
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		return nil, nil, fmt.Errorf("open postgres connection: %w", err)
	}
	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return nil, nil, fmt.Errorf("ping postgres: %w", err)
	}
	provider, err := goose.NewProvider(goose.DialectPostgres, db, migrations.FS)
	if err != nil {
		_ = db.Close()
		return nil, nil, fmt.Errorf("create goose provider: %w", err)
	}
	return db, provider, nil
}

// MigrateUp applies all pending PostgreSQL schema migrations idempotently.
func MigrateUp(ctx context.Context, dsn string) ([]*goose.MigrationResult, error) {
	db, provider, err := openMigrationProvider(ctx, dsn)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	return provider.Up(ctx)
}

// MigrateDown rolls back the most recently applied PostgreSQL schema migration.
func MigrateDown(ctx context.Context, dsn string) (*goose.MigrationResult, error) {
	db, provider, err := openMigrationProvider(ctx, dsn)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	return provider.Down(ctx)
}

// MigrateStatus returns the current applied/pending status for every embedded migration.
func MigrateStatus(ctx context.Context, dsn string) ([]*goose.MigrationStatus, error) {
	db, provider, err := openMigrationProvider(ctx, dsn)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	return provider.Status(ctx)
}
