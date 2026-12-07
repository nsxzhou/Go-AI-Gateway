package store

import (
	"context"
	"database/sql"
	"os"
	"testing"
	"time"
)

func TestMigrationsRepeatabilityAndSchema(t *testing.T) {
	dsn := os.Getenv("GATEWAY_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("GATEWAY_TEST_POSTGRES_DSN not set; skipping PostgreSQL migration integration test")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	// Ensure clean baseline even if previous test left schema behind.
	db, provider, err := openMigrationProvider(ctx, dsn)
	if err != nil {
		t.Fatalf("openMigrationProvider failed: %v", err)
	}
	defer db.Close()

	if _, err := provider.DownTo(ctx, 0); err != nil {
		t.Fatalf("reset migrations DownTo(0) failed: %v", err)
	}

	firstUp, err := MigrateUp(ctx, dsn)
	if err != nil {
		t.Fatalf("first MigrateUp failed: %v", err)
	}
	if len(firstUp) == 0 {
		t.Fatal("expected at least one migration applied on clean database")
	}

	// Idempotency check: running MigrateUp again should apply zero migrations.
	secondUp, err := MigrateUp(ctx, dsn)
	if err != nil {
		t.Fatalf("second MigrateUp failed: %v", err)
	}
	if len(secondUp) != 0 {
		t.Fatalf("expected 0 migrations on idempotent rerun, got %d", len(secondUp))
	}

	if _, err := MigrateDown(ctx, dsn); err != nil {
		t.Fatalf("MigrateDown failed: %v", err)
	}
	if _, err := MigrateUp(ctx, dsn); err != nil {
		t.Fatalf("re-apply MigrateUp after Down failed: %v", err)
	}

	expectedTables := []string{
		"admin_users",
		"tenants",
		"virtual_keys",
		"models",
		"channels",
		"routes",
		"ledger_entries",
	}
	for _, tbl := range expectedTables {
		var exists bool
		err := db.QueryRowContext(ctx,
			`SELECT EXISTS (
				SELECT 1 FROM information_schema.tables
				WHERE table_schema = 'public' AND table_name = $1
			)`, tbl).Scan(&exists)
		if err != nil || !exists {
			t.Fatalf("table %q existence check failed (exists=%v, err=%v)", tbl, exists, err)
		}
	}

	assertNullableColumn(t, ctx, db, "tenants", "total_quota_tokens", true)
	assertNullableColumn(t, ctx, db, "ledger_entries", "model_id", true)
	assertNullableColumn(t, ctx, db, "ledger_entries", "channel_id", true)
	assertNullableColumn(t, ctx, db, "routes", "protocol_mode", false)
	assertColumnMissing(t, ctx, db, "channels", "protocol_mode")
	assertColumnMissing(t, ctx, db, "ledger_entries", "cost_usd")
	assertColumnMissing(t, ctx, db, "routes", "price_multiplier")
	assertColumnMissing(t, ctx, db, "models", "input_price_per_1m")

	expectedIndexes := []string{
		"idx_virtual_keys_tenant_id",
		"idx_routes_model_id",
		"idx_ledger_entries_tenant_created",
		"idx_ledger_entries_vkey_created",
		"idx_ledger_entries_created",
	}
	for _, idx := range expectedIndexes {
		var exists bool
		err := db.QueryRowContext(ctx,
			`SELECT EXISTS (
				SELECT 1 FROM pg_indexes
				WHERE schemaname = 'public' AND indexname = $1
			)`, idx).Scan(&exists)
		if err != nil || !exists {
			t.Fatalf("index %q existence check failed (exists=%v, err=%v)", idx, exists, err)
		}
	}
}

func assertNullableColumn(t *testing.T, ctx context.Context, db *sql.DB, table, col string, wantNullable bool) {
	t.Helper()
	var isNullable string
	err := db.QueryRowContext(ctx,
		`SELECT is_nullable FROM information_schema.columns
		WHERE table_schema = 'public' AND table_name = $1 AND column_name = $2`,
		table, col,
	).Scan(&isNullable)
	if err != nil {
		t.Fatalf("query column %s.%s failed: %v", table, col, err)
	}
	got := isNullable == "YES"
	if got != wantNullable {
		t.Fatalf("column %s.%s nullable = %v, want %v", table, col, got, wantNullable)
	}
}

func assertColumnMissing(t *testing.T, ctx context.Context, db *sql.DB, table, col string) {
	t.Helper()
	var exists bool
	err := db.QueryRowContext(ctx,
		`SELECT EXISTS (
			SELECT 1 FROM information_schema.columns
			WHERE table_schema = 'public' AND table_name = $1 AND column_name = $2
		)`, table, col,
	).Scan(&exists)
	if err != nil || exists {
		t.Fatalf("column %s.%s should not exist (exists=%v, err=%v)", table, col, exists, err)
	}
}
