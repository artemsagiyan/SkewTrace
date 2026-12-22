package scenario

import (
	"fmt"
	"math/rand"
	"sort"
	"time"

	"skewtrace/internal/model"
	"skewtrace/internal/store"
)

// Definition describes one reproducible scenario. The expected values are the
// ground truth used by the evaluator; they are never derived from a finding.
type Definition struct {
	ID               string   `json:"id"`
	Name             string   `json:"name"`
	Description      string   `json:"description"`
	Data             string   `json:"data"`
	SizeGB           int      `json:"size_gb"`
	Seed             int64    `json:"seed"`
	Tasks            int      `json:"tasks"`
	HotShare         float64  `json:"hot_share,omitempty"`
	SlowNode         string   `json:"slow_node,omitempty"`
	ExpectedFinding  bool     `json:"expected_finding"`
	ExpectedType     string   `json:"expected_type,omitempty"`
	ExpectedCause    string   `json:"expected_cause,omitempty"`
	ExpectedNode     string   `json:"expected_node,omitempty"`
	ExpectedPhase    string   `json:"expected_phase,omitempty"`
	MissingSamples   float64  `json:"missing_samples,omitempty"`
	ClockSkewSeconds int      `json:"clock_skew_seconds,omitempty"`
	Notes            []string `json:"notes,omitempty"`
}

type Truth struct {
	ScenarioID      string    `json:"scenario_id"`
	HasSkew         bool      `json:"has_skew"`
	ExpectedType    string    `json:"expected_type,omitempty"`
	ExpectedCause   string    `json:"expected_cause,omitempty"`
	ExpectedTaskID  string    `json:"expected_task_id,omitempty"`
	ExpectedNodeID  string    `json:"expected_node_id,omitempty"`
	ExpectedPhaseID string    `json:"expected_phase_id,omitempty"`
	Seed            int64     `json:"seed"`
	GeneratedAt     time.Time `json:"generated_at"`
}

type Bundle struct {
	Definition Definition        `json:"definition"`
	Data       store.Data        `json:"data"`
	Truth      Truth             `json:"truth"`
	AppID      string            `json:"app_id"`
	PhaseIDs   map[string]string `json:"phase_ids"`
	TaskIDs    map[string]string `json:"task_ids"`
}

