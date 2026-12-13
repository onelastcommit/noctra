package doctor

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/onelastcommit/noctra/internal/state"
)

func TestStoredLinearAccess_ReadsWithoutRefreshing(t *testing.T) {
	now := time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)
	db := filepath.Join(t.TempDir(), "state.db")

	if _, ok := storedLinearAccess(db, now); ok {
		t.Fatal("no database means nothing to check")
	}

	store, err := state.Open(db)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SaveOAuth("live", now.Add(2*time.Minute), "rotated"); err != nil {
		t.Fatal(err)
	}
	_ = store.Close()

	access, ok := storedLinearAccess(db, now)
	if !ok || access != "live" {
		t.Fatalf("got %q, %v; want the stored token even inside the refresh margin", access, ok)
	}
	if _, ok := storedLinearAccess(db, now.Add(3*time.Minute)); ok {
		t.Fatal("an expired token must not be used")
	}

	store, err = state.Open(db)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	if _, _, refresh := store.LoadOAuth(); refresh != "rotated" {
		t.Fatalf("doctor must leave the stored refresh token alone, got %q", refresh)
	}
}
