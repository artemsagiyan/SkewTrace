package correlate

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"skewtrace/internal/model"
)

type Config struct {
	Window             time.Duration
	Step               time.Duration
	MinTasks           int
	MinDuration        time.Duration
	CandidateThreshold float64
	FindingThreshold   float64
	AlertThreshold     float64
	MinPointsPerWindow int
	ClockSkewLimit     time.Duration
}

func DefaultConfig() Config {
	return Config{
		Window:             30 * time.Second,
		Step:               15 * time.Second,
		MinTasks:           4,
		MinDuration:        60 * time.Second,
		CandidateThreshold: 0.60,
		FindingThreshold:   0.62,
		AlertThreshold:     0.82,
		MinPointsPerWindow: 2,
		ClockSkewLimit:     100 * time.Millisecond,
	}
}

func (c Config) Validate() error {
	if c.Window <= 0 || c.Step <= 0 {
		return fmt.Errorf("window and step must be positive")
	}
	if c.Step > c.Window {
		return fmt.Errorf("step must not exceed window")
	}
	if c.MinTasks < 2 {
		return fmt.Errorf("min_tasks must be at least 2")
	}
	if c.FindingThreshold <= 0 || c.FindingThreshold > 1 {
		return fmt.Errorf("finding_threshold must be in (0,1]")
	}
	if c.ClockSkewLimit < 0 {
		return fmt.Errorf("clock_skew_limit must not be negative")
	}
	return nil
}

// Input is the data needed to score one phase.
type Input struct {
	Phase      model.Phase
	Tasks      []model.Task
	Containers []model.Container
	Samples    []model.Sample // container samples with ContainerID set
	NodeLoad   map[string][]model.Sample
	// NodeClockSkew is the estimated offset of each node relative to the
	// cluster median. It is a quality signal and never changes the score.
	NodeClockSkew map[string]int
}

type logicalScore struct {
	Value      float64
	N          int
	S          float64
	R          float64
	G          float64
	Z          float64
	K          float64
	NR         float64
	NG         float64
	NZ         float64
	NMetric    string
	MaxTask    model.Task
	MaxValue   float64
	Median     float64
	ZFallback  string
	TotalTasks int
}

type physicalScore struct {
	Value         float64
	Groups        map[string]float64
	Present       []string
	Missing       []string
	Dominant      string
	TopContainer  string
	TopNode       string
	Coverage      float64
	NodePressure  map[string]float64
	NodeSlowdown  map[string]float64
	SlowNode      string
	ContainerWork map[string]float64
	Rates         map[string]containerRates
}

type containerRates struct {
	CPU      float64
	Memory   float64
	Net      float64
	Disk     float64
	IOWait   float64
	Throttle float64
	Node     string
}

// AnalyzePhase scores every sliding window of a phase and keeps the strongest
// window. A nil result means the phase produced no finding.
func AnalyzePhase(in Input, cfg Config) *model.Finding {
	if cfg.Window == 0 {
		cfg = DefaultConfig()
	}
	in = normalized(in)
	phase := in.Phase
	finish := phase.FinishTime
	if finish.IsZero() || !finish.After(phase.StartTime) {
		finish = latestTime(in)
	}
	if finish.IsZero() {
		finish = phase.StartTime.Add(cfg.Window)
	}
	if finish.Sub(phase.StartTime) < cfg.MinDuration {
		return nil
	}

	var best *model.Finding
	var bestCombined float64
	for ws := phase.StartTime; !ws.After(finish); ws = ws.Add(cfg.Step) {
		we := ws.Add(cfg.Window)
		if we.After(finish) {
			we = finish
		}
		if we.Sub(ws) < cfg.Step {
			break
		}
		f := scoreWindow(in, ws, we, cfg)
		if f == nil {
			continue
		}
		// A confirmed window must beat an early one with the same logical
		// score, so the stronger level is only a bonus, not the whole rank.
		rank := math.Round((f.CombinedScore+0.15*math.Max(f.LogicalScore, f.PhysicalScore))*1e9) / 1e9
		// Ranks are rounded because float sums over map-derived data can differ
		// in the last bits. The loop visits windows from early to late, so a
		// strict comparison keeps the earliest of equal candidates.
		if best == nil || rank > bestCombined {
			best = f
			bestCombined = rank
		}
	}
	return best
}

