package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"skewtrace/internal/model"
)

type Data struct {
	Apps       map[string]*model.App       `json:"apps"`
	Containers map[string]*model.Container `json:"containers"`
	Tasks      map[string]*model.Task      `json:"tasks"`
	Phases     map[string]*model.Phase     `json:"phases"`
	Samples    map[string][]model.Sample   `json:"samples"`
	Findings   []model.Finding             `json:"findings"`
	Sources    map[string]SourceState      `json:"sources"`
	Updated    time.Time                   `json:"updated"`
}

type SourceState struct {
	Cursor   string    `json:"cursor,omitempty"`
	LastSeen time.Time `json:"last_seen"`
	Error    string    `json:"error,omitempty"`
}

type Store struct {
	mu   sync.RWMutex
	path string
	data Data
}

func New(path string) (*Store, error) {
	s := &Store{path: path, data: emptyData()}
	if path == "" {
		return s, nil
	}
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	if len(b) == 0 {
		return s, nil
	}
	if err := json.Unmarshal(b, &s.data); err != nil {
		return nil, fmt.Errorf("read store: %w", err)
	}
	s.ensureMaps()
	return s, nil
}

func emptyData() Data {
	return Data{
		Apps:       map[string]*model.App{},
		Containers: map[string]*model.Container{},
		Tasks:      map[string]*model.Task{},
		Phases:     map[string]*model.Phase{},
		Samples:    map[string][]model.Sample{},
		Findings:   []model.Finding{},
		Sources:    map[string]SourceState{},
	}
}

func (s *Store) ensureMaps() {
	if s.data.Apps == nil {
		s.data.Apps = map[string]*model.App{}
	}
	if s.data.Containers == nil {
		s.data.Containers = map[string]*model.Container{}
	}
	if s.data.Tasks == nil {
		s.data.Tasks = map[string]*model.Task{}
	}
	if s.data.Phases == nil {
		s.data.Phases = map[string]*model.Phase{}
	}
	if s.data.Samples == nil {
		s.data.Samples = map[string][]model.Sample{}
	}
	if s.data.Sources == nil {
		s.data.Sources = map[string]SourceState{}
	}
}

func (s *Store) Save() error {
	if s.path == "" {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.data.Updated = time.Now().UTC()
	b, err := json.MarshalIndent(s.data, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil && filepath.Dir(s.path) != "." {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}

func (s *Store) UpsertApp(app model.App) error {
	if err := app.Validate(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if old := s.data.Apps[app.ID]; old != nil {
		if app.Name == "" {
			app.Name = old.Name
		}
		if app.User == "" {
			app.User = old.User
		}
		if app.Queue == "" {
			app.Queue = old.Queue
		}
		if app.StartTime.IsZero() {
			app.StartTime = old.StartTime
		}
		if len(app.Nodes) == 0 {
			app.Nodes = old.Nodes
		}
	}
	s.data.Apps[app.ID] = &app
	return nil
}

func (s *Store) UpsertContainer(c model.Container) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.data.Containers[c.ID] = &c
}

func (s *Store) UpsertTask(t model.Task) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.data.Tasks[t.ID] = &t
}

func (s *Store) UpsertPhase(p model.Phase) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.data.Phases[p.ID] = &p
}

func (s *Store) AddSamples(nodeID string, samples []model.Sample) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range samples {
		if samples[i].NodeID == "" {
			samples[i].NodeID = nodeID
		}
		key := samples[i].ContainerID
		if key == "" {
			key = "node:" + samples[i].NodeID
		}
		s.data.Samples[key] = append(s.data.Samples[key], samples[i])
	}
}

// MergeSamples adds a batch and keeps each series ordered with unique
// timestamps. An agent may redeliver a buffered batch after a failed response,
// so accepting duplicates would inflate counters and distort window rates.
func (s *Store) MergeSamples(nodeID string, samples []model.Sample) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	touched := map[string]bool{}
	added := 0
	for i := range samples {
		if samples[i].NodeID == "" {
			samples[i].NodeID = nodeID
		}
		key := samples[i].ContainerID
		if key == "" {
			key = "node:" + samples[i].NodeID
		}
		existing := s.data.Samples[key]
		dup := false
		for _, old := range existing {
			if old.Time.Equal(samples[i].Time) {
				dup = true
				break
			}
		}
		if dup {
			continue
		}
		s.data.Samples[key] = append(existing, samples[i])
		touched[key] = true
		added++
	}
	for key := range touched {
		series := s.data.Samples[key]
		sort.Slice(series, func(i, j int) bool { return series[i].Time.Before(series[j].Time) })
		s.data.Samples[key] = series
	}
	return added
}

