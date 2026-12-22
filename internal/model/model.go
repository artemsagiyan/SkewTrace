package model

import (
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"sort"
	"strings"
	"time"
)

// App describes one YARN application and its logical phases.
type App struct {
	ID         string    `json:"id"`
	Name       string    `json:"name"`
	User       string    `json:"user"`
	Queue      string    `json:"queue"`
	State      string    `json:"state"`
	StartTime  time.Time `json:"start_time"`
	FinishTime time.Time `json:"finish_time,omitempty"`
	AttemptID  string    `json:"attempt_id,omitempty"`
	Nodes      []string  `json:"nodes,omitempty"`
}

// Container is a YARN container. Mapping fields record how the container was
// tied to a task, so a weak match is never presented as an exact one.
type Container struct {
	ID                string    `json:"id"`
	AppID             string    `json:"app_id"`
	NodeID            string    `json:"node_id"`
	Host              string    `json:"host,omitempty"`
	StartTime         time.Time `json:"start_time"`
	FinishTime        time.Time `json:"finish_time,omitempty"`
	Vcores            int       `json:"vcores,omitempty"`
	MemoryMB          int       `json:"memory_mb,omitempty"`
	TaskAttemptID     string    `json:"task_attempt_id,omitempty"`
	CgroupPath        string    `json:"cgroup_path,omitempty"`
	MappingPath       string    `json:"mapping_path,omitempty"`
	MappingConfidence float64   `json:"mapping_confidence,omitempty"`
}

// Task is a logical unit of work: a MapReduce task or a Spark task.
type Task struct {
	ID                string    `json:"id"`
	AppID             string    `json:"app_id"`
	PhaseID           string    `json:"phase_id"`
	StageID           string    `json:"stage_id,omitempty"`
	Kind              string    `json:"kind"` // map, reduce, shuffle, spark, other
	AttemptID         string    `json:"attempt_id,omitempty"`
	InputBytes        int64     `json:"input_bytes,omitempty"`
	OutputBytes       int64     `json:"output_bytes,omitempty"`
	ShuffleReadBytes  int64     `json:"shuffle_read_bytes,omitempty"`
	ShuffleWriteBytes int64     `json:"shuffle_write_bytes,omitempty"`
	InputRecords      int64     `json:"input_records,omitempty"`
	OutputRecords     int64     `json:"output_records,omitempty"`
	SpillBytes        int64     `json:"spill_bytes,omitempty"`
	DurationMS        int64     `json:"duration_ms,omitempty"`
	StartTime         time.Time `json:"start_time"`
	FinishTime        time.Time `json:"finish_time,omitempty"`
	ContainerID       string    `json:"container_id,omitempty"`
	NodeID            string    `json:"node_id,omitempty"`
	Status            string    `json:"status,omitempty"`
	AttemptCount      int       `json:"attempt_count,omitempty"`
	Speculative       bool      `json:"speculative,omitempty"`
}

// Phase is a logical stage with a stable time interval.
type Phase struct {
	ID         string    `json:"id"`
	AppID      string    `json:"app_id"`
	Name       string    `json:"name"`
	Kind       string    `json:"kind"` // map, shuffle, reduce, stage, other
	StartTime  time.Time `json:"start_time"`
	FinishTime time.Time `json:"finish_time,omitempty"`
	TaskIDs    []string  `json:"task_ids,omitempty"`
	Complete   bool      `json:"complete"`
}

// Sample is one observation of a container or node. Counter fields are
// cumulative; scoring code turns them into rates.
type Sample struct {
	Time             time.Time `json:"time"`
	ContainerID      string    `json:"container_id,omitempty"`
	NodeID           string    `json:"node_id"`
	CPUUsageNS       uint64    `json:"cpu_usage_ns,omitempty"`
	CPUThrottledNS   uint64    `json:"cpu_throttled_ns,omitempty"`
	MemoryWorkingSet uint64    `json:"memory_working_set,omitempty"`
	MemoryRSS        uint64    `json:"memory_rss,omitempty"`
	NetRxBytes       uint64    `json:"net_rx_bytes,omitempty"`
	NetTxBytes       uint64    `json:"net_tx_bytes,omitempty"`
	BlkReadBytes     uint64    `json:"blk_read_bytes,omitempty"`
	BlkWriteBytes    uint64    `json:"blk_write_bytes,omitempty"`
	IOWaitNS         uint64    `json:"io_wait_ns,omitempty"`
	Pids             int       `json:"pids,omitempty"`
	Load1            float64   `json:"load1,omitempty"`
	Source           string    `json:"source,omitempty"`
}

