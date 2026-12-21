package hostagent

import (
	"testing"
	"time"
	"unsafe"
)

func TestWindowsDisplayConfigABI(t *testing.T) {
	var path ccdPath
	if unsafe.Sizeof(path) != 72 || unsafe.Offsetof(path.Target) != 20 || unsafe.Offsetof(path.Flags) != 68 || unsafe.Sizeof(ccdMode{}) != 64 {
		t.Fatal("unexpected DISPLAYCONFIG layout")
	}
}

func TestWindowsExtendDetachedOutput(t *testing.T) {
	main := ccdPath{Flags: 1, Source: ccdEndpoint{ID: 27}, Target: ccdEndpoint{ID: 1}, Available: 1, Rotation: 2, SourceMode: 4, TargetMode: 5}
	owned := ccdPath{Source: ccdEndpoint{ID: 57}, Target: ccdEndpoint{ID: 2}, Available: 1}
	sources := map[ccdEndpoint]bool{owned.Source: true}
	unrelated := ccdPath{Source: ccdEndpoint{ID: 35}, Target: ccdEndpoint{ID: 3}, Available: 1}
	paths := []ccdPath{main, unrelated, owned}
	plan := extensionPaths(paths, sources, nil, false)
	got := append(plan.active, plan.candidates...)
	if len(got) != 2 || got[0] != main || got[1].Source != owned.Source || got[1].Target != owned.Target || got[1].Flags != 1 || got[1].SourceMode != ^uint32(0) || got[1].TargetMode != ^uint32(0) || paths[2] != owned {
		t.Fatalf("unexpected extended layout: %+v", got)
	}
	unavailable, conflict, ambiguous := owned, owned, owned
	unavailable.Available = 0
	conflict.Target = main.Target
	ambiguous.Target.ID++
	for _, bad := range [][]ccdPath{{main, unavailable}, {main, conflict}, {main, owned, ambiguous}, {owned}, {main, unrelated}} {
		if len(extensionPaths(bad, sources, nil, false).candidates) != 0 {
			t.Fatalf("unsafe path: %+v", bad)
		}
	}
}

func TestWindowsActivationWaitsAndRetries(t *testing.T) {
	start := time.Now()
	var state vddActivation
	attempts := 0
	for _, ms := range []int{0, 100, 900, 1000, 1100, 2500} {
		state.try(start.Add(time.Duration(ms)*time.Millisecond), func() bool { attempts++; return attempts == 2 })
	}
	if attempts != 2 {
		t.Fatalf("attempts=%d", attempts)
	}
}

func TestWindowsMonitorRoutes(t *testing.T) {
	main := ccdPath{Source: ccdEndpoint{ID: 27}, Target: ccdEndpoint{ID: 1}, Flags: 1, Available: 1, Rotation: 2}
	vdd := ccdPath{Source: ccdEndpoint{ID: 58}, Target: ccdEndpoint{ID: 2}, Available: 1}
	other := vdd
	other.Target.ID = 3
	spare := vdd
	spare.Source.ID = 42
	busy := vdd
	busy.Source = main.Source
	paths := make([]ccdPath, 311)
	copy(paths, []ccdPath{main, other, busy, spare, vdd})
	sources := map[ccdEndpoint]bool{vdd.Source: true}
	targets := map[ccdEndpoint]bool{vdd.Target: true}
	check := func(p pathPlan, want ...ccdEndpoint) {
		t.Helper()
		if len(p.active) != 1 || p.active[0] != main || len(p.candidates) != len(want) {
			t.Fatalf("unexpected plan %+v", p)
		}
		for i, c := range p.candidates {
			if c.Source != want[i] || c.Target != vdd.Target {
				t.Fatalf("unexpected candidate %+v", c)
			}
		}
	}
	check(extensionPaths(paths, sources, targets, true), vdd.Source, spare.Source)
	check(extensionPaths(paths[:4], sources, targets, true), spare.Source)
	check(extensionPaths(paths[:3], sources, targets, true))
	check(extensionPaths(paths, sources, nil, true))
	check(extensionPaths(paths, sources, nil, false))
	targets[other.Target] = true
	check(extensionPaths(paths, sources, targets, true))
}

func TestWindowsExtendClonedVDD(t *testing.T) {
	physical := ccdPath{Source: ccdEndpoint{ID: 27}, Target: ccdEndpoint{ID: 1}, Flags: 1, Available: 1, Rotation: 2, SourceMode: 4, TargetMode: 5}
	clone := ccdPath{Source: physical.Source, Target: ccdEndpoint{ID: 2}, Flags: 1, Available: 1, SourceMode: physical.SourceMode}
	alternate := ccdPath{Source: ccdEndpoint{ID: 59}, Target: clone.Target, Available: 1}
	targets := map[ccdEndpoint]bool{clone.Target: true}
	plan := extensionPaths([]ccdPath{physical, clone, alternate}, nil, targets, true)
	if !plan.activeVDD || len(plan.active) != 1 || plan.active[0] != physical || len(plan.candidates) != 1 ||
		plan.candidates[0].Source != alternate.Source || plan.candidates[0].Target != clone.Target {
		t.Fatalf("unexpected clone reassignment: %+v", plan)
	}
	plan = extensionPaths([]ccdPath{physical, clone}, nil, targets, true)
	if !plan.activeVDD || len(plan.candidates) != 0 {
		t.Fatalf("clone has no unused source: %+v", plan)
	}
	if !canExtendClone(plan, 2, 1) || canExtendClone(plan, 3, 1) || canExtendClone(plan, 2, 2) {
		t.Fatalf("projection fallback must only accept the two-target clone: %+v", plan)
	}
	independent := alternate
	independent.Flags = 1
	plan = extensionPaths([]ccdPath{physical, independent}, nil, targets, true)
	if !plan.activeVDD || len(plan.candidates) != 0 {
		t.Fatalf("independent virtual screen must not be reassigned: %+v", plan)
	}
}