func (s *Store) AddFinding(f model.Finding) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.data.Findings {
		if s.data.Findings[i].ID == f.ID {
			// Repeated analysis of the same window must not erase a decision
			// made by an operator or move the original creation time.
			if f.Status == "" || f.Status == "new" {
				f.Status = s.data.Findings[i].Status
			}
			if !s.data.Findings[i].CreatedAt.IsZero() {
				f.CreatedAt = s.data.Findings[i].CreatedAt
			}
			s.data.Findings[i] = f
			return
		}
	}
	s.data.Findings = append(s.data.Findings, f)
}

// ReplacePhaseFinding keeps one finding per application phase. If the same
// window is scored again, the operator status and the original creation time
// are kept. A different window replaces the old record, so repeated analysis
// does not pile up near-identical findings.
func (s *Store) ReplacePhaseFinding(f model.Finding) {
	s.mu.Lock()
	defer s.mu.Unlock()
	kept := make([]model.Finding, 0, len(s.data.Findings)+1)
	for i := range s.data.Findings {
		old := s.data.Findings[i]
		if old.AppID != f.AppID || old.PhaseID != f.PhaseID {
			kept = append(kept, old)
			continue
		}
		if old.ID != f.ID {
			continue
		}
		if f.Status == "" || f.Status == "new" {
			f.Status = old.Status
		}
		if !old.CreatedAt.IsZero() {
			f.CreatedAt = old.CreatedAt
		}
	}
	s.data.Findings = append(kept, f)
}

func (s *Store) SetSource(name, cursor string, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.data.Sources[name]
	st.Cursor = cursor
	st.LastSeen = time.Now().UTC()
	st.Error = ""
	if err != nil {
		st.Error = err.Error()
	}
	s.data.Sources[name] = st
}

func (s *Store) Snapshot() Data {
	s.mu.RLock()
	defer s.mu.RUnlock()
	b, _ := json.Marshal(s.data)
	var out Data
	_ = json.Unmarshal(b, &out)
	if out.Apps == nil {
		out = emptyData()
	}
	return out
}

func (s *Store) ListApps() []model.App {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]model.App, 0, len(s.data.Apps))
	for _, a := range s.data.Apps {
		out = append(out, *a)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].StartTime.After(out[j].StartTime) })
	return out
}

func (s *Store) GetApp(id string) (model.App, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	a, ok := s.data.Apps[id]
	if !ok {
		return model.App{}, false
	}
	return *a, true
}

func (s *Store) ListTasks(appID, phaseID string) []model.Task {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := []model.Task{}
	for _, t := range s.data.Tasks {
		if appID != "" && t.AppID != appID {
			continue
		}
		if phaseID != "" && t.PhaseID != phaseID {
			continue
		}
		out = append(out, *t)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

func (s *Store) ListPhases(appID string) []model.Phase {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := []model.Phase{}
	for _, p := range s.data.Phases {
		if appID != "" && p.AppID != appID {
			continue
		}
		out = append(out, *p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].StartTime.Before(out[j].StartTime) })
	return out
}

func (s *Store) ListContainers(appID string) []model.Container {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := []model.Container{}
	for _, c := range s.data.Containers {
		if appID != "" && c.AppID != appID {
			continue
		}
		out = append(out, *c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

func (s *Store) Samples(key string) []model.Sample {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return append([]model.Sample(nil), s.data.Samples[key]...)
}

func (s *Store) AllSamples(containerID string, from, to time.Time) []model.Sample {
	s.mu.RLock()
	defer s.mu.RUnlock()
	keys := []string{}
	if containerID != "" {
		keys = append(keys, containerID)
	} else {
		for k := range s.data.Samples {
			if !strings.HasPrefix(k, "node:") {
				keys = append(keys, k)
			}
		}
	}
	out := []model.Sample{}
	for _, k := range keys {
		for _, sm := range s.data.Samples[k] {
			if !from.IsZero() && sm.Time.Before(from) {
				continue
			}
			if !to.IsZero() && sm.Time.After(to) {
				continue
			}
			out = append(out, sm)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Time.Before(out[j].Time) })
	return out
}

func (s *Store) ListFindings(appID string) []model.Finding {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]model.Finding, 0, len(s.data.Findings))
	for _, f := range s.data.Findings {
		if appID == "" || f.AppID == appID {
			out = append(out, f)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].CombinedScore == out[j].CombinedScore {
			return out[i].CreatedAt.After(out[j].CreatedAt)
		}
		return out[i].CombinedScore > out[j].CombinedScore
	})
	return out
}

func (s *Store) GetFinding(id string) (model.Finding, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, f := range s.data.Findings {
		if f.ID == id {
			return f, true
		}
	}
	return model.Finding{}, false
}

func (s *Store) SetFindingStatus(id, status string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.data.Findings {
		if s.data.Findings[i].ID == id {
			s.data.Findings[i].Status = status
			return true
		}
	}
	return false
}

func (s *Store) Counts() (apps, containers, tasks, phases, findings int) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.data.Apps), len(s.data.Containers), len(s.data.Tasks), len(s.data.Phases), len(s.data.Findings)
}