func List() []Definition {
	defs := []Definition{
		{
			ID: "S1", Name: "Равномерный WordCount", Description: "Ключи распределены близко к равномерному, перекоса нет.",
			Data: "uniform", SizeGB: 2, Seed: 101, Tasks: 20, ExpectedFinding: false,
			Notes: []string{"контроль ложных срабатываний"},
		},
		{
			ID: "S2", Name: "WordCount, горячий ключ 20 процентов", Description: "Один ключ занимает около 20 процентов строк.",
			Data: "moderate-skew", SizeGB: 2, Seed: 102, Tasks: 20, HotShare: 0.20,
			ExpectedFinding: true, ExpectedType: "data_skew", ExpectedCause: "hot_key_suspected",
			ExpectedNode: "worker-2", ExpectedPhase: "reduce",
		},
		{
			ID: "S3", Name: "WordCount, горячий ключ 60 процентов", Description: "Один ключ занимает около 60 процентов строк.",
			Data: "strong-skew", SizeGB: 10, Seed: 103, Tasks: 20, HotShare: 0.60,
			ExpectedFinding: true, ExpectedType: "data_skew", ExpectedCause: "hot_key_suspected",
			ExpectedNode: "worker-2", ExpectedPhase: "reduce",
		},
		{
			ID: "S4", Name: "Spark groupByKey с горячим ключом", Description: "Стадия groupByKey получает одну доминирующую партицию.",
			Data: "spark-groupby", SizeGB: 10, Seed: 104, Tasks: 24, HotShare: 0.55,
			ExpectedFinding: true, ExpectedType: "data_skew", ExpectedCause: "hot_key_suspected",
			ExpectedNode: "worker-2", ExpectedPhase: "reduce",
		},
		{
			ID: "S5", Name: "Spark join с перекосом одной стороны", Description: "Одна сторона join содержит доминирующий ключ.",
			Data: "spark-join", SizeGB: 10, Seed: 105, Tasks: 24, HotShare: 0.50,
			ExpectedFinding: true, ExpectedType: "data_skew", ExpectedCause: "hot_key_suspected",
			ExpectedNode: "worker-3", ExpectedPhase: "reduce",
		},
		{
			ID: "S6", Name: "Один большой неделимый файл", Description: "Одна map-задача читает файл, который нельзя разделить.",
			Data: "indivisible", SizeGB: 2, Seed: 106, Tasks: 16,
			ExpectedFinding: true, ExpectedType: "data_skew", ExpectedCause: "indivisible_input",
			ExpectedNode: "worker-1", ExpectedPhase: "map",
		},
		{
			ID: "S7", Name: "Медленный диск на worker-2", Description: "Три контейнера на одном узле страдают от диска, работа задач одинаковая.",
			Data: "node-degradation", SizeGB: 2, Seed: 107, Tasks: 20, SlowNode: "worker-2",
			ExpectedFinding: true, ExpectedType: "infrastructure", ExpectedCause: "node_degradation",
			ExpectedNode: "worker-2", ExpectedPhase: "reduce",
		},
		{
			ID: "S8", Name: "Нехватка памяти и spill", Description: "Одна задача много сбрасывает на диск, остальные работают ровно.",
			Data: "memory-pressure", SizeGB: 2, Seed: 108, Tasks: 20,
			ExpectedFinding: true, ExpectedType: "resource_pressure", ExpectedCause: "memory_pressure",
			ExpectedNode: "worker-3", ExpectedPhase: "reduce",
		},
		{
			ID: "S9", Name: "Две задачи одновременно", Description: "В кластере две задачи, перекос только в одной.",
			Data: "two-jobs", SizeGB: 2, Seed: 109, Tasks: 20, HotShare: 0.55,
			ExpectedFinding: true, ExpectedType: "data_skew", ExpectedCause: "hot_key_suspected",
			ExpectedNode: "worker-2", ExpectedPhase: "reduce",
		},
		{
			ID: "S10", Name: "Пропуск 30 процентов метрик", Description: "Агент теряет часть окон, логический перекос сохраняется.",
			Data: "missing-samples", SizeGB: 2, Seed: 110, Tasks: 20, HotShare: 0.55,
			MissingSamples:  0.30,
			ExpectedFinding: true, ExpectedType: "data_skew", ExpectedCause: "hot_key_suspected",
			ExpectedNode: "worker-2", ExpectedPhase: "reduce",
		},
		{
			ID: "S11", Name: "Задержка JobHistory", Description: "Логические события приходят позже, физика доступна сразу.",
			Data: "late-history", SizeGB: 2, Seed: 111, Tasks: 20, HotShare: 0.55,
			ExpectedFinding: true, ExpectedType: "data_skew", ExpectedCause: "hot_key_suspected",
			ExpectedNode: "worker-2", ExpectedPhase: "reduce",
		},
		{
			ID: "S12", Name: "Расхождение часов", Description: "Часы узла сдвинуты на две секунды.",
			Data: "clock-skew", SizeGB: 2, Seed: 112, Tasks: 20, HotShare: 0.55,
			ClockSkewSeconds: 2,
			ExpectedFinding:  true, ExpectedType: "data_skew", ExpectedCause: "hot_key_suspected",
			ExpectedNode: "worker-2", ExpectedPhase: "reduce",
		},
	}
	return defs
}

func Find(id string) (Definition, bool) {
	for _, d := range List() {
		if d.ID == id {
			return d, true
		}
	}
	return Definition{}, false
}

