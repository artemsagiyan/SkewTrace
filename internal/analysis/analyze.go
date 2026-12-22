package analysis

import (
	"math"
	"sort"
	"strings"
	"time"

	"skewtrace/internal/correlate"
	"skewtrace/internal/model"
	"skewtrace/internal/store"
)

// Run scores every phase in the snapshot. A phase with no usable window is
// skipped, not turned into an empty finding.
func Run(data store.Data, cfg correlate.Config) []model.Finding {
	out := []model.Finding{}
	phases := make([]model.Phase, 0, len(data.Phases))
	for _, p := range data.Phases {
		if p != nil {
			phases = append(phases, *p)
		}
	}
	sort.Slice(phases, func(i, j int) bool { return phases[i].ID < phases[j].ID })

	for _, phase := range phases {
		tasks := []model.Task{}
		for _, t := range data.Tasks {
			if t != nil && t.PhaseID == phase.ID {
				tasks = append(tasks, *t)
			}
		}
		if len(tasks) == 0 {
			continue
		}
		model.SortTasks(tasks)

		containers := []model.Container{}
		for _, c := range data.Containers {
			if c != nil && c.AppID == phase.AppID {
				containers = append(containers, *c)
			}
		}
		sort.Slice(containers, func(i, j int) bool { return containers[i].ID < containers[j].ID })

		containerSet := map[string]bool{}
		for _, c := range containers {
			containerSet[c.ID] = true
		}

		keys := make([]string, 0, len(data.Samples))
		for key := range data.Samples {
			keys = append(keys, key)
		}
		sort.Strings(keys)

		samples := []model.Sample{}
		nodeLoad := map[string][]model.Sample{}
		for _, key := range keys {
			ss := data.Samples[key]
			if strings.HasPrefix(key, "node:") {
				node := key[len("node:"):]
				nodeLoad[node] = append(nodeLoad[node], ss...)
				continue
			}
			if !containerSet[key] {
				continue
			}
			samples = append(samples, ss...)
		}

		f := correlate.AnalyzePhase(correlate.Input{
			Phase:         phase,
			Tasks:         tasks,
			Containers:    containers,
			Samples:       samples,
			NodeLoad:      nodeLoad,
			NodeClockSkew: estimateClockSkew(containers, data.Samples),
		}, cfg)
		if f != nil {
			out = append(out, *f)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].CombinedScore != out[j].CombinedScore {
			return out[i].CombinedScore > out[j].CombinedScore
		}
		if !out[i].WindowStart.Equal(out[j].WindowStart) {
			return out[i].WindowStart.Before(out[j].WindowStart)
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// estimateClockSkew compares the first sample of a container with the start
// reported by YARN. The raw difference contains the normal collection lag, so
// a node is only flagged when its median stands apart from the cluster median.
func estimateClockSkew(containers []model.Container, samples map[string][]model.Sample) map[string]int {
	byNode := map[string][]float64{}
	all := []float64{}
	for _, c := range containers {
		ss := samples[c.ID]
		if len(ss) == 0 || c.StartTime.IsZero() {
			continue
		}
		first := ss[0].Time
		for _, s := range ss[1:] {
			if s.Time.Before(first) {
				first = s.Time
			}
		}
		d := first.Sub(c.StartTime).Seconds()
		byNode[c.NodeID] = append(byNode[c.NodeID], d)
		all = append(all, d)
	}
	if len(byNode) < 2 || len(all) < 4 {
		return nil
	}
	base := medianValue(all)
	out := map[string]int{}
	for node, vals := range byNode {
		offset := int(math.Round((medianValue(vals) - base) * 1000))
		if offset != 0 {
			out[node] = offset
		}
	}
	return out
}

func medianValue(x []float64) float64 {
	if len(x) == 0 {
		return 0
	}
	y := append([]float64(nil), x...)
	sort.Float64s(y)
	n := len(y)
	if n%2 == 1 {
		return y[n/2]
	}
	return (y[n/2-1] + y[n/2]) / 2
}

// ApproxNow is used by callers that need a stable clock in tests.
func ApproxNow() time.Time { return time.Now().UTC() }