// normalized copies and orders the input. Sliding windows sum values from
// several collections, and Go maps do not define iteration order. Fixing the
// order here keeps scores reproducible and stops two nearly equal windows
// from trading places between analysis passes.
func normalized(in Input) Input {
	in.Tasks = append([]model.Task(nil), in.Tasks...)
	model.SortTasks(in.Tasks)

	in.Containers = append([]model.Container(nil), in.Containers...)
	sort.Slice(in.Containers, func(i, j int) bool {
		return in.Containers[i].ID < in.Containers[j].ID
	})

	in.Samples = append([]model.Sample(nil), in.Samples...)
	sortSamples(in.Samples)

	oldLoad := in.NodeLoad
	in.NodeLoad = make(map[string][]model.Sample, len(oldLoad))
	for node, ss := range oldLoad {
		cp := append([]model.Sample(nil), ss...)
		sortSamples(cp)
		in.NodeLoad[node] = cp
	}
	return in
}

func sortSamples(ss []model.Sample) {
	sort.Slice(ss, func(i, j int) bool {
		a, b := ss[i], ss[j]
		if !a.Time.Equal(b.Time) {
			return a.Time.Before(b.Time)
		}
		if a.ContainerID != b.ContainerID {
			return a.ContainerID < b.ContainerID
		}
		if a.NodeID != b.NodeID {
			return a.NodeID < b.NodeID
		}
		if a.Load1 != b.Load1 {
			return a.Load1 < b.Load1
		}
		if a.CPUUsageNS != b.CPUUsageNS {
			return a.CPUUsageNS < b.CPUUsageNS
		}
		if a.CPUThrottledNS != b.CPUThrottledNS {
			return a.CPUThrottledNS < b.CPUThrottledNS
		}
		if a.MemoryWorkingSet != b.MemoryWorkingSet {
			return a.MemoryWorkingSet < b.MemoryWorkingSet
		}
		if a.MemoryRSS != b.MemoryRSS {
			return a.MemoryRSS < b.MemoryRSS
		}
		if a.NetRxBytes != b.NetRxBytes {
			return a.NetRxBytes < b.NetRxBytes
		}
		if a.NetTxBytes != b.NetTxBytes {
			return a.NetTxBytes < b.NetTxBytes
		}
		if a.BlkReadBytes != b.BlkReadBytes {
			return a.BlkReadBytes < b.BlkReadBytes
		}
		if a.BlkWriteBytes != b.BlkWriteBytes {
			return a.BlkWriteBytes < b.BlkWriteBytes
		}
		if a.IOWaitNS != b.IOWaitNS {
			return a.IOWaitNS < b.IOWaitNS
		}
		if a.Pids != b.Pids {
			return a.Pids < b.Pids
		}
		return a.Source < b.Source
	})
}

