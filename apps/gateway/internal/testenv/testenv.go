// Package testenv gives the gateway's integration tests a migrated database of their own on
// the server STARPATH_TEST_DATABASE_URL names, and a Redis client for
// STARPATH_TEST_REDIS_URL. Tests skip when the variable is unset (packages/core
// internal/testdb does the same for core's tests).
package testenv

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

// migrateLock is the advisory lock key that serializes test migrations ("starpath" in ASCII).
const migrateLock int64 = 0x7374617270617468

// Database creates an empty database, applies every migration and drops it when the test
// ends. It returns the database's URL too, for tests that start the whole gateway.
func Database(t *testing.T) (context.Context, *pgxpool.Pool, string) {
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
	name := "starpath_gwtest_" + hex.EncodeToString(suffix)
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
	// Test packages run at the same time, and the first migration creates the cluster-wide
	// starpath_app role when it is missing: two databases migrating at once on a fresh server
	// both try to create it. An advisory lock on the admin database (which every test connects
	// to) runs migrations one at a time.
	if _, err := admin.Exec(ctx, "SELECT pg_advisory_lock($1)", migrateLock); err != nil {
		t.Fatalf("lock migrations: %v", err)
	}
	_, err = store.Migrate(ctx, pool)
	_, _ = admin.Exec(context.Background(), "SELECT pg_advisory_unlock($1)", migrateLock)
	if err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return ctx, pool, u.String()
}

// RedisURL returns STARPATH_TEST_REDIS_URL, skipping the test when it is unset.
func RedisURL(t *testing.T) string {
	t.Helper()
	raw := os.Getenv("STARPATH_TEST_REDIS_URL")
	if raw == "" {
		t.Skip("STARPATH_TEST_REDIS_URL is not set")
	}
	return raw
}

// Redis returns a client for the test Redis server.
func Redis(t *testing.T) *redis.Client {
	t.Helper()
	opts, err := redis.ParseURL(RedisURL(t))
	if err != nil {
		t.Fatalf("STARPATH_TEST_REDIS_URL: %v", err)
	}
	c := redis.NewClient(opts)
	t.Cleanup(func() { _ = c.Close() })
	return c
}
