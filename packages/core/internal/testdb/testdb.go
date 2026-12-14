// Package testdb gives integration tests a migrated database of their own on the server
// that STARPATH_TEST_DATABASE_URL names, and a Redis client for STARPATH_TEST_REDIS_URL.
// Tests skip when the variable is unset.
package testdb

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"net/url"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"

	"github.com/Bankole2000/starpath/packages/core/store"
)

// Migrated creates an empty database, applies every migration and drops it when the test ends.
func Migrated(t *testing.T) (context.Context, *pgxpool.Pool) {
	t.Helper()
	adminURL := os.Getenv("STARPATH_TEST_DATABASE_URL")
	if adminURL == "" {
		t.Skip("STARPATH_TEST_DATABASE_URL is not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	t.Cleanup(cancel)
	admin, err := pgx.Connect(ctx, adminURL)
	if err != nil {
		t.Fatalf("connect to the test server: %v", err)
	}
	t.Cleanup(func() { _ = admin.Close(context.Background()) })
	suffix := make([]byte, 6)
	_, _ = rand.Read(suffix)
	name := "starpath_test_" + hex.EncodeToString(suffix)
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+name); err != nil {
		t.Fatalf("create database: %v", err)
	}
	u, err := url.Parse(adminURL)
	if err != nil {
		t.Fatal(err)
	}
	u.Path = "/" + name
	pool, err := store.Open(ctx, u.String(), "")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() {
		pool.Close()
		_, _ = admin.Exec(context.Background(), "DROP DATABASE IF EXISTS "+name+" WITH (FORCE)")
	})
	if _, err := store.Migrate(ctx, pool); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return ctx, pool
}

// Redis returns a client for the test Redis server.
func Redis(t *testing.T) *redis.Client {
	t.Helper()
	raw := os.Getenv("STARPATH_TEST_REDIS_URL")
	if raw == "" {
		t.Skip("STARPATH_TEST_REDIS_URL is not set")
	}
	opts, err := redis.ParseURL(raw)
	if err != nil {
		t.Fatalf("STARPATH_TEST_REDIS_URL: %v", err)
	}
	c := redis.NewClient(opts)
	t.Cleanup(func() { _ = c.Close() })
	return c
}