func Generate(def Definition) (Bundle, error) {
	if def.Tasks < 4 {
		def.Tasks = 4
	}
	if def.Seed == 0 {
		def.Seed = 1
	}
	if def.ExpectedPhase == "" {
		def.ExpectedPhase = "reduce"
	}
	rnd := rand.New(rand.NewSource(def.Seed))
	t0 := time.Date(2026, 1, 15, 10, 0, 0, 0, time.UTC).Add(time.Duration(def.Seed%7) * time.Minute)
	appID := fmt.Sprintf("application_1768464000000_%04d", 100+int(def.Seed))
	attemptID := fmt.Sprintf("appattempt_1768464000000_%04d_000001", 100+int(def.Seed))
	appName := def.Name
	app := model.App{
		ID:        appID,
		Name:      appName,
		User:      "student",
		Queue:     "default",
		State:     "FINISHED",
		StartTime: t0,
		AttemptID: attemptID,
	}
	nodes := []string{"worker-1", "worker-2", "worker-3"}
	app.Nodes = nodes

	data := store.Data{
		Apps:       map[string]*model.App{appID: &app},
		Containers: map[string]*model.Container{},
		Tasks:      map[string]*model.Task{},
		Phases:     map[string]*model.Phase{},
		Samples:    map[string][]model.Sample{},
		Findings:   []model.Finding{},
		Sources:    map[string]store.SourceState{},
	}

	phaseKind := "reduce"
	if def.ExpectedPhase == "map" {
		phaseKind = "map"
	}
	phaseID := fmt.Sprintf("%s_%d", phaseKind, def.Seed)
	phase := model.Phase{
		ID:        phaseID,
		AppID:     appID,
		Name:      phaseKind,
		Kind:      phaseKind,
		StartTime: t0,
		TaskIDs:   []string{},
	}
	taskIDs := map[string]string{}
	typeSpec := []string{"hot", "normal"}
	hotIndex := 0
	if def.HotShare >= 0.5 {
		hotIndex = 0
	} else if def.HotShare > 0 {
		hotIndex = 2
	}
	for i := 0; i < def.Tasks; i++ {
		spec := typeSpec[1]
		if def.Data == "uniform" {
			spec = "normal"
		} else if def.Data == "indivisible" {
			if i == 0 {
				spec = "big-input"
			}
		} else if def.Data == "node-degradation" {
			spec = "normal"
		} else if def.Data == "memory-pressure" {
			if i == hotIndex {
				spec = "memory"
			}
		} else if i == hotIndex {
			spec = "hot"
		}
		kind := "reduce"
		if phaseKind == "map" {
			kind = "map"
		}
		start := t0.Add(time.Duration(i%5) * 3 * time.Second)
		dur := time.Duration(90+rnd.Intn(30)) * time.Second
		if spec == "hot" || spec == "memory" || spec == "big-input" {
			dur = time.Duration(170+rnd.Intn(40)) * time.Second
		}
		if def.Data == "node-degradation" && i%len(nodes) == 1 {
			dur += 50 * time.Second
		}
		taskID := fmt.Sprintf("task_%s_%s_%06d", appID[len("application_"):], map[string]string{"map": "m", "reduce": "r"}[kind], i)
		containerID := fmt.Sprintf("container_e12_%s_01_%06d", appID[len("application_"):], 20+i)
		node := nodes[i%len(nodes)]
		if spec == "hot" || spec == "memory" || spec == "big-input" {
			switch def.ID {
			case "S5":
				node = "worker-3"
			case "S8":
				node = "worker-3"
			case "S6":
				node = "worker-1"
			default:
				node = "worker-2"
			}
		}
		task := model.Task{
			ID:           taskID,
			AppID:        appID,
			PhaseID:      phaseID,
			Kind:         kind,
			AttemptID:    taskID + "_0",
			StartTime:    start,
			FinishTime:   start.Add(dur),
			DurationMS:   dur.Milliseconds(),
			ContainerID:  containerID,
			NodeID:       node,
			Status:       "SUCCEEDED",
			AttemptCount: 1,
			Speculative:  def.Data == "uniform" && i == def.Tasks-1,
		}
		baseWork := int64(1200<<20) + int64(rnd.Intn(120)<<20)
		switch def.Data {
		case "uniform":
			task.ShuffleReadBytes = baseWork + int64(rnd.Intn(80)<<20)
			task.ShuffleWriteBytes = 800 << 20
			task.InputBytes = 512 << 20
			task.InputRecords = 1_000_000
			task.OutputRecords = 900_000
		case "indivisible":
			if spec == "big-input" {
				task.InputBytes = int64(def.SizeGB) << 30
				task.InputRecords = 30_000_000
			} else {
				task.InputBytes = 128 << 20
				task.InputRecords = 100_000
			}
			task.ShuffleWriteBytes = 100 << 20
		case "node-degradation":
			task.ShuffleReadBytes = baseWork
			task.ShuffleWriteBytes = 800 << 20
			task.InputBytes = 512 << 20
		case "memory-pressure":
			if spec == "memory" {
				task.ShuffleReadBytes = 8 << 30
				task.SpillBytes = 10 << 30
			} else {
				task.ShuffleReadBytes = baseWork
				task.SpillBytes = 80 << 20
			}
		case "spark-groupby", "spark-join", "two-jobs", "missing-samples", "late-history", "clock-skew":
			if spec == "hot" {
				task.ShuffleReadBytes = 28 << 30
				task.ShuffleWriteBytes = 4 << 30
			} else {
				task.ShuffleReadBytes = baseWork
				task.ShuffleWriteBytes = 800 << 20
			}
			task.InputBytes = 2 << 30
		default:
			if spec == "hot" {
				if def.HotShare > 0 && def.HotShare < 0.4 {
					task.ShuffleReadBytes = 6 << 30
					task.ShuffleWriteBytes = 900 << 20
				} else {
					task.ShuffleReadBytes = 38 << 30
					task.ShuffleWriteBytes = 6 << 30
				}
			} else {
				task.ShuffleReadBytes = baseWork
				task.ShuffleWriteBytes = 800 << 20
			}
			task.InputBytes = 512 << 20
		}

		container := model.Container{
			ID:                containerID,
			AppID:             appID,
			NodeID:            node,
			Host:              node + ":8041",
			StartTime:         start.Add(-2 * time.Second),
			FinishTime:        start.Add(dur + 2*time.Second),
			Vcores:            1,
			MemoryMB:          1024,
			TaskAttemptID:     task.AttemptID,
			CgroupPath:        "/sys/fs/cgroup/yarn/" + containerID,
			MappingPath:       "jobhistory->container",
			MappingConfidence: 0.95,
		}
		// Spark scenarios still do not have a container id in REST. Mark the
		// mapping honestly instead of pretending it is exact.
		if def.Data == "spark-groupby" || def.Data == "spark-join" {
			container.MappingPath = "am_log->container"
			container.MappingConfidence = 0.78
		}
		data.Containers[containerID] = &container
		data.Tasks[taskID] = &task
		taskIDs[fmt.Sprintf("%d", i)] = taskID
		phase.TaskIDs = append(phase.TaskIDs, taskID)
		if task.FinishTime.After(phase.FinishTime) {
			phase.FinishTime = task.FinishTime
		}

		hot := spec == "hot" || spec == "memory" || spec == "big-input"
		moderateHot := hot && def.HotShare > 0 && def.HotShare < 0.4
		nodeSlow := def.Data == "node-degradation" && node == def.SlowNode
		netLimited := def.Data == "network-limited"
		cpuRate := 0.25 + rnd.Float64()*0.05
		netRate := 2e6 + rnd.Float64()*2e5
		diskRate := 0.4e6 + rnd.Float64()*1e5
		mem := uint64(280<<20) + uint64(rnd.Intn(30)<<20)
		if hot {
			if moderateHot {
				cpuRate = 2.0 + rnd.Float64()*0.2
				netRate = 28e6 + rnd.Float64()*2e6
				diskRate = 5e6 + rnd.Float64()*5e5
				mem = 1200 << 20
			} else {
				cpuRate = 3.4 + rnd.Float64()*0.3
				netRate = 48e6 + rnd.Float64()*4e6
				diskRate = 9e6 + rnd.Float64()*1e6
				mem = 1800 << 20
			}
		}
		if nodeSlow {
			cpuRate = 1.6
			diskRate = 14e6
		}
		if netLimited {
			cpuRate = 0.2
			netRate = 60e6
		}
		samples := makeSamples(containerID, node, start, start.Add(dur), cpuRate, netRate, diskRate, mem, 5*time.Second)
		if def.MissingSamples > 0 {
			keep := []model.Sample{}
			for _, s := range samples {
				if rnd.Float64() < def.MissingSamples {
					continue
				}
				keep = append(keep, s)
			}
			samples = keep
		}
		clockNode := def.ExpectedNode
		if clockNode == "" {
			clockNode = "worker-2"
		}
		if def.ClockSkewSeconds != 0 && node == clockNode {
			for j := range samples {
				samples[j].Time = samples[j].Time.Add(time.Duration(def.ClockSkewSeconds) * time.Second)
			}
		}
		data.Samples[containerID] = samples
	}
	phase.Complete = true
	data.Phases[phaseID] = &phase
	app.FinishTime = phase.FinishTime

	for _, node := range nodes {
		load := 0.7 + rnd.Float64()*0.2
		if def.Data == "node-degradation" && node == def.SlowNode {
			load = 7.5
		}
		if def.Data == "network-limited" && node == "worker-2" {
			load = 6.0
		}
		if def.Data != "uniform" && node == def.ExpectedNode {
			load = 5.5 + rnd.Float64()
		}
		ns := makeNodeSamples(node, phase.StartTime, phase.FinishTime, load, 15*time.Second)
		data.Samples["node:"+node] = ns
	}

	truth := Truth{
		ScenarioID:      def.ID,
		HasSkew:         def.ExpectedFinding,
		ExpectedType:    def.ExpectedType,
		ExpectedCause:   def.ExpectedCause,
		ExpectedNodeID:  def.ExpectedNode,
		ExpectedPhaseID: phaseID,
		Seed:            def.Seed,
		GeneratedAt:     time.Now().UTC(),
	}
	if def.ExpectedFinding {
		// The hot task is the one with the largest phase metric.
		var best model.Task
		var bestV int64
		for _, task := range data.Tasks {
			v, _ := model.PhaseMetric(*task, phaseKind)
			if v > bestV {
				bestV = v
				best = *task
			}
		}
		truth.ExpectedTaskID = best.ID
		if def.ExpectedNode != "" {
			truth.ExpectedNodeID = def.ExpectedNode
		}
	}
	if def.Data == "uniform" {
		truth.ExpectedType = ""
		truth.ExpectedCause = ""
		truth.ExpectedTaskID = ""
		truth.ExpectedNodeID = ""
	}

	return Bundle{
		Definition: def,
		Data:       data,
		Truth:      truth,
		AppID:      appID,
		PhaseIDs:   map[string]string{phaseKind: phaseID},
		TaskIDs:    taskIDs,
	}, nil
}

