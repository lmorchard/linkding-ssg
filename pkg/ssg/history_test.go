package ssg

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestHistory_RoundTrip(t *testing.T) {
	dir := t.TempDir()
	if _, ok := ReadHistory(dir); ok {
		t.Fatal("a missing history file read as present")
	}

	want := History{Boundary: time.Date(2026, 11, 4, 12, 0, 0, 0, time.UTC), MaxID: 34804, Days: 30, Site: "abc", HistoryPages: 34000}
	if err := WriteHistory(dir, want); err != nil {
		t.Fatal(err)
	}
	got, ok := ReadHistory(dir)
	if !ok || got != want {
		t.Fatalf("read %+v, %v; want %+v", got, ok, want)
	}
	if got.Scope() != (Scope{Boundary: want.Boundary}) {
		t.Errorf("Scope() = %+v", got.Scope())
	}

	if err := ClearHistory(dir); err != nil {
		t.Fatal(err)
	}
	if err := ClearHistory(dir); err != nil {
		t.Fatalf("clearing twice: %v", err)
	}
	if _, ok := ReadHistory(dir); ok {
		t.Error("a cleared history file read as present")
	}
}

func TestHistory_UnreadableIsAbsent(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, HistoryFile), []byte("not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, ok := ReadHistory(dir); ok {
		t.Error("an unreadable history file read as present")
	}
}
