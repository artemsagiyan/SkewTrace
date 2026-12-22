package agent

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"skewtrace/internal/model"
)

type Config struct {
	ServerURL  string
	NodeID     string
	Token      string
	Interval   time.Duration
	CgroupRoot string
	BufferDir  string
	BufferMax  int64
}

type Agent struct {
	cfg    Config
	client *http.Client
}

type batch struct {
	NodeID  string         `json:"node_id"`
	Samples []model.Sample `json:"samples"`
}

func New(cfg Config) *Agent {
	if cfg.Interval <= 0 {
		cfg.Interval = 5 * time.Second
	}
	if cfg.CgroupRoot == "" {
		cfg.CgroupRoot = "/sys/fs/cgroup"
	}
	if cfg.BufferDir == "" {
		cfg.BufferDir = "/var/lib/skewtrace/buffer"
	}
	if cfg.BufferMax <= 0 {
		cfg.BufferMax = 256 << 20
	}
	return &Agent{
		cfg: cfg,
		client: &http.Client{
			Timeout: 4 * time.Second,
		},
	}
}

func (a *Agent) Run(ctx context.Context) error {
	if a.cfg.ServerURL == "" {
		return fmt.Errorf("server URL is required")
	}
	if a.cfg.NodeID == "" {
		return fmt.Errorf("node id is required")
	}
	ticker := time.NewTicker(a.cfg.Interval)
	defer ticker.Stop()
	for {
		if err := a.flush(ctx); err != nil {
			_ = a.collectAndBuffer()
		} else {
			if err := a.collectAndBuffer(); err == nil {
				_ = a.flush(ctx)
			}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

func (a *Agent) collectAndBuffer() error {
	samples, err := a.collect()
	if err != nil {
		return err
	}
	return a.writeBuffer(batch{NodeID: a.cfg.NodeID, Samples: samples})
}

func (a *Agent) collect() ([]model.Sample, error) {
	now := time.Now().UTC()
	samples := []model.Sample{}
	containers, err := discoverCgroups(a.cfg.CgroupRoot)
	if err != nil {
		return nil, err
	}
	for _, c := range containers {
		s := readCgroup(c.path, c.id, a.cfg.NodeID, now)
		if s.ContainerID != "" {
			samples = append(samples, s)
		}
	}
	if node, err := readNodeSample(a.cfg.NodeID, now); err == nil {
		samples = append(samples, node)
	}
	return samples, nil
}

// PrintSample writes one batch as JSON. It is used for diagnostics on a node
// where the server is not reachable yet, and it does not touch the buffer.
func (a *Agent) PrintSample(w io.Writer) error {
	samples, err := a.collect()
	if err != nil {
		return err
	}
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(batch{NodeID: a.cfg.NodeID, Samples: samples})
}

func (a *Agent) writeBuffer(b batch) error {
	if err := os.MkdirAll(a.cfg.BufferDir, 0o700); err != nil {
		return err
	}
	data, err := json.Marshal(b)
	if err != nil {
		return err
	}
	name := filepath.Join(a.cfg.BufferDir, fmt.Sprintf("%d-%s.json", time.Now().UnixNano(), a.cfg.NodeID))
	if err := os.WriteFile(name, data, 0o600); err != nil {
		return err
	}
	return a.trimBuffer()
}

func (a *Agent) trimBuffer() error {
	entries, err := os.ReadDir(a.cfg.BufferDir)
	if err != nil {
		return err
	}
	files := []os.DirEntry{}
	var total int64
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		total += info.Size()
		files = append(files, e)
	}
	if total <= a.cfg.BufferMax {
		return nil
	}
	for _, e := range files {
		info, err := e.Info()
		if err != nil {
			continue
		}
		_ = os.Remove(filepath.Join(a.cfg.BufferDir, e.Name()))
		total -= info.Size()
		if total <= a.cfg.BufferMax {
			break
		}
	}
	return nil
}

func (a *Agent) flush(ctx context.Context) error {
	entries, err := os.ReadDir(a.cfg.BufferDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		path := filepath.Join(a.cfg.BufferDir, e.Name())
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(a.cfg.ServerURL, "/")+"/api/v1/ingest/agent", bytes.NewReader(data))
		if err != nil {
			return err
		}
		req.Header.Set("Content-Type", "application/json")
		if a.cfg.Token != "" {
			req.Header.Set("Authorization", "Bearer "+a.cfg.Token)
		}
		resp, err := a.client.Do(req)
		if err != nil {
			return err
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500 {
			return fmt.Errorf("server returned %s", resp.Status)
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return fmt.Errorf("ingest rejected: %s", resp.Status)
		}
		_ = os.Remove(path)
	}
	return nil
}

type cgroupRef struct{ id, path string }

var containerPattern = []string{"container_", "container-e"}

func discoverCgroups(root string) ([]cgroupRef, error) {
	out := []cgroupRef{}
	seen := map[string]bool{}
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			if path == root {
				return err
			}
			return nil
		}
		if !d.IsDir() {
			return nil
		}
		id := findContainerID(d.Name())
		if id == "" || seen[id] {
			return nil
		}
		seen[id] = true
		out = append(out, cgroupRef{id: id, path: path})
		return nil
	})
	return out, err
}