func scoreWindow(in Input, ws, we time.Time, cfg Config) *model.Finding {
	ls, ok := scoreLogical(in, ws, we, cfg)
	if !ok {
		return nil
	}
	ps, ok := scorePhysical(in, ws, we, cfg)
	if !ok {
		return nil
	}
	combined := 0.65*ls.Value + 0.35*ps.Value

	early := ls.Value >= 0.62 && ps.Value < 0.55
	nodeOnly := ls.Value < 0.60 && ls.R < 2.0 && ps.Value >= 0.70 &&
		nodeEvidence(ps) && ps.SlowNode != ""
	if !early && !nodeOnly && combined < cfg.FindingThreshold {
		return nil
	}
	if ls.Value < cfg.CandidateThreshold && ps.Value < 0.70 {
		return nil
	}

	cause, causeConf, recs := classify(in, ls, ps)
	typ := "data_skew"
	switch cause {
	case "node_degradation", "network_limited":
		typ = "infrastructure"
	case "memory_pressure":
		typ = "resource_pressure"
	}

	suspectTask := ls.MaxTask
	suspectContainer := suspectTask.ContainerID
	if suspectContainer == "" {
		suspectContainer = ps.TopContainer
	}
	suspectNode := suspectTask.NodeID
	if suspectNode == "" {
		suspectNode = ps.TopNode
	}
	if suspectNode == "" {
		for _, c := range in.Containers {
			if c.ID == suspectContainer {
				suspectNode = c.NodeID
				break
			}
		}
	}
	if suspectNode == "" && suspectContainer != "" {
		if r, ok := ps.Rates[suspectContainer]; ok {
			suspectNode = r.Node
		}
	}

	mappingPath, mappingConf := mappingFor(suspectTask, suspectContainer, in.Containers)
	f := &model.Finding{
		ID:                 model.FindingID(in.Phase.AppID, in.Phase.ID, ws),
		AppID:              in.Phase.AppID,
		PhaseID:            in.Phase.ID,
		WindowStart:        ws.UTC(),
		WindowEnd:          we.UTC(),
		Type:               typ,
		Cause:              cause,
		CauseConfidence:    round3(causeConf),
		Level:              model.Level(combined),
		LogicalScore:       round3(ls.Value),
		PhysicalScore:      round3(ps.Value),
		CombinedScore:      round3(combined),
		SkewCoefficient:    round3(ls.K),
		SuspectTaskID:      suspectTask.ID,
		SuspectContainerID: suspectContainer,
		SuspectNodeID:      suspectNode,
		MappingPath:        mappingPath,
		MappingConfidence:  mappingConf,
		Recommendation:     recs,
		Status:             "new",
		CreatedAt:          time.Now().UTC(),
		Quality: model.Quality{
			MissingGroups:     ps.Missing,
			ReportedTaskRatio: round3(float64(ls.N) / math.Max(1, float64(ls.TotalTasks))),
			SampleCoverage:    round3(ps.Coverage),
		},
	}
	if early {
		f.Recommendation = append([]string{"наблюдение ранней стадии: физическая перегрузка еще не подтверждена"}, f.Recommendation...)
	}
	f.Evidence = buildEvidence(ls, ps, in)
	if skew, ok := in.NodeClockSkew[suspectNode]; ok && skew != 0 {
		f.Quality.ClockSkewMS = skew
		limit := cfg.ClockSkewLimit
		if limit <= 0 {
			limit = 100 * time.Millisecond
		}
		if time.Duration(absInt(skew))*time.Millisecond > limit {
			f.Evidence = append(f.Evidence, model.Evidence{
				Text:  fmt.Sprintf("часы узла %s расходятся с остальными на %d мс", suspectNode, skew),
				Value: float64(skew),
				Unit:  "ms",
			})
			f.Recommendation = append([]string{"проверить синхронизацию времени на узле перед разбором окна"}, f.Recommendation...)
		}
	}
	return f
}

