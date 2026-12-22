package correlate

import (
	"math"
	"testing"
	"time"

	"skewtrace/internal/model"
)

func TestStatsIgnoreOrder(t *testing.T) {
	x := []float64{3, 1, 2, 1, 4}
	if got := median(x); got != 2 {
		t.Fatalf("median=%v", got)
	}
	if got := mean(x); math.Abs(got-2.2) > 1e-9 {
		t.Fatalf("mean=%v", got)
	}
	if got := mad(x); got != 1 {
		t.Fatalf("mad=%v", got)
	}
	if got := stddev(x); math.Abs(got-1.16619) > 1e-4 {
		t.Fatalf("stddev=%v", got)
	}
}

func TestRobustZFallsBackToStddev(t *testing.T) {
	x := make([]float64, 20)
	for i := range x {
		x[i] = 1.2
	}
	x[0] = 38
	z, used := robustZ(x)
	if used != "stddev" {
		t.Fatalf("used=%q, want stddev", used)
	}
	if z < 4 || z > 5 {
		t.Fatalf("z=%v", z)
	}
	if mad(x) != 0 {
		t.Fatal("fixture should have zero MAD")
	}
}

func TestRobustZAllEqual(t *testing.T) {
	x := []float64{5, 5, 5, 5}
	if z, used := robustZ(x); z != 0 || used != "none" {
		t.Fatalf("z=%v used=%q", z, used)
	}
}

func TestGiniBounds(t *testing.T) {
	equal := []float64{2, 2, 2, 2}
	if g := gini(equal); g != 0 {
		t.Fatalf("gini equal=%v", g)
	}
	one := []float64{0, 0, 0, 8}
	if g := gini(one); math.Abs(g-0.75) > 1e-9 {
		t.Fatalf("gini one=%v", g)
	}
}

func testPhase(kind string) model.Phase {
	start := time.Date(2026, 1, 15, 10, 0, 0, 0, time.UTC)
	return model.Phase{
		ID: "reduce_1", AppID: "app1", Name: kind, Kind: kind,
		StartTime: start, FinishTime: start.Add(6 * time.Minute), Complete: true,
	}
}

func testInput(kind string, values []int64, uniform bool) Input {
	phase := testPhase(kind)
	tasks := []model.Task{}
	containers := []model.Container{}
	samples := []model.Sample{}
	nodes := []string{"worker-1", "worker-2", "worker-3"}
	for i, v := range values {
		node := nodes[i%3]
		id := "c" + itoa(i)
		start := phase.StartTime.Add(time.Duration(i%5) * time.Second)
		finish := phase.FinishTime
		task := model.Task{
			ID: "t" + itoa(i), AppID: phase.AppID, PhaseID: phase.ID, Kind: kind,
			ContainerID: id, NodeID: node, StartTime: start, FinishTime: finish,
		}
		if kind == "reduce" {
			task.ShuffleReadBytes = v
		} else {
			task.InputBytes = v
		}
		tasks = append(tasks, task)
		containers = append(containers, model.Container{
			ID: id, AppID: phase.AppID, NodeID: node, StartTime: start, FinishTime: finish,
		})
		cpu := 0.3
		net := 2e6
		disk := 1e6
		mem := uint64(300 << 20)
		if !uniform && v > values[0]+1 {
			cpu, net, disk, mem = 3.5, 50e6, 10e6, 2<<30
		}
		samples = append(samples, makeSeries(id, node, start, finish, cpu, net, disk, mem)...)
	}
	nodeLoad := map[string][]model.Sample{}
	for _, n := range nodes {
		for tt := phase.StartTime; !tt.After(phase.FinishTime); tt = tt.Add(15 * time.Second) {
			load := 0.8
			if !uniform && n == "worker-2" {
				load = 6
			}
			nodeLoad[n] = append(nodeLoad[n], model.Sample{Time: tt, NodeID: n, Load1: load})
		}
	}
	return Input{Phase: phase, Tasks: tasks, Containers: containers, Samples: samples, NodeLoad: nodeLoad}
}

func makeSeries(id, node string, start, finish time.Time, cpu, net, disk float64, mem uint64) []model.Sample {
	out := []model.Sample{}
	var cpuNS, netB, diskB uint64
	for tt := start; !tt.After(finish); tt = tt.Add(5 * time.Second) {
		out = append(out, model.Sample{
			Time: tt, ContainerID: id, NodeID: node,
			CPUUsageNS: cpuNS, MemoryWorkingSet: mem,
			NetRxBytes: netB, NetTxBytes: netB / 2,
			BlkReadBytes: diskB, BlkWriteBytes: diskB / 2, Pids: 4,
		})
		cpuNS += uint64(cpu * 5 * 1e9)
		netB += uint64(net * 5)
		diskB += uint64(disk * 5)
	}
	return out
}