// Evidence is a single checked statement behind a finding.
type Evidence struct {
	Text  string  `json:"text"`
	Value float64 `json:"value,omitempty"`
	Unit  string  `json:"unit,omitempty"`
}

// Finding is the user-facing result of correlation.
type Finding struct {
	ID                 string     `json:"id"`
	AppID              string     `json:"app_id"`
	PhaseID            string     `json:"phase_id"`
	WindowStart        time.Time  `json:"window_start"`
	WindowEnd          time.Time  `json:"window_end"`
	Type               string     `json:"type"`
	Cause              string     `json:"cause"`
	CauseConfidence    float64    `json:"cause_confidence"`
	Level              string     `json:"level"`
	LogicalScore       float64    `json:"logical_score"`
	PhysicalScore      float64    `json:"physical_score"`
	CombinedScore      float64    `json:"combined_score"`
	SkewCoefficient    float64    `json:"skew_coefficient"`
	SuspectTaskID      string     `json:"suspect_task_id,omitempty"`
	SuspectContainerID string     `json:"suspect_container_id,omitempty"`
	SuspectNodeID      string     `json:"suspect_node_id,omitempty"`
	MappingPath        string     `json:"mapping_path,omitempty"`
	MappingConfidence  float64    `json:"mapping_confidence,omitempty"`
	Evidence           []Evidence `json:"evidence,omitempty"`
	Recommendation     []string   `json:"recommendation,omitempty"`
	Quality            Quality    `json:"quality"`
	Status             string     `json:"status"`
	CreatedAt          time.Time  `json:"created_at"`
}

type Quality struct {
	ClockSkewMS       int      `json:"clock_skew_ms,omitempty"`
	MissingGroups     []string `json:"missing_metric_groups,omitempty"`
	ReportedTaskRatio float64  `json:"reported_tasks_ratio,omitempty"`
	SampleCoverage    float64  `json:"sample_coverage,omitempty"`
}

// FindingID returns a stable identifier for a phase and a window.
func FindingID(appID, phaseID string, start time.Time) string {
	h := sha1.Sum([]byte(appID + "|" + phaseID + "|" + start.UTC().Format(time.RFC3339)))
	return "fnd_" + hex.EncodeToString(h[:])[:16]
}

// Level maps a combined score to the agreed label.
func Level(c float64) string {
	switch {
	case c >= 0.82:
		return "high"
	case c >= 0.75:
		return "medium"
	case c >= 0.62:
		return "low"
	default:
		return "info"
	}
}

// SortTasks returns tasks in deterministic order.
func SortTasks(tasks []Task) {
	sort.Slice(tasks, func(i, j int) bool { return tasks[i].ID < tasks[j].ID })
}

// NormalizeNode strips the port from a host:port pair.
func NormalizeNode(s string) string {
	if i := strings.LastIndex(s, ":"); i > 0 && !strings.Contains(s[i+1:], "]") {
		port := s[i+1:]
		if port != "" {
			allDigits := true
			for _, r := range port {
				if r < '0' || r > '9' {
					allDigits = false
					break
				}
			}
			if allDigits {
				return s[:i]
			}
		}
	}
	return s
}

// PhaseMetric picks the logical metric that describes work in a phase.
func PhaseMetric(t Task, phaseKind string) (int64, string) {
	switch phaseKind {
	case "map":
		if t.InputBytes > 0 {
			return t.InputBytes, "input_bytes"
		}
		return t.InputRecords, "input_records"
	case "shuffle":
		if t.ShuffleWriteBytes > 0 {
			return t.ShuffleWriteBytes, "shuffle_write_bytes"
		}
		return t.ShuffleReadBytes, "shuffle_read_bytes"
	case "reduce":
		if t.ShuffleReadBytes > 0 {
			return t.ShuffleReadBytes, "shuffle_read_bytes"
		}
		return t.OutputBytes, "output_bytes"
	default:
		if t.ShuffleReadBytes > 0 {
			return t.ShuffleReadBytes, "shuffle_read_bytes"
		}
		if t.InputBytes > 0 {
			return t.InputBytes, "input_bytes"
		}
		return t.DurationMS, "duration_ms"
	}
}

// Validate applies the cheap consistency checks used before storing data.
func (a App) Validate() error {
	if strings.TrimSpace(a.ID) == "" {
		return fmt.Errorf("app id is empty")
	}
	return nil
}
