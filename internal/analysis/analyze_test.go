package analysis

import (
	"testing"

	"skewtrace/internal/correlate"
	"skewtrace/internal/scenario"
	"skewtrace/internal/store"
)

func TestSameWindowOnRepeatedRuns(t *testing.T) {
	def, ok := scenario.Find("S7")
	if !ok {
		t.Fatal("S7 not found")
	}
	bundle, err := scenario.Generate(def)
	if err != nil {
		t.Fatal(err)
	}
	cfg := correlate.DefaultConfig()
	first := Run(bundle.Data, cfg)
	if len(first) != 1 {
		t.Fatalf("findings=%d, want 1", len(first))
	}
	for i := 0; i < 100; i++ {
		got := Run(bundle.Data, cfg)
		if len(got) != 1 {
			t.Fatalf("run %d: findings=%d, want 1", i, len(got))
		}
		if !got[0].WindowStart.Equal(first[0].WindowStart) {
			t.Fatalf("run %d: window %s, want %s; score %.6f and %.6f",
				i, got[0].WindowStart, first[0].WindowStart,
				got[0].CombinedScore, first[0].CombinedScore)
		}
	}
}

func TestStoredFindingsStayUnique(t *testing.T) {
	def, ok := scenario.Find("S7")
	if !ok {
		t.Fatal("S7 not found")
	}
	bundle, err := scenario.Generate(def)
	if err != nil {
		t.Fatal(err)
	}
	cfg := correlate.DefaultConfig()
	st, err := store.New("")
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range bundle.Data.Apps {
		if err := st.UpsertApp(*a); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range bundle.Data.Containers {
		st.UpsertContainer(*c)
	}
	for _, task := range bundle.Data.Tasks {
		st.UpsertTask(*task)
	}
	for _, p := range bundle.Data.Phases {
		st.UpsertPhase(*p)
	}
	for _, samples := range bundle.Data.Samples {
		st.MergeSamples("", samples)
	}
	for i := 0; i < 20; i++ {
		for _, f := range Run(st.Snapshot(), cfg) {
			st.ReplacePhaseFinding(f)
		}
	}
	if got := len(st.ListFindings("")); got != 1 {
		t.Fatalf("findings after 20 passes=%d, want 1", got)
	}
}