func makeSamples(containerID, node string, start, finish time.Time, cpu, net, disk float64, mem uint64, step time.Duration) []model.Sample {
	out := []model.Sample{}
	var cpuNS, netB, diskB uint64
	for t := start; !t.After(finish); t = t.Add(step) {
		s := model.Sample{
			Time:             t.UTC(),
			ContainerID:      containerID,
			NodeID:           node,
			CPUUsageNS:       cpuNS,
			CPUThrottledNS:   0,
			MemoryWorkingSet: mem,
			MemoryRSS:        mem,
			NetRxBytes:       netB,
			NetTxBytes:       netB / 2,
			BlkReadBytes:     diskB,
			BlkWriteBytes:    diskB / 2,
			Pids:             4,
			Source:           "scenario",
		}
		out = append(out, s)
		sec := step.Seconds()
		cpuNS += uint64(cpu * 1e9 * sec)
		netB += uint64(net * sec)
		diskB += uint64(disk * sec)
	}
	return out
}

func makeNodeSamples(node string, start, finish time.Time, load float64, step time.Duration) []model.Sample {
	out := []model.Sample{}
	for t := start; !t.After(finish); t = t.Add(step) {
		out = append(out, model.Sample{Time: t.UTC(), NodeID: node, Load1: load, Source: "scenario"})
	}
	return out
}

// Combine merges two scenario bundles into one store, used by S9. The second
// app has no skew and must not inherit findings from the first.
func Combine(a, b Bundle) Bundle {
	out := a
	for id, v := range b.Data.Apps {
		out.Data.Apps[id] = v
	}
	for id, v := range b.Data.Containers {
		out.Data.Containers[id] = v
	}
	for id, v := range b.Data.Tasks {
		out.Data.Tasks[id] = v
	}
	for id, v := range b.Data.Phases {
		out.Data.Phases[id] = v
	}
	for id, v := range b.Data.Samples {
		out.Data.Samples[id] = v
	}
	out.Truth = a.Truth
	return out
}

// SortedApps is a helper for deterministic reports.
func SortedApps(data store.Data) []string {
	out := make([]string, 0, len(data.Apps))
	for id := range data.Apps {
		out = append(out, id)
	}
	sort.Strings(out)
	return out
}
