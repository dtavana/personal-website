package store

import (
	"context"
	"errors"
)

// ErrNotConfigured indicates an optional backing store (such as Postgres) is not enabled.
var ErrNotConfigured = errors.New("database store is not configured")

// Store defines the persistence boundary for future dynamic API features
// (e.g. CloudNativePG Postgres via pgxpool when DATABASE_URL is provided).
type Store interface {
	Ping(ctx context.Context) error
	Close()
}

// MemoryStore is the default no-op store used while portfolio content is Git-backed.
type MemoryStore struct{}

func NewMemoryStore() *MemoryStore {
	return &MemoryStore{}
}

func (m *MemoryStore) Ping(_ context.Context) error {
	return nil
}

func (m *MemoryStore) Close() {}
