package replay

import (
	"testing"

	"skewtrace/internal/analysis"
	"skewtrace/internal/correlate"
	"skewtrace/internal/model"
	"skewtrace/internal/scenario"
	"skewtrace/internal/store"
)

func TestScenarios(t *testing.T) {
	cfg := correlate.DefaultConfig()
	for _, def := range scenario.List() {
		def := def
		t.Run(def.ID, func(t *testing.T) {
			res, err := Run(def, cfg)
			if err != nil {
				t.Fatal(err)
			}
			if !res.Correct {
				t.Fatalf("scenario %s not recognized, truth=%+v findings=%+v",
					def.ID, res.Truth, res.Findings)
			}
			if def.ExpectedFinding {
				if len(res.Findings) == 0 {
					t.Fatal("expected at least one finding")
				}
				if res.Findings[0].PhaseID != res.Truth.ExpectedPhaseID {
					t.Fatalf("phase %q, want %q", res.Findings[0].PhaseID, res.Truth.ExpectedPhaseID)
				}
			}
		})
	}
}

func TestS9DoesNotMixApps(t *testing.T) {
	def, _ := scenario.Find("S9")
	res, err := Run(def, correlate.DefaultConfig())
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range res.Findings {
		if f.PhaseID != res.Truth.ExpectedPhaseID {
			t.Fatalf("background phase produced a finding: %+v", f)
		}
	}
}

func TestJudgeRejectsWrongCause(t *testing.T) {
	def, _ := scenario.Find("S3")
	res, err := Run(def, correlate.DefaultConfig())
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Findings) == 0 {
		t.Fatal("expected a finding")
	}
	bad := res.Findings[0]
	bad.Cause = "node_degradation"
	if judge(def, res.Truth, []model.Finding{bad}) {
		t.Fatal("wrong cause must not match")
	}
}

func TestAnalysisIsStable(t *testing.T) {
	def, _ := scenario.Find("S7")
	bundle, err := scenario.Generate(def)
	if err != nil {
		t.Fatal(err)
	}
	cfg := correlate.DefaultConfig()
	a := analysis.Run(bundle.Data, cfg)
	b := analysis.Run(bundle.Data, cfg)
	if len(a) != len(b) {
		t.Fatalf("finding counts differ: %d and %d", len(a), len(b))
	}
	if len(a) > 0 && (a[0].ID != b[0].ID || a[0].CombinedScore != b[0].CombinedScore) {
		t.Fatalf("unstable finding: %+v and %+v", a[0], b[0])
	}
}

func TestStoredSnapshotGivesSameFinding(t *testing.T) {
	def, _ := scenario.Find("S7")
	bundle, err := scenario.Generate(def)
	if err != nil {
		t.Fatal(err)
	}
	cfg := correlate.DefaultConfig()
	direct := analysis.Run(bundle.Data, cfg)
	st, err := store.New("")
	if err != nil {
		t.Fatal(err)
	}
	FillStore(st, bundle, nil)
	stored := analysis.Run(st.Snapshot(), cfg)
	if len(direct) == 0 || len(stored) == 0 {
		t.Fatalf("findings direct=%d stored=%d", len(direct), len(stored))
	}
	if direct[0].WindowStart != stored[0].WindowStart {
		t.Fatalf("window differs: direct=%s stored=%s", direct[0].WindowStart, stored[0].WindowStart)
	}
}

func TestSavedStoreGivesSameFinding(t *testing.T) {
	def, _ := scenario.Find("S7")
	bundle, err := scenario.Generate(def)
	if err != nil {
		t.Fatal(err)
	}
	cfg := correlate.DefaultConfig()
	direct := analysis.Run(bundle.Data, cfg)
	path := t.TempDir() + "/snapshot.json"
	st, err := store.New(path)
	if err != nil {
		t.Fatal(err)
	}
	FillStore(st, bundle, nil)
	if err := st.Save(); err != nil {
		t.Fatal(err)
	}
	loaded, err := store.New(path)
	if err != nil {
		t.Fatal(err)
	}
	again := analysis.Run(loaded.Snapshot(), cfg)
	if len(direct) == 0 || len(again) == 0 {
		t.Fatalf("findings direct=%d loaded=%d", len(direct), len(again))
	}
	if direct[0].WindowStart != again[0].WindowStart {
		t.Fatalf("window differs after save: direct=%s loaded=%s score %.3f/%.3f",
			direct[0].WindowStart, again[0].WindowStart, direct[0].CombinedScore, again[0].CombinedScore)
	}
}
