package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"skewtrace/internal/correlate"
)

type Config struct {
	Listen           string
	DataFile         string
	AdminToken       string
	IngestToken      string
	YARNRM           string
	YARNHistory      string
	YARNTimeline     string
	SparkHistory     string
	PollInterval     time.Duration
	AgentInterval    time.Duration
	AgentBufferDir   string
	CgroupRoot       string
	Correlation      correlate.Config
	AnalysisInterval time.Duration
}

func Default() Config {
	return Config{
		Listen:           env("SKEWTRACE_LISTEN", ":8080"),
		DataFile:         env("SKEWTRACE_DATA", "data/skewtrace.json"),
		AdminToken:       os.Getenv("SKEWTRACE_ADMIN_TOKEN"),
		IngestToken:      os.Getenv("SKEWTRACE_INGEST_TOKEN"),
		YARNRM:           strings.TrimRight(os.Getenv("SKEWTRACE_YARN_RM"), "/"),
		YARNHistory:      strings.TrimRight(os.Getenv("SKEWTRACE_YARN_HISTORY"), "/"),
		YARNTimeline:     strings.TrimRight(os.Getenv("SKEWTRACE_YARN_TIMELINE"), "/"),
		SparkHistory:     strings.TrimRight(os.Getenv("SKEWTRACE_SPARK_HISTORY"), "/"),
		PollInterval:     durationEnv("SKEWTRACE_POLL_INTERVAL", 5*time.Second),
		AgentInterval:    durationEnv("SKEWTRACE_AGENT_INTERVAL", 5*time.Second),
		AgentBufferDir:   env("SKEWTRACE_AGENT_BUFFER", "/var/lib/skewtrace/buffer"),
		CgroupRoot:       env("SKEWTRACE_CGROUP_ROOT", "/sys/fs/cgroup"),
		Correlation:      correlate.DefaultConfig(),
		AnalysisInterval: durationEnv("SKEWTRACE_ANALYSIS_INTERVAL", 5*time.Second),
	}
}

func (c Config) Validate() error {
	if c.Listen == "" {
		return fmt.Errorf("listen address is empty")
	}
	if c.PollInterval <= 0 || c.AgentInterval <= 0 || c.AnalysisInterval <= 0 {
		return fmt.Errorf("poll, agent and analysis intervals must be positive")
	}
	return c.Correlation.Validate()
}

func env(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func durationEnv(key string, fallback time.Duration) time.Duration {
	v := os.Getenv(key)
	if v == "" {
		return fallback
	}
	d, err := time.ParseDuration(v)
	if err != nil {
		return fallback
	}
	return d
}

func IntEnv(key string, fallback int) int {
	v := os.Getenv(key)
	if v == "" {
		return fallback
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return fallback
	}
	return n
}
