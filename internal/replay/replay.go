package replay

import (
	"fmt"
	"time"

	"skewtrace/internal/analysis"
	"skewtrace/internal/correlate"
	"skewtrace/internal/model"
	"skewtrace/internal/scenario"
	"skewtrace/internal/store"
)

type Result struct {
	Scenario      scenario.Definition `json:"scenario"`
	Truth         scenario.Truth      `json:"truth"`
	Findings      []model.Finding     `json:"findings"`
	SourceDelayMS int64               `json:"source_delay_ms,omitempty"`
	Correct       bool                `json:"correct"`
	ElapsedMS     int64               `json:"elapsed_ms"`
}

// Run generates one scenario, analyzes it, and returns the comparison with
// the generator's ground truth. S9 adds a second, healthy application to the
// same store so isolation can be checked.
func Run(def scenario.Definition, cfg correlate.Config) (Result, error) {
	start := time.Now()
	bundle, err := Generate(def)
	if err != nil {
		return Result{}, err
	}
	findings := analysis.Run(bundle.Data, cfg)
	res := Result{
		Scenario:  def,
		Truth:     bundle.Truth,
		Findings:  findings,
		ElapsedMS: time.Since(start).Milliseconds(),
	}
	if def.Data == "late-history" {
		res.SourceDelayMS = 120000
	}
	res.Correct = judge(def, bundle.Truth, findings)
	return res, nil
}

// Generate builds the snapshot for a scenario. S9 includes a second, healthy
// application so isolation can be checked without running a cluster.
func Generate(def scenario.Definition) (scenario.Bundle, error) {
	bundle, err := scenario.Generate(def)
	if err != nil {
		return scenario.Bundle{}, err
	}
	if def.ID == "S9" {
		healthy := def
		healthy.ID = "S9b"
		healthy.Name = "Фоновая равномерная задача"
		healthy.Data = "uniform"
		healthy.Seed = def.Seed + 500
		healthy.ExpectedFinding = false
		healthy.ExpectedType = ""
		healthy.ExpectedCause = ""
		healthy.ExpectedNode = ""
		b2, err := scenario.Generate(healthy)
		if err != nil {
			return scenario.Bundle{}, err
		}
		bundle = scenario.Combine(bundle, b2)
	}
	return bundle, nil
}

func judge(def scenario.Definition, truth scenario.Truth, findings []model.Finding) bool {
	if !def.ExpectedFinding {
		return len(primary(findings, truth)) == 0
	}
	for _, f := range findings {
		if f.PhaseID != truth.ExpectedPhaseID {
			continue
		}
		if def.ExpectedCause != "" && f.Cause != def.ExpectedCause {
			continue
		}
		if def.ExpectedType != "" && f.Type != def.ExpectedType {
			continue
		}
		if def.ExpectedNode != "" && f.SuspectNodeID != def.ExpectedNode {
			continue
		}
		return true
	}
	return false
}

func primary(findings []model.Finding, truth scenario.Truth) []model.Finding {
	out := []model.Finding{}
	for _, f := range findings {
		if f.PhaseID == truth.ExpectedPhaseID {
			out = append(out, f)
		}
	}
	return out
}

// StoreResult writes findings into a store copy for CLI and API use.
func StoreResult(bundle scenario.Bundle, findings []model.Finding) *store.Store {
	s, _ := store.New("")
	FillStore(s, bundle, findings)
	return s
}

// FillStore copies a bundle and its findings into an existing store.
func FillStore(s *store.Store, bundle scenario.Bundle, findings []model.Finding) {
	for _, a := range bundle.Data.Apps {
		_ = s.UpsertApp(*a)
	}
	for _, c := range bundle.Data.Containers {
		s.UpsertContainer(*c)
	}
	for _, t := range bundle.Data.Tasks {
		s.UpsertTask(*t)
	}
	for _, p := range bundle.Data.Phases {
		s.UpsertPhase(*p)
	}
	for _, ss := range bundle.Data.Samples {
		s.MergeSamples("", ss)
	}
	for _, f := range findings {
		s.ReplacePhaseFinding(f)
	}
}

func Explain(def scenario.Definition) string {
	return fmt.Sprintf("%s: %s", def.ID, def.Name)
}