func itoa(i int) string {
	if i == 0 {
		return "0"
	}
	out := ""
	for i > 0 {
		out = string(rune('0'+i%10)) + out
		i /= 10
	}
	return out
}

func TestUniformPhaseHasNoFinding(t *testing.T) {
	values := []int64{}
	for i := 0; i < 20; i++ {
		values = append(values, int64(1200+i*7)<<20)
	}
	f := AnalyzePhase(testInput("reduce", values, true), DefaultConfig())
	if f != nil {
		t.Fatalf("uniform phase produced %+v", f)
	}
}

func TestStrongSkewIsHigh(t *testing.T) {
	values := []int64{}
	for i := 0; i < 19; i++ {
		values = append(values, 1200<<20)
	}
	values = append(values, 38<<30)
	f := AnalyzePhase(testInput("reduce", values, false), DefaultConfig())
	if f == nil {
		t.Fatal("no finding for strong skew")
	}
	if f.Level != "high" {
		t.Fatalf("level=%s score=%.3f", f.Level, f.CombinedScore)
	}
	if f.Type != "data_skew" || f.Cause != "hot_key_suspected" {
		t.Fatalf("type=%s cause=%s", f.Type, f.Cause)
	}
	if f.SuspectTaskID != "t19" || f.SuspectNodeID != "worker-2" {
		t.Fatalf("suspect task=%s node=%s", f.SuspectTaskID, f.SuspectNodeID)
	}
	if len(f.Evidence) < 3 {
		t.Fatalf("evidence=%d", len(f.Evidence))
	}
}

func TestSmallPhaseIsSkipped(t *testing.T) {
	in := testInput("reduce", []int64{38 << 30, 1 << 30, 1 << 30}, false)
	if f := AnalyzePhase(in, DefaultConfig()); f != nil {
		t.Fatalf("three tasks must be skipped: %+v", f)
	}
}

func TestClockSkewIsQualityOnly(t *testing.T) {
	values := []int64{}
	for i := 0; i < 19; i++ {
		values = append(values, 1200<<20)
	}
	values = append(values, 38<<30)
	in := testInput("reduce", values, false)
	in.NodeClockSkew = map[string]int{"worker-2": 2000}
	f := AnalyzePhase(in, DefaultConfig())
	if f == nil {
		t.Fatal("no finding")
	}
	if f.Quality.ClockSkewMS != 2000 {
		t.Fatalf("clock skew=%d", f.Quality.ClockSkewMS)
	}
	found := false
	for _, e := range f.Evidence {
		if e.Unit == "ms" && e.Value == 2000 {
			found = true
		}
	}
	if !found {
		t.Fatal("clock skew evidence missing")
	}
	if len(f.Recommendation) == 0 || f.Recommendation[0] != "проверить синхронизацию времени на узле перед разбором окна" {
		t.Fatalf("clock recommendation missing: %v", f.Recommendation)
	}
}

func TestIndivisibleInputCause(t *testing.T) {
	values := []int64{}
	for i := 0; i < 15; i++ {
		values = append(values, 128<<20)
	}
	values[0] = 8 << 30
	in := testInput("map", values, false)
	f := AnalyzePhase(in, DefaultConfig())
	if f == nil {
		t.Fatal("no finding")
	}
	if f.Cause != "indivisible_input" {
		t.Fatalf("cause=%s", f.Cause)
	}
}

func TestNodeDegradationCause(t *testing.T) {
	values := []int64{}
	for i := 0; i < 16; i++ {
		values = append(values, 1200<<20)
	}
	in := testInput("reduce", values, true)
	in.Phase.FinishTime = in.Phase.StartTime.Add(4 * time.Minute)
	for i := range in.Tasks {
		if in.Tasks[i].NodeID == "worker-2" {
			in.Tasks[i].FinishTime = in.Tasks[i].FinishTime.Add(180 * time.Second)
		}
	}
	for i := range in.Samples {
		s := &in.Samples[i]
		if s.NodeID == "worker-2" {
			s.BlkReadBytes = uint64(i) * 30e6
			s.BlkWriteBytes = uint64(i) * 10e6
		}
	}
	in.NodeLoad["worker-2"] = nil
	for tt := in.Phase.StartTime; !tt.After(in.Phase.FinishTime); tt = tt.Add(15 * time.Second) {
		in.NodeLoad["worker-2"] = append(in.NodeLoad["worker-2"], model.Sample{Time: tt, NodeID: "worker-2", Load1: 9})
	}
	f := AnalyzePhase(in, DefaultConfig())
	if f == nil {
		t.Fatal("no finding for node load")
	}
	if f.Type != "infrastructure" || f.Cause != "node_degradation" {
		t.Fatalf("type=%s cause=%s", f.Type, f.Cause)
	}
}

func TestValidateConfig(t *testing.T) {
	cfg := DefaultConfig()
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	cfg.Step = cfg.Window + time.Second
	if err := cfg.Validate(); err == nil {
		t.Fatal("step larger than window must fail")
	}
}
