package common

import "testing"

func TestToolCallIndexMapperAssignsDenseOrdinals(t *testing.T) {
	m := NewToolCallIndexMapper()

	// A typical Claude message: text block 0, then tool_use blocks 1 and 2.
	// OpenAI clients expect tool-call ordinals 0 and 1.
	if got := m.Assign(1); got != 0 {
		t.Fatalf("first tool block: expected ordinal 0, got %d", got)
	}
	if got := m.Assign(2); got != 1 {
		t.Fatalf("second tool block: expected ordinal 1, got %d", got)
	}

	// Deltas reuse the ordinal already assigned to their block.
	if got := m.Assign(1); got != 0 {
		t.Fatalf("repeat assign for block 1: expected ordinal 0, got %d", got)
	}
}

func TestToolCallIndexMapperLookup(t *testing.T) {
	m := NewToolCallIndexMapper()
	if _, ok := m.Lookup(3); ok {
		t.Fatal("expected Lookup on unassigned block to report false")
	}
	if got := m.Assign(3); got != 0 {
		t.Fatalf("expected ordinal 0, got %d", got)
	}
	got, ok := m.Lookup(3)
	if !ok || got != 0 {
		t.Fatalf("expected Lookup to return (0, true), got (%d, %v)", got, ok)
	}
}
