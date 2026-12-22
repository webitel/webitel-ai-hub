package migrations

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"os"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"github.com/pressly/goose/v3/database"
)

// These tests run the migrations on a real PostgreSQL 18 (uuidv7() is built in
// since 18) in a throwaway database. They are skipped without POSTGRES_DSN:
//
//	podman compose up -d
//	POSTGRES_DSN='postgres://postgres:postgres@127.0.0.1:54329/webitel?sslmode=disable' go test ./migrations/

const dsnEnv = "POSTGRES_DSN"

func TestSchema(t *testing.T) {
	db := newMigratedDB(t)

	// Models: 1 is an llm, 2 an embedding.
	llm := insertModel(t, db, 1, "test-llm")
	emb := insertModel(t, db, 4, "test-embedding")

	t.Run("config and provider_options are not defaulted by the database", func(t *testing.T) {
		conn := insertConnection(t, db, 1, "conn-defaults")
		insertProfile(t, db, 1, conn, "profile-defaults", 1, llm)

		var (
			configNull, optionsNull bool
			state                   int
			storageDisabled         bool
		)

		err := db.QueryRow(`SELECT config IS NULL, provider_options IS NULL, state, provider_storage_disabled
			FROM ai.profile WHERE domain_id = 1 AND name = 'profile-defaults'`).
			Scan(&configNull, &optionsNull, &state, &storageDisabled)
		if err != nil {
			t.Fatal(err)
		}

		if !configNull || !optionsNull {
			t.Fatalf("config null = %v, provider_options null = %v, want both true", configNull, optionsNull)
		}

		if state != 1 || storageDisabled {
			t.Fatalf("state = %d, provider_storage_disabled = %v, want 1 and false", state, storageDisabled)
		}
	})

	t.Run("profile cannot use a connection of another domain", func(t *testing.T) {
		conn := insertConnection(t, db, 2, "conn-other-domain")

		_, err := execProfile(db, 3, conn, "profile-wrong-domain", 1, llm, "")
		requireConstraint(t, err, "profile_connection_fk")
	})

	t.Run("fallback cannot be a profile of another domain", func(t *testing.T) {
		conn4 := insertConnection(t, db, 4, "conn-fb-4")
		conn5 := insertConnection(t, db, 5, "conn-fb-5")
		target := insertProfile(t, db, 4, conn4, "fb-target", 1, llm)

		_, err := execProfile(db, 5, conn5, "fb-source", 1, llm, target)
		requireConstraint(t, err, "profile_fallback_fk")
	})

	t.Run("profile cannot be its own fallback", func(t *testing.T) {
		conn := insertConnection(t, db, 6, "conn-self")
		id := insertProfile(t, db, 6, conn, "self", 1, llm)

		_, err := db.Exec(`UPDATE ai.profile SET fallback_profile_id = id WHERE id = $1`, id)
		requireConstraint(t, err, "profile_no_self_fallback_chk")
	})

	t.Run("deleting a fallback profile clears only fallback_profile_id", func(t *testing.T) {
		conn := insertConnection(t, db, 7, "conn-delete-fb")
		target := insertProfile(t, db, 7, conn, "delete-target", 1, llm)

		_, err := execProfile(db, 7, conn, "delete-source", 1, llm, target)
		if err != nil {
			t.Fatal(err)
		}

		if _, err := db.Exec(`DELETE FROM ai.profile WHERE id = $1`, target); err != nil {
			t.Fatalf("delete fallback profile: %v", err)
		}

		var (
			domain       int64
			fallbackNull bool
		)

		err = db.QueryRow(`SELECT domain_id, fallback_profile_id IS NULL
			FROM ai.profile WHERE domain_id = 7 AND name = 'delete-source'`).Scan(&domain, &fallbackNull)
		if err != nil {
			t.Fatal(err)
		}

		if domain != 7 || !fallbackNull {
			t.Fatalf("domain_id = %d, fallback null = %v, want 7 and true", domain, fallbackNull)
		}
	})

	t.Run("connection with profiles cannot be deleted", func(t *testing.T) {
		conn := insertConnection(t, db, 8, "conn-restrict")
		insertProfile(t, db, 8, conn, "restrict-profile", 1, llm)

		_, err := db.Exec(`DELETE FROM ai.connection WHERE id = $1`, conn)
		requireConstraint(t, err, "profile_connection_fk")
	})

	t.Run("one active default profile per domain and type", func(t *testing.T) {
		conn := insertConnection(t, db, 9, "conn-default")

		if _, err := db.Exec(`INSERT INTO ai.profile (domain_id, connection_id, name, type, model_id, is_default)
			VALUES (9, $1, 'default-1', 1, $2, true)`, conn, llm); err != nil {
			t.Fatal(err)
		}

		_, err := db.Exec(`INSERT INTO ai.profile (domain_id, connection_id, name, type, model_id, is_default)
			VALUES (9, $1, 'default-2', 1, $2, true)`, conn, llm)
		requireConstraint(t, err, "profile_default_uniq")

		// A disabled default and a default of another type do not clash.
		if _, err := db.Exec(`INSERT INTO ai.profile (domain_id, connection_id, name, type, model_id, is_default, state)
			VALUES (9, $1, 'default-disabled', 1, $2, true, 2)`, conn, llm); err != nil {
			t.Fatalf("disabled default: %v", err)
		}
	})

	t.Run("content capture mode and ttl are set together", func(t *testing.T) {
		conn := insertConnection(t, db, 10, "conn-capture")
		id := insertProfile(t, db, 10, conn, "capture", 1, llm)

		_, err := db.Exec(`UPDATE ai.profile SET content_capture_ttl_days = 7 WHERE id = $1`, id)
		requireConstraint(t, err, "profile_content_capture_chk")

		_, err = db.Exec(`UPDATE ai.profile SET content_capture_mode = 1, content_capture_ttl_days = 0 WHERE id = $1`, id)
		requireConstraint(t, err, "profile_content_capture_chk")

		if _, err := db.Exec(`UPDATE ai.profile SET content_capture_mode = 2, content_capture_ttl_days = 7 WHERE id = $1`, id); err != nil {
			t.Fatalf("valid content capture: %v", err)
		}
	})

	t.Run("embedding profile needs dimensions", func(t *testing.T) {
		conn := insertConnection(t, db, 11, "conn-embedding")

		_, err := execProfile(db, 11, conn, "embedding", 4, emb, "")
		requireConstraint(t, err, "profile_embedding_dims_chk")
	})

	t.Run("model natural key is unique", func(t *testing.T) {
		_, err := db.Exec(`INSERT INTO ai.model (provider, tier, type, name, unit_type)
			VALUES ('test', 1, 1, 'test-llm', 1)`)
		requireConstraint(t, err, "model_natural_key_uniq")
	})

	t.Run("model used by a profile cannot be deleted", func(t *testing.T) {
		_, err := db.Exec(`DELETE FROM ai.model WHERE id = $1`, llm)
		requireConstraint(t, err, "profile_model_id_fkey")
	})
}

