package agent

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestParseIOStat(t *testing.T) {
	data := []byte("8:0 rbytes=1024 wbytes=2048 rios=2 wios=3 dbytes=0 dios=0\n" +
		"8:16 rbytes=100 wbytes=200 rios=1 wios=1 dbytes=0 dios=0\n")
	r, w := parseIOStat(data)
	if r != 1124 || w != 2248 {
		t.Fatalf("read=%d write=%d", r, w)
	}
}

func TestParseBlkio(t *testing.T) {
	data := []byte("8:0 Read 1024\n8:0 Write 2048\n8:0 Sync 0\n8:16 Read 24\n")
	r, w := parseBlkio(data)
	if r != 1048 || w != 2048 {
		t.Fatalf("read=%d write=%d", r, w)
	}
}

func TestFindContainerID(t *testing.T) {
	cases := map[string]string{
		"container_e12_1700000000000_0001_01_000002":   "container_e12_1700000000000_0001_01_000002",
		"container_1700000000000_0001_01_000002.scope": "container_1700000000000_0001_01_000002",
		"yarn-123": "",
	}
	for in, want := range cases {
		if got := findContainerID(in); got != want {
			t.Fatalf("findContainerID(%q)=%q, want %q", in, got, want)
		}
	}
}

func TestReadCgroupV2(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "cpu.stat"), "usage_usec 2500000\nthrottled_usec 1000\n")
	write(t, filepath.Join(dir, "memory.current"), "1048576\n")
	write(t, filepath.Join(dir, "memory.stat"), "anon 524288\nfile 1024\n")
	write(t, filepath.Join(dir, "io.stat"), "8:0 rbytes=4096 wbytes=8192 rios=1 wios=1\n")
	write(t, filepath.Join(dir, "pids.current"), "7\n")
	now := time.Unix(1000, 0).UTC()
	s := readCgroup(dir, "container_1", "worker-1", now)
	if s.CPUUsageNS != 2500000*1000 {
		t.Fatalf("cpu=%d", s.CPUUsageNS)
	}
	if s.MemoryWorkingSet != 1048576 || s.MemoryRSS != 524288 {
		t.Fatalf("memory=%d rss=%d", s.MemoryWorkingSet, s.MemoryRSS)
	}
	if s.BlkReadBytes != 4096 || s.BlkWriteBytes != 8192 {
		t.Fatalf("io=%d/%d", s.BlkReadBytes, s.BlkWriteBytes)
	}
	if s.Pids != 7 {
		t.Fatalf("pids=%d", s.Pids)
	}
	if s.NetRxBytes != 0 || s.NetTxBytes != 0 {
		t.Fatal("network must not be invented from node counters")
	}
}

func TestReadCgroupV1(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "cpuacct.usage"), "123456789\n")
	write(t, filepath.Join(dir, "memory.usage_in_bytes"), "2097152\n")
	write(t, filepath.Join(dir, "blkio.throttle.io_service_bytes"), "8:0 Read 100\n8:0 Write 200\n")
	s := readCgroup(dir, "container_1", "worker-1", time.Now().UTC())
	if s.CPUUsageNS != 123456789 {
		t.Fatalf("cpu=%d", s.CPUUsageNS)
	}
	if s.MemoryWorkingSet != 2097152 {
		t.Fatalf("memory=%d", s.MemoryWorkingSet)
	}
	if s.BlkReadBytes != 100 || s.BlkWriteBytes != 200 {
		t.Fatalf("io=%d/%d", s.BlkReadBytes, s.BlkWriteBytes)
	}
}

func TestBufferTrim(t *testing.T) {
	dir := t.TempDir()
	a := New(Config{BufferDir: dir, BufferMax: 80, CgroupRoot: dir})
	for i := 0; i < 5; i++ {
		if err := a.writeBuffer(batch{NodeID: "worker-1"}); err != nil {
			t.Fatal(err)
		}
		time.Sleep(2 * time.Millisecond)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) == 0 || len(entries) >= 5 {
		t.Fatalf("buffer has %d files, trim did not run", len(entries))
	}
	var total int64
	for _, e := range entries {
		info, _ := e.Info()
		total += info.Size()
	}
	if total > a.cfg.BufferMax {
		t.Fatalf("buffer not trimmed: %d bytes in %d files", total, len(entries))
	}
}

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}
