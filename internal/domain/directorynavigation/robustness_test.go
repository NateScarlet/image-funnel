package directorynavigation_test

import (
	"context"
	"errors"
	"testing"

	"main/internal/domain/directorynavigation"
	"main/internal/scalar"
	"main/internal/shared"
)

type failingScheduler struct{ err error }

func (s failingScheduler) Submit(func()) error { return s.err }

func TestTraverse_SchedulerFailureAbortsNavigationCreation(t *testing.T) {
	g := newFakeGateway()
	g.add("a", "parent", nil)
	expected := errors.New("scheduler closed")
	svc, cleanup := newTestService(g, func(o *directorynavigation.Options) {
		o.Scheduler = failingScheduler{err: expected}
	})
	defer cleanup()
	if err := collectErr(svc.Traverse(context.Background(), scalar.ToID("parent"), shared.DirectoryFilters{}, ascending(), nil)); !errors.Is(err, expected) {
		t.Fatalf("error = %v, want scheduler error", err)
	}
}

func TestTraverse_JoinsIndependentInspectErrors(t *testing.T) {
	g := newFakeGateway()
	g.add("a", "parent", nil)
	b := g.add("b", "parent", nil)
	c := g.add("c", "parent", nil)
	errB := errors.New("inspect b failed")
	errC := errors.New("inspect c failed")
	g.errors[b] = errB
	g.errors[c] = errC
	svc, cleanup := newTestService(g)
	defer cleanup()
	err := collectErr(svc.Traverse(context.Background(), scalar.ToID("parent"), shared.DirectoryFilters{}, ascending(), nil))
	if !errors.Is(err, errB) || !errors.Is(err, errC) {
		t.Fatalf("expected both inspect errors, got %v", err)
	}
}

func TestTraverse_CursorDirectionMismatchValidation(t *testing.T) {
	g := newFakeGateway()
	g.add("a", "parent", nil)
	g.add("b", "parent", nil)
	svc, cleanup := newTestService(g)
	defer cleanup()
	first := takeEdges(t, svc.Traverse(context.Background(), scalar.ToID("parent"), shared.DirectoryFilters{}, ascending(), nil), 1)
	cursor := first[0].Cursor
	if err := directorynavigation.ValidateCursorDirection(cursor, ascending()); err != nil {
		t.Fatalf("matching direction must pass: %v", err)
	}
	if err := directorynavigation.ValidateCursorDirection(cursor, descending()); err == nil {
		t.Fatal("opposite requested direction must be rejected")
	}
	// 非本领域格式的游标由 Traverse 报告，不在这里提前误判
	if err := directorynavigation.ValidateCursorDirection("opaque-not-domain", ascending()); err != nil {
		t.Fatalf("foreign cursor should be deferred to Traverse: %v", err)
	}
}