func scoreLogical(in Input, ws, we time.Time, cfg Config) (logicalScore, bool) {
	type cand struct {
		t model.Task
		v float64
	}
	cands := []cand{}
	total := 0
	for _, t := range in.Tasks {
		total++
		start := t.StartTime
		if start.IsZero() {
			start = in.Phase.StartTime
		}
		finish := t.FinishTime
		if finish.IsZero() || finish.Before(start) {
			finish = in.Phase.FinishTime
			if finish.IsZero() || finish.Before(start) {
				finish = we
			}
		}
		if start.After(we) || finish.Before(ws) {
			continue
		}
		metric, name := model.PhaseMetric(t, in.Phase.Kind)
		if metric <= 0 {
			continue
		}
		dur := finish.Sub(start)
		frac := 1.0
		if dur > 0 {
			overlap := minTime(finish, we).Sub(maxTime(start, ws))
			if overlap <= 0 {
				continue
			}
			frac = float64(overlap) / float64(dur)
			if frac > 1 {
				frac = 1
			}
		}
		v := float64(metric) * frac
		if v <= 0 {
			continue
		}
		cands = append(cands, cand{t: t, v: v})
		_ = name
	}
	if len(cands) < cfg.MinTasks {
		return logicalScore{}, false
	}
	sort.Slice(cands, func(i, j int) bool {
		if cands[i].v == cands[j].v {
			return cands[i].t.ID < cands[j].t.ID
		}
		return cands[i].v > cands[j].v
	})
	vals := make([]float64, len(cands))
	var sum float64
	for i, c := range cands {
		vals[i] = c.v
		sum += c.v
	}
	m := median(vals)
	if sum <= 0 || m <= 0 {
		return logicalScore{}, false
	}
	s := cands[0].v / sum
	r := cands[0].v / m
	g := gini(vals)
	z, fallback := robustZ(vals)
	n := float64(len(vals))
	k := 0.0
	if n > 1 {
		k = clamp01((s - 1/n) / (1 - 1/n))
	}
	nr := clamp01(math.Log(1+r) / math.Log(21))
	ng := clamp01(g / 0.75)
	nz := clamp01(z / 6)
	l := 0.35*nr + 0.20*ng + 0.25*nz + 0.20*k
	metricName := func() string {
		_, name := model.PhaseMetric(cands[0].t, in.Phase.Kind)
		return name
	}()
	return logicalScore{
		Value:      clamp01(l),
		N:          len(vals),
		S:          s,
		R:          r,
		G:          g,
		Z:          z,
		K:          k,
		NR:         nr,
		NG:         ng,
		NZ:         nz,
		NMetric:    metricName,
		MaxTask:    cands[0].t,
		MaxValue:   cands[0].v,
		Median:     m,
		ZFallback:  fallback,
		TotalTasks: total,
	}, true
}

