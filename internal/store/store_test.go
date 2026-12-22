package store

import (
	"path/filepath"
	"testing"
	"time"

	"skewtrace/internal/model"
)

func TestSaveAndLoad(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "skewtrace.json")
	s, err := New(path)
	if err != nil {
		t.Fatal(err)
	}
	app := model.App{ID: "app1", Name: "WordCount", State: "RUNNING", StartTime: time.Now().UTC()}
	if err := s.UpsertApp(app); err != nil {
		t.Fatal(err)
	}
	s.UpsertTask(model.Task{ID: "t1", AppID: "app1", PhaseID: "p1", Kind: "reduce"})
	s.AddSamples("worker-1", []model.Sample{
		{Time: time.Unix(100, 0).UTC(), ContainerID: "c1", NodeID: "worker-1"},
	})
	f := model.Finding{ID: "f1", AppID: "app1", PhaseID: "p1", Level: "high", Status: "new"}
	s.AddFinding(f)
	if err := s.Save(); err != nil {
		t.Fatal(err)
	}

	loaded, err := New(path)
	if err != nil {
		t.Fatal(err)
	}
	got, ok := loaded.GetApp("app1")
	if !ok || got.Name != "WordCount" {
		t.Fatalf("app not loaded: %+v", got)
	}
	if n := len(loaded.ListTasks("app1", "")); n != 1 {
		t.Fatalf("tasks=%d", n)
	}
	if n := len(loaded.Samples("c1")); n != 1 {
		t.Fatalf("samples=%d", n)
	}
	if f, ok := loaded.GetFinding("f1"); !ok || f.Level != "high" {
		t.Fatalf("finding not loaded: %+v", f)
	}
}

func TestEmptyPathIsInMemory(t *testing.T) {
	s, err := New("")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Save(); err != nil {
		t.Fatal(err)
	}
}

func TestMergeSamplesDeduplicates(t *testing.T) {
	s, _ := New("")
	now := time.Now().UTC().Truncate(time.Second)
	batch := []model.Sample{
		{Time: now.Add(10 * time.Second), ContainerID: "c1", CPUUsageNS: 2},
		{Time: now, ContainerID: "c1", CPUUsageNS: 1},
	}
	if got := s.MergeSamples("worker-1", batch); got != 2 {
		t.Fatalf("first merge=%d", got)
	}
	if got := s.MergeSamples("worker-1", batch); got != 0 {
		t.Fatalf("second merge=%d, want 0", got)
	}
	series := s.Samples("c1")
	if len(series) != 2 {
		t.Fatalf("series=%d", len(series))
	}
	if !series[0].Time.Before(series[1].Time) {
		t.Fatal("series is not sorted")
	}
}

func TestFindingStatusSurvivesReanalysis(t *testing.T) {
	s, _ := New("")
	base := model.Finding{ID: "f1", AppID: "app1", PhaseID: "p1", Level: "high", Status: "new"}
	s.AddFinding(base)
	if !s.SetFindingStatus("f1", "acknowledged") {
		t.Fatal("status not set")
	}
	again := base
	again.CombinedScore = 0.9
	s.AddFinding(again)
	f, _ := s.GetFinding("f1")
	if f.Status != "acknowledged" {
		t.Fatalf("status lost: %q", f.Status)
	}
	if f.CombinedScore != 0.9 {
		t.Fatalf("score not updated: %v", f.CombinedScore)
	}
}

func TestReplacePhaseFindingKeepsOnePerWindow(t *testing.T) {
	s, _ := New("")
	first := model.Finding{ID: "f1", AppID: "app1", PhaseID: "p1", WindowStart: time.Unix(100, 0).UTC(), Status: "new"}
	s.ReplacePhaseFinding(first)
	if !s.SetFindingStatus("f1", "acknowledged") {
		t.Fatal("status not set")
	}
	again := first
	again.CombinedScore = 0.91
	s.ReplacePhaseFinding(again)
	f, ok := s.GetFinding("f1")
	if !ok || f.Status != "acknowledged" || f.CombinedScore != 0.91 {
		t.Fatalf("same window not updated in place: %+v", f)
	}
	moved := first
	moved.ID = "f2"
	moved.WindowStart = time.Unix(130, 0).UTC()
	s.ReplacePhaseFinding(moved)
	findings := s.ListFindings("app1")
	if len(findings) != 1 || findings[0].ID != "f2" {
		t.Fatalf("phase findings not replaced: %+v", findings)
	}
}

func TestSourceState(t *testing.T) {
	s, _ := New("")
	s.SetSource("jobhistory", "cursor-1", nil)
	s.SetSource("rm", "", errTest)
	snap := s.Snapshot()
	if snap.Sources["jobhistory"].Cursor != "cursor-1" {
		t.Fatalf("cursor lost: %+v", snap.Sources["jobhistory"])
	}
	if snap.Sources["rm"].Error == "" {
		t.Fatal("source error not stored")
	}
}

type testError struct{}

func (testError) Error() string { return "unavailable" }

var errTest = testError{}
