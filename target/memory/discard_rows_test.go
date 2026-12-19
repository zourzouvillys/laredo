package memory_test

import (
	"context"
	"runtime"
	"testing"

	"github.com/zourzouvillys/laredo"
	"github.com/zourzouvillys/laredo/target/memory"
	"github.com/zourzouvillys/laredo/test/testutil"
)

func newDiscardingTarget(t *testing.T) *memory.CompiledTarget {
	t.Helper()
	target := memory.NewCompiledTarget(
		memory.Compiler(testCompiler),
		memory.KeyFields("id"),
		memory.DiscardRows(),
	)
	initCompiledTarget(t, target)
	return target
}

// Every write path still maintains the compiled store, and listeners still
// see the compiled (old, new) pairs: only the retained row copy goes away.
func TestCompiledTarget_DiscardRows_WritePaths(t *testing.T) {
	ctx := context.Background()
	target := newDiscardingTarget(t)

	type change struct{ old, new any }
	var changes []change
	target.Listen(func(old, new any) { changes = append(changes, change{old, new}) })

	addCompiledBaselineRow(t, target, 1, nameAlice)
	addCompiledBaselineRow(t, target, 2, nameBob)
	if err := target.OnBaselineComplete(ctx, testutil.SampleTable()); err != nil {
		t.Fatalf("OnBaselineComplete: %v", err)
	}
	if err := target.OnInsert(ctx, testutil.SampleTable(), testutil.SampleRow(3, nameCharlie)); err != nil {
		t.Fatalf("OnInsert: %v", err)
	}
	if err := target.OnUpdate(ctx, testutil.SampleTable(), testutil.SampleRow(1, nameAlicia), laredo.Row{"id": 1}); err != nil {
		t.Fatalf("OnUpdate: %v", err)
	}
	if err := target.OnDelete(ctx, testutil.SampleTable(), laredo.Row{"id": 2}); err != nil {
		t.Fatalf("OnDelete: %v", err)
	}

	if got := target.Count(); got != 2 {
		t.Fatalf("Count = %d, want 2", got)
	}
	for id, want := range map[int]string{1: compiled1Alicia, 3: "3:" + nameCharlie} {
		got, ok := target.Get(id)
		if !ok || got != want {
			t.Fatalf("Get(%d) = %v, %v; want %q", id, got, ok, want)
		}
	}
	if _, ok := target.Get(2); ok {
		t.Fatal("Get(2) found a deleted row")
	}

	want := []change{
		{nil, compiled1Alice},
		{nil, compiled2Bob},
		{nil, "3:" + nameCharlie},
		{compiled1Alice, compiled1Alicia},
		{compiled2Bob, nil},
	}
	if len(changes) != len(want) {
		t.Fatalf("listener saw %d changes, want %d: %v", len(changes), len(want), changes)
	}
	for i := range want {
		if changes[i] != want[i] {
			t.Fatalf("change %d = %v, want %v", i, changes[i], want[i])
		}
	}
}

// A discarding target has nothing to export, and must say so rather than
// hand the engine an empty snapshot that would restore as an empty table.
func TestCompiledTarget_DiscardRows_ExportRefuses(t *testing.T) {
	target := newDiscardingTarget(t)
	addCompiledBaselineRow(t, target, 1, nameAlice)

	entries, err := target.ExportSnapshot(context.Background())
	if err == nil {
		t.Fatalf("ExportSnapshot succeeded with %d entries, want an error", len(entries))
	}
	if target.SupportsConsistentSnapshot() {
		t.Fatal("SupportsConsistentSnapshot = true, want false")
	}
}

// Restore still compiles every entry; it just does not keep the rows.
func TestCompiledTarget_DiscardRows_Restore(t *testing.T) {
	target := newDiscardingTarget(t)
	entries := []laredo.SnapshotEntry{
		{Row: testutil.SampleRow(1, nameAlice)},
		{Row: testutil.SampleRow(2, nameBob)},
	}
	if err := target.RestoreSnapshot(context.Background(), laredo.TableSnapshotInfo{}, entries); err != nil {
		t.Fatalf("RestoreSnapshot: %v", err)
	}
	if got, ok := target.Get(2); !ok || got != compiled2Bob {
		t.Fatalf("Get(2) = %v, %v; want %q", got, ok, compiled2Bob)
	}
}

// The point of the option: the retained heap of a populated target falls,
// because the per-row column map is no longer held.
func TestCompiledTarget_DiscardRows_RetainsLessHeap(t *testing.T) {
	const rows = 20000
	retained := func(opts ...memory.CompiledTargetOption) uint64 {
		var before, after runtime.MemStats
		runtime.GC()
		runtime.ReadMemStats(&before)

		target := memory.NewCompiledTarget(append([]memory.CompiledTargetOption{
			memory.Compiler(func(row laredo.Row) (any, error) { return row["id"], nil }),
			memory.KeyFields("id"),
		}, opts...)...)
		initCompiledTarget(t, target)
		for i := range rows {
			addCompiledBaselineRow(t, target, i, nameAlice)
		}

		runtime.GC()
		runtime.ReadMemStats(&after)
		runtime.KeepAlive(target)
		return after.HeapAlloc - before.HeapAlloc
	}

	keep := retained()
	discard := retained(memory.DiscardRows())
	t.Logf("retained heap for %d rows: keep=%d B (%d B/row), discard=%d B (%d B/row)",
		rows, keep, keep/rows, discard, discard/rows)
	if discard*2 > keep {
		t.Fatalf("DiscardRows retained %d B, want under half of the %d B retained with rows kept", discard, keep)
	}
}