func scorePhysical(in Input, ws, we time.Time, cfg Config) (physicalScore, bool) {
	active := map[string]string{}
	for _, c := range in.Containers {
		start := c.StartTime
		finish := c.FinishTime
		if finish.IsZero() || finish.Before(start) {
			finish = we
		}
		if (start.IsZero() || !start.After(we)) && (finish.IsZero() || !finish.Before(ws)) {
			active[c.ID] = c.NodeID
		}
	}
	byContainer := map[string][]model.Sample{}
	for _, s := range in.Samples {
		if s.ContainerID == "" || s.Time.Before(ws) || s.Time.After(we) {
			continue
		}
		if _, ok := active[s.ContainerID]; !ok {
			// Samples also define activity when the container table is partial.
			active[s.ContainerID] = s.NodeID
		}
		byContainer[s.ContainerID] = append(byContainer[s.ContainerID], s)
	}
	if len(byContainer) == 0 {
		return physicalScore{}, false
	}

	work := map[string]float64{}
	for _, t := range in.Tasks {
		start := t.StartTime
		if start.IsZero() {
			start = in.Phase.StartTime
		}
		finish := t.FinishTime
		if finish.IsZero() || finish.Before(start) {
			finish = we
		}
		if start.After(we) || finish.Before(ws) {
			continue
		}
		metric, _ := model.PhaseMetric(t, in.Phase.Kind)
		dur := finish.Sub(start)
		frac := 1.0
		if dur > 0 {
			frac = float64(minTime(finish, we).Sub(maxTime(start, ws))) / float64(dur)
		}
		if frac < 0 {
			frac = 0
		}
		if frac > 1 {
			frac = 1
		}
		work[t.ContainerID] += float64(metric) * frac
	}

	rates := map[string]containerRates{}
	coverageNum, coverageDen := 0, 0
	missing := []string{}
	containerIDs := make([]string, 0, len(byContainer))
	for id := range byContainer {
		containerIDs = append(containerIDs, id)
	}
	sort.Strings(containerIDs)
	for _, id := range containerIDs {
		r, ok, cov := ratesFor(byContainer[id], cfg)
		coverageNum += cov.have
		coverageDen += cov.want
		if !ok {
			continue
		}
		if r.Node == "" {
			r.Node = active[id]
		}
		rates[id] = r
	}
	if len(rates) < 2 {
		return physicalScore{}, false
	}

	nodeLoad := map[string]float64{}
	nodeNames := make([]string, 0, len(in.NodeLoad))
	for node := range in.NodeLoad {
		nodeNames = append(nodeNames, node)
	}
	sort.Strings(nodeNames)
	for _, node := range nodeNames {
		ns := in.NodeLoad[node]
		var vals []float64
		for _, s := range ns {
			if s.Time.Before(ws) || s.Time.After(we) {
				continue
			}
			if s.Load1 > 0 {
				vals = append(vals, s.Load1)
			}
		}
		if len(vals) > 0 {
			nodeLoad[node] = mean(vals)
		}
	}
	nodePressure := map[string]float64{}
	if len(nodeLoad) >= 2 {
		nodes := make([]string, 0, len(nodeLoad))
		vals := make([]float64, 0, len(nodeLoad))
		for _, n := range nodeNames {
			if v, ok := nodeLoad[n]; ok {
				nodes = append(nodes, n)
				vals = append(vals, v)
			}
		}
		if z, _ := robustZ(vals); z > 0 {
			med := median(vals)
			scale := 1.4826 * mad(vals)
			if scale == 0 {
				scale = stddev(vals)
			}
			if scale > 0 {
				for i, n := range nodes {
					nodePressure[n] = math.Abs(vals[i]-med) / scale
				}
			}
		}
	}

	nodeSlowdown, slowNode := durationPressure(in, ws, we)

	ids := make([]string, 0, len(rates))
	for id := range rates {
		ids = append(ids, id)
	}
	sort.Strings(ids)

	groups := map[string][]float64{}
	for _, id := range ids {
		r := rates[id]
		groups["cpu"] = append(groups["cpu"], r.CPU)
		groups["memory"] = append(groups["memory"], r.Memory)
		groups["net"] = append(groups["net"], r.Net)
		groups["disk"] = append(groups["disk"], r.Disk)
		if z, ok := nodePressure[r.Node]; ok {
			groups["node"] = append(groups["node"], z)
		}
	}
	allGroups := []string{"cpu", "memory", "net", "disk", "node"}
	pg := map[string]float64{}
	present := []string{}
	for _, g := range allGroups {
		vals := groups[g]
		if len(vals) < 2 {
			missing = append(missing, g)
			continue
		}
		z, _ := robustZ(vals)
		pg[g] = clamp01(z / 4.5)
		if len(vals) >= 2 {
			present = append(present, g)
		}
	}
	if len(pg) == 0 {
		return physicalScore{}, false
	}
	vals := make([]float64, 0, len(pg))
	for _, g := range allGroups {
		if v, ok := pg[g]; ok {
			vals = append(vals, v)
		}
	}
	maxv := 0.0
	for _, v := range vals {
		if v > maxv {
			maxv = v
		}
	}
	p := 0.6*maxv + 0.4*topMean(vals, 3)
	above := 0
	for _, v := range vals {
		if v >= 0.5 {
			above++
		}
	}
	switch {
	case above >= 3:
		p = clamp01(p + 0.1)
	case above == 1:
		p = clamp01(p * 0.8)
	}

	dominant := ""
	bestGroup := 0.0
	for _, g := range allGroups {
		v, ok := pg[g]
		if !ok {
			continue
		}
		if v > bestGroup {
			bestGroup = v
			dominant = g
		}
	}
	topContainer := ""
	topRate := -1.0
	for _, id := range ids {
		r := rates[id]
		score := r.CPU + r.Net/1e8 + r.Disk/1e8 + r.Memory/1e8
		if score > topRate {
			topRate = score
			topContainer = id
		}
	}
	topNode := ""
	topNodeVal := 0.0
	for _, n := range nodeNames {
		v, ok := nodeLoad[n]
		if !ok {
			continue
		}
		if v > topNodeVal {
			topNodeVal = v
			topNode = n
		}
	}
	coverage := 1.0
	if coverageDen > 0 {
		coverage = float64(coverageNum) / float64(coverageDen)
		if coverage > 1 {
			coverage = 1
		}
	}
	return physicalScore{
		Value:         clamp01(p),
		Groups:        pg,
		Present:       present,
		Missing:       missing,
		Dominant:      dominant,
		TopContainer:  topContainer,
		TopNode:       topNode,
		Coverage:      coverage,
		NodePressure:  nodePressure,
		NodeSlowdown:  nodeSlowdown,
		SlowNode:      slowNode,
		ContainerWork: work,
		Rates:         rates,
	}, true
}