func TestMigrationsDown(t *testing.T) {
	db := newMigratedDB(t)

	provider := newProvider(t, db)

	if _, err := provider.DownTo(context.Background(), 0); err != nil {
		t.Fatalf("down: %v", err)
	}

	var exists bool
	if err := db.QueryRow(`SELECT to_regnamespace('ai') IS NOT NULL`).Scan(&exists); err != nil {
		t.Fatal(err)
	}

	if exists {
		t.Fatal("schema ai still exists after the down migrations")
	}
}

// newMigratedDB creates a throwaway database and applies every migration.
func newMigratedDB(t *testing.T) *sql.DB {
	t.Helper()

	dsn := os.Getenv(dsnEnv)
	if dsn == "" {
		t.Skipf("%s is not set: start PostgreSQL 18 (compose.yaml) to run the migration tests", dsnEnv)
	}

	conf, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatalf("parse %s: %v", dsnEnv, err)
	}

	admin := stdlib.OpenDB(*conf.ConnConfig)

	suffix := make([]byte, 6)
	if _, err := rand.Read(suffix); err != nil {
		t.Fatal(err)
	}

	name := "ai_hub_test_" + hex.EncodeToString(suffix)
	if _, err := admin.Exec("CREATE DATABASE " + name); err != nil {
		_ = admin.Close()

		t.Fatalf("create database: %v", err)
	}

	conf.ConnConfig.Database = name
	db := stdlib.OpenDB(*conf.ConnConfig)

	t.Cleanup(func() {
		_ = db.Close()
		_, _ = admin.Exec("DROP DATABASE " + name + " WITH (FORCE)")
		_ = admin.Close()
	})

	if _, err := newProvider(t, db).Up(context.Background()); err != nil {
		t.Fatalf("up: %v", err)
	}

	return db
}

func newProvider(t *testing.T, db *sql.DB) *goose.Provider {
	t.Helper()

	store, err := database.NewStore(database.DialectPostgres, SchemaVersionTable)
	if err != nil {
		t.Fatal(err)
	}

	provider, err := goose.NewProvider(goose.DialectCustom, db, EmbedMigrations, goose.WithStore(store))
	if err != nil {
		t.Fatal(err)
	}

	return provider
}

func insertConnection(t *testing.T, db *sql.DB, domain int64, name string) string {
	t.Helper()

	var id string

	err := db.QueryRow(`INSERT INTO ai.connection (domain_id, name, provider, tier, mode)
		VALUES ($1, $2, 'openai', 1, 2) RETURNING id::text`, domain, name).Scan(&id)
	if err != nil {
		t.Fatalf("insert connection %s: %v", name, err)
	}

	return id
}

func insertModel(t *testing.T, db *sql.DB, typ int, name string) string {
	t.Helper()

	var id string

	err := db.QueryRow(`INSERT INTO ai.model (provider, tier, type, name, unit_type)
		VALUES ('test', 1, $1, $2, 1) RETURNING id::text`, typ, name).Scan(&id)
	if err != nil {
		t.Fatalf("insert model %s: %v", name, err)
	}

	return id
}

// execProfile inserts a profile and returns its id; fallback is empty for none.
func execProfile(db *sql.DB, domain int64, conn, name string, typ int, model, fallback string) (string, error) {
	var id string

	err := db.QueryRow(`INSERT INTO ai.profile (domain_id, connection_id, name, type, model_id, fallback_profile_id)
		VALUES ($1, $2, $3, $4, $5, NULLIF($6, '')::uuid) RETURNING id::text`,
		domain, conn, name, typ, model, fallback).Scan(&id)

	return id, err
}

func insertProfile(t *testing.T, db *sql.DB, domain int64, conn, name string, typ int, model string) string {
	t.Helper()

	id, err := execProfile(db, domain, conn, name, typ, model, "")
	if err != nil {
		t.Fatalf("insert profile %s: %v", name, err)
	}

	return id
}

func requireConstraint(t *testing.T, err error, want string) {
	t.Helper()

	if err == nil {
		t.Fatalf("expected a violation of %s, got no error", want)
	}

	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) {
		t.Fatalf("expected a PostgreSQL error for %s, got %v", want, err)
	}

	if pgErr.ConstraintName != want {
		t.Fatalf("constraint = %q (%s), want %q", pgErr.ConstraintName, pgErr.Message, want)
	}
}
