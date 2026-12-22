package scenario

import (
	"testing"
	"time"
)

func TestAllScenariosGenerate(t *testing.T) {
	defs := List()
	if len(defs) != 12 {
		t.Fatalf("scenarios=%d, want 12", len(defs))
	}
	for _, def := range defs {
		def := def
		t.Run(def.ID, func(t *testing.T) {
			b, err := Generate(def)
			if err != nil {
				t.Fatal(err)
			}
			if len(b.Data.Apps) != 1 {
				t.Fatalf("apps=%d", len(b.Data.Apps))
			}
			if len(b.Data.Tasks) != def.Tasks {
				t.Fatalf("tasks=%d, want %d", len(b.Data.Tasks), def.Tasks)
			}
			if len(b.Data.Phases) != 1 {
				t.Fatalf("phases=%d", len(b.Data.Phases))
			}
			phase := b.Data.Phases[b.Truth.ExpectedPhaseID]
			if phase == nil {
				t.Fatalf("truth phase %q missing", b.Truth.ExpectedPhaseID)
			}
			if b.AppID == "" || b.PhaseIDs[phase.Kind] != phase.ID {
				t.Fatalf("bundle ids are inconsistent")
			}
			for _, task := range b.Data.Tasks {
				if task.AppID != b.AppID {
					t.Fatalf("task %s app=%s", task.ID, task.AppID)
				}
				if len(b.Data.Samples[task.ContainerID]) == 0 {
					t.Fatalf("container %s has no samples", task.ContainerID)
				}
			}
			if def.ExpectedFinding && b.Truth.ExpectedTaskID == "" {
				t.Fatal("truth task is empty")
			}
		})
	}
}

func TestSeedIsReproducible(t *testing.T) {
	def, _ := Find("S3")
	a, err := Generate(def)
	if err != nil {
		t.Fatal(err)
	}
	b, err := Generate(def)
	if err != nil {
		t.Fatal(err)
	}
	for id, ta := range a.Data.Tasks {
		tb := b.Data.Tasks[id]
		if tb == nil {
			t.Fatalf("task %s missing", id)
		}
		if ta.ShuffleReadBytes != tb.ShuffleReadBytes || ta.DurationMS != tb.DurationMS ||
			!ta.StartTime.Equal(tb.StartTime) {
			t.Fatalf("task %s differs between runs", id)
		}
	}
	for id, sa := range a.Data.Samples {
		sb := b.Data.Samples[id]
		if len(sa) != len(sb) {
			t.Fatalf("series %s length %d and %d", id, len(sa), len(sb))
		}
	}
}

func TestCombineKeepsUniquePhases(t *testing.T) {
	a, _ := Find("S9")
	a.ExpectedFinding = true
	b1, err := Generate(a)
	if err != nil {
		t.Fatal(err)
	}
	healthy := a
	healthy.ID = "S9b"
	healthy.Data = "uniform"
	healthy.Seed = a.Seed + 500
	healthy.HotShare = 0
	b2, err := Generate(healthy)
	if err != nil {
		t.Fatal(err)
	}
	if b1.Truth.ExpectedPhaseID == b2.Truth.ExpectedPhaseID {
		t.Fatal("phase ids must differ")
	}
	both := Combine(b1, b2)
	if len(both.Data.Phases) != 2 {
		t.Fatalf("phases=%d, want 2", len(both.Data.Phases))
	}
	if len(both.Data.Apps) != 2 {
		t.Fatalf("apps=%d, want 2", len(both.Data.Apps))
	}
}

func TestMissingSamplesRate(t *testing.T) {
	def, _ := Find("S10")
	b, err := Generate(def)
	if err != nil {
		t.Fatal(err)
	}
	total := 0
	for _, ss := range b.Data.Samples {
		if len(ss) > 0 && ss[0].ContainerID != "" {
			total += len(ss)
		}
	}
	// Re-generate a clean series to compare the expectation without relying
	// on the generator's own counters.
	cleanDef := def
	cleanDef.MissingSamples = 0
	clean, err := Generate(cleanDef)
	if err != nil {
		t.Fatal(err)
	}
	cleanTotal := 0
	for _, ss := range clean.Data.Samples {
		if len(ss) > 0 && ss[0].ContainerID != "" {
			cleanTotal += len(ss)
		}
	}
	if total >= cleanTotal {
		t.Fatalf("no samples were removed: %d", total)
	}
	removed := float64(cleanTotal-total) / float64(cleanTotal)
	if removed < 0.22 || removed > 0.38 {
		t.Fatalf("removed %.2f, want near 0.30", removed)
	}
}

func TestClockSkewAppliedToExpectedNode(t *testing.T) {
	def, _ := Find("S12")
	b, err := Generate(def)
	if err != nil {
		t.Fatal(err)
	}
	var shifted bool
	for id, ss := range b.Data.Samples {
		if len(ss) == 0 || ss[0].ContainerID == "" {
			continue
		}
		if ss[0].NodeID == def.ExpectedNode {
			c := b.Data.Containers[id]
			if c == nil {
				continue
			}
			delta := ss[0].Time.Sub(c.StartTime)
			// Samples begin at the task start, two seconds after the
			// container start, then the clock offset is applied.
			if delta < 3*time.Second {
				t.Fatalf("expected shift on %s, delta=%s", id, delta)
			}
			shifted = true
		}
	}
	if !shifted {
		t.Fatal("no container on the expected node")
	}
}