type coverage struct{ have, want int }

func ratesFor(ss []model.Sample, cfg Config) (containerRates, bool, coverage) {
	cov := coverage{want: int(cfg.Window / (5 * time.Second))}
	if cov.want < 1 {
		cov.want = 1
	}
	cov.have = len(ss)
	if len(ss) < cfg.MinPointsPerWindow {
		return containerRates{}, false, cov
	}
	first, last := ss[0], ss[len(ss)-1]
	dt := last.Time.Sub(first.Time).Seconds()
	if dt <= 0 {
		return containerRates{}, false, cov
	}
	r := containerRates{Node: model.NormalizeNode(last.NodeID)}
	var memSum float64
	memN := 0
	okCPU, okNet, okDisk := false, false, false
	var cpu, net, disk, ioWait, throttle float64
	prev := first
	for _, s := range ss[1:] {
		ddt := s.Time.Sub(prev.Time).Seconds()
		if ddt > 0 {
			if s.CPUUsageNS >= prev.CPUUsageNS {
				cpu += float64(s.CPUUsageNS-prev.CPUUsageNS) / 1e9 / ddt
				okCPU = true
			}
			if s.CPUThrottledNS >= prev.CPUThrottledNS {
				throttle += float64(s.CPUThrottledNS-prev.CPUThrottledNS) / 1e9 / ddt
			}
			if s.NetRxBytes >= prev.NetRxBytes && s.NetTxBytes >= prev.NetTxBytes {
				net += float64((s.NetRxBytes-prev.NetRxBytes)+(s.NetTxBytes-prev.NetTxBytes)) / ddt
				okNet = true
			}
			if s.BlkReadBytes >= prev.BlkReadBytes && s.BlkWriteBytes >= prev.BlkWriteBytes {
				disk += float64((s.BlkReadBytes-prev.BlkReadBytes)+(s.BlkWriteBytes-prev.BlkWriteBytes)) / ddt
				okDisk = true
			}
			if s.IOWaitNS >= prev.IOWaitNS {
				ioWait += float64(s.IOWaitNS-prev.IOWaitNS) / 1e9 / ddt
			}
		}
		if s.MemoryWorkingSet > 0 {
			memSum += float64(s.MemoryWorkingSet)
			memN++
		}
		prev = s
	}
	r.CPU = cpu
	r.Net = net
	r.Disk = disk
	r.IOWait = ioWait
	r.Throttle = throttle
	if memN > 0 {
		r.Memory = memSum / float64(memN)
	}
	if !okCPU && !okNet && !okDisk && r.Memory == 0 {
		return containerRates{}, false, cov
	}
	return r, true, cov
}