func findContainerID(name string) string {
	for _, p := range containerPattern {
		if i := strings.Index(name, p); i >= 0 {
			s := name[i:]
			s = strings.TrimSuffix(s, ".scope")
			if j := strings.IndexAny(s, "/:"); j >= 0 {
				s = s[:j]
			}
			return s
		}
	}
	return ""
}

func readCgroup(path, id, node string, now time.Time) model.Sample {
	s := model.Sample{Time: now, ContainerID: id, NodeID: node, Source: "cgroup"}
	if data, err := os.ReadFile(filepath.Join(path, "cpu.stat")); err == nil {
		for _, line := range strings.Split(string(data), "\n") {
			f := strings.Fields(line)
			if len(f) != 2 {
				continue
			}
			v, err := strconv.ParseUint(f[1], 10, 64)
			if err != nil {
				continue
			}
			switch f[0] {
			case "usage_usec":
				s.CPUUsageNS = v * 1000
			case "throttled_usec":
				s.CPUThrottledNS = v * 1000
			}
		}
	} else if data, err := os.ReadFile(filepath.Join(path, "cpuacct.usage")); err == nil {
		s.CPUUsageNS, _ = strconv.ParseUint(strings.TrimSpace(string(data)), 10, 64)
	}
	if data, err := os.ReadFile(filepath.Join(path, "memory.current")); err == nil {
		s.MemoryWorkingSet, _ = strconv.ParseUint(strings.TrimSpace(string(data)), 10, 64)
	} else if data, err := os.ReadFile(filepath.Join(path, "memory.usage_in_bytes")); err == nil {
		s.MemoryWorkingSet, _ = strconv.ParseUint(strings.TrimSpace(string(data)), 10, 64)
	}
	if data, err := os.ReadFile(filepath.Join(path, "memory.stat")); err == nil {
		for _, line := range strings.Split(string(data), "\n") {
			f := strings.Fields(line)
			if len(f) == 2 && f[0] == "anon" {
				s.MemoryRSS, _ = strconv.ParseUint(f[1], 10, 64)
				break
			}
		}
	}
	if data, err := os.ReadFile(filepath.Join(path, "io.stat")); err == nil {
		s.BlkReadBytes, s.BlkWriteBytes = parseIOStat(data)
	} else if data, err := os.ReadFile(filepath.Join(path, "blkio.throttle.io_service_bytes")); err == nil {
		s.BlkReadBytes, s.BlkWriteBytes = parseBlkio(data)
	}
	if data, err := os.ReadFile(filepath.Join(path, "pids.current")); err == nil {
		n, _ := strconv.Atoi(strings.TrimSpace(string(data)))
		s.Pids = n
	}
	// Network is deliberately left zero unless a cgroup-aware eBPF collector
	// is installed. A node-level value must not masquerade as container traffic.
	return s
}

func parseIOStat(data []byte) (read, write uint64) {
	sc := bufio.NewScanner(bytes.NewReader(data))
	for sc.Scan() {
		for _, field := range strings.Fields(sc.Text())[1:] {
			kv := strings.SplitN(field, "=", 2)
			if len(kv) != 2 {
				continue
			}
			v, err := strconv.ParseUint(kv[1], 10, 64)
			if err != nil {
				continue
			}
			switch kv[0] {
			case "rbytes":
				read += v
			case "wbytes":
				write += v
			}
		}
	}
	return
}

func parseBlkio(data []byte) (read, write uint64) {
	sc := bufio.NewScanner(bytes.NewReader(data))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) < 3 {
			continue
		}
		v, err := strconv.ParseUint(f[2], 10, 64)
		if err != nil {
			continue
		}
		switch strings.ToLower(f[1]) {
		case "read":
			read += v
		case "write":
			write += v
		}
	}
	return
}

func readNodeSample(node string, now time.Time) (model.Sample, error) {
	s := model.Sample{Time: now, NodeID: node, Source: "proc"}
	if b, err := os.ReadFile("/proc/loadavg"); err == nil {
		f := strings.Fields(string(b))
		if len(f) > 0 {
			s.Load1, _ = strconv.ParseFloat(f[0], 64)
		}
	}
	if s.Load1 == 0 {
		return s, fmt.Errorf("node load unavailable")
	}
	return s, nil
}

// RunOnce is used by tests and diagnostics.
func (a *Agent) RunOnce(ctx context.Context) error {
	if err := a.collectAndBuffer(); err != nil {
		return err
	}
	return a.flush(ctx)
}