func classify(in Input, ls logicalScore, ps physicalScore) (string, float64, []string) {
	kind := strings.ToLower(in.Phase.Kind)
	dominant := ps.Dominant
	conf := 0.5
	cause := "unknown_skew"
	recs := []string{"проверить распределение данных по задачам и партициям"}

	if ls.Value < 0.60 && ps.Value >= 0.70 && ps.SlowNode != "" {
		cause = "node_degradation"
		conf = 0.55 + 0.35*ps.Value
		if ps.Groups["node"] > 0.4 || dominant == "node" {
			conf += 0.05
		}
		if ps.SlowNode != "" {
			conf += 0.05
		}
		recs = []string{
			"проверить состояние узла и диска",
			"сравнить длительности одинаковых задач на разных узлах",
			"проверить iowait, throttling и ошибки ввода-вывода",
		}
		return cause, clamp01(conf), recs
	}

	if kind == "map" {
		if ls.S >= 0.40 && ps.Groups["disk"] >= ps.Groups["net"] {
			cause = "indivisible_input"
			conf = 0.55 + 0.25*ls.K + 0.15*ps.Groups["disk"]
			recs = []string{
				"проверить размеры входных файлов и делимость",
				"проверить формат сжатия",
				"уменьшить размер блока или разбить файл",
			}
			return cause, clamp01(conf), recs
		}
	}

	maxSpill := 0.0
	var spillSum float64
	for _, t := range in.Tasks {
		if float64(t.SpillBytes) > maxSpill {
			maxSpill = float64(t.SpillBytes)
		}
		spillSum += float64(t.SpillBytes)
	}
	if maxSpill > 0 && spillSum > 0 {
		spillShare := maxSpill / spillSum
		if spillShare >= 0.35 || ps.Groups["memory"] >= 0.6 {
			cause = "memory_pressure"
			conf = 0.5 + 0.25*clamp01(spillShare) + 0.2*ps.Groups["memory"]
			recs = []string{
				"проверить spill и настройки памяти",
				"увеличить память контейнера или уменьшить размер партиции",
				"проверить давление на память и swap на узле",
			}
			return cause, clamp01(conf), recs
		}
	}

	if ps.Groups["net"] >= 0.6 && ps.Groups["cpu"] < 0.5 {
		cause = "network_limited"
		conf = 0.45 + 0.3*ps.Groups["net"] + 0.1*ls.K
		recs = []string{
			"проверить сеть между узлами",
			"проверить retransmit и насыщение канала",
			"сравнить время shuffle с объемом данных",
		}
		return cause, clamp01(conf), recs
	}

	if ls.K >= 0.25 {
		cause = "hot_key_suspected"
		conf = 0.5 + 0.3*clamp01(ls.K/0.8) + 0.15*ps.Value
		recs = []string{
			"проверить распределение ключа в reduce-фазе",
			"проверить функцию секционирования",
			"рассмотреть combiner, соль или отдельную обработку горячего ключа",
		}
		return cause, clamp01(conf), recs
	}

	if ls.Value >= 0.60 {
		cause = "partition_skew"
		conf = 0.45 + 0.3*ls.Value
		recs = []string{"проверить партиционирование и размеры разделов"}
		return cause, clamp01(conf), recs
	}
	return cause, conf, recs
}

func buildEvidence(ls logicalScore, ps physicalScore, in Input) []model.Evidence {
	ev := []model.Evidence{
		{Text: fmt.Sprintf("доля самой нагруженной задачи %.1f процента", ls.S*100), Value: round3(ls.S), Unit: "share"},
		{Text: fmt.Sprintf("отношение к медиане %.1f раза", ls.R), Value: round3(ls.R), Unit: "ratio"},
		{Text: fmt.Sprintf("коэффициент перекоса K %.3f", ls.K), Value: round3(ls.K)},
		{Text: fmt.Sprintf("логическая оценка %.3f, физическая %.3f", ls.Value, ps.Value), Value: round3(ls.Value)},
	}
	if ps.Dominant != "" {
		ev = append(ev, model.Evidence{
			Text:  fmt.Sprintf("наиболее выраженная группа ресурсов: %s, оценка %.3f", ps.Dominant, ps.Groups[ps.Dominant]),
			Value: round3(ps.Groups[ps.Dominant]),
		})
	}
	if ps.TopContainer != "" {
		if r, ok := ps.Rates[ps.TopContainer]; ok {
			ev = append(ev, model.Evidence{
				Text: fmt.Sprintf("контейнер %s: CPU %.2f ядра, сеть %.1f МБ/с, диск %.1f МБ/с",
					ps.TopContainer, r.CPU, r.Net/1e6, r.Disk/1e6),
				Value: round3(r.CPU),
			})
		}
	}
	if ps.SlowNode != "" {
		ratio := ps.NodeSlowdown[ps.SlowNode]
		ev = append(ev, model.Evidence{
			Text:  fmt.Sprintf("задачи на узле %s идут в %.1f раза дольше медианы", ps.SlowNode, ratio),
			Value: ratio,
			Unit:  "duration_ratio",
		})
	}
	if ls.ZFallback == "stddev" {
		ev = append(ev, model.Evidence{Text: "MAD равен нулю, для оценки z использовано стандартное отклонение"})
	}
	if ps.Coverage > 0 && ps.Coverage < 0.7 {
		ev = append(ev, model.Evidence{
			Text:  fmt.Sprintf("покрытие метрик окна %.0f процентов", ps.Coverage*100),
			Value: round3(ps.Coverage),
		})
	}
	return ev
}

func mappingFor(t model.Task, containerID string, containers []model.Container) (string, float64) {
	if t.ContainerID != "" {
		for _, c := range containers {
			if c.ID == t.ContainerID {
				if c.MappingConfidence > 0 {
					p := c.MappingPath
					if p == "" {
						p = "jobhistory->container"
					}
					return p, c.MappingConfidence
				}
				return "jobhistory->container", 0.95
			}
		}
		return "task_container_field", 0.85
	}
	if containerID != "" {
		return "host_only", 0.5
	}
	return "none", 0
}

func latestTime(in Input) time.Time {
	var max time.Time
	for _, t := range in.Tasks {
		if t.FinishTime.After(max) {
			max = t.FinishTime
		}
	}
	for _, s := range in.Samples {
		if s.Time.After(max) {
			max = s.Time
		}
	}
	return max
}

func nodeEvidence(ps physicalScore) bool {
	if ps.Dominant == "node" || ps.Groups["node"] >= 0.5 {
		return true
	}
	return ps.TopNode != "" && ps.NodePressure[ps.TopNode] >= 2.0
}

// durationPressure looks for a node whose own tasks are slower than similar
// tasks elsewhere. A shared host can be busy for an unrelated reason; that
// alone must not be reported as degradation of this application.
func durationPressure(in Input, ws, we time.Time) (map[string]float64, string) {
	byNode := map[string][]float64{}
	for _, t := range in.Tasks {
		start := t.StartTime
		finish := t.FinishTime
		if start.IsZero() || finish.IsZero() || !finish.After(start) {
			continue
		}
		if start.After(we) || finish.Before(ws) {
			continue
		}
		node := model.NormalizeNode(t.NodeID)
		if node == "" && t.ContainerID != "" {
			for _, c := range in.Containers {
				if c.ID == t.ContainerID {
					node = model.NormalizeNode(c.NodeID)
					break
				}
			}
		}
		if node == "" {
			continue
		}
		d := finish.Sub(start).Seconds()
		byNode[node] = append(byNode[node], d)
	}
	nodes := make([]string, 0, len(byNode))
	for node := range byNode {
		nodes = append(nodes, node)
	}
	sort.Strings(nodes)
	vals := make([]float64, 0, len(nodes))
	for _, node := range nodes {
		vals = append(vals, median(byNode[node]))
	}
	if len(nodes) < 2 {
		return nil, ""
	}
	base := median(vals)
	if base <= 0 {
		return nil, ""
	}
	out := map[string]float64{}
	slowNode := ""
	slowest := 1.0
	for i, node := range nodes {
		ratio := vals[i] / base
		out[node] = round3(ratio)
		if ratio > slowest {
			slowest = ratio
			slowNode = node
		}
	}
	if slowest < 1.35 {
		return out, ""
	}
	return out, slowNode
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

func minTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}

func maxTime(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

func round3(v float64) float64 {
	return math.Round(v*1000) / 1000
}
