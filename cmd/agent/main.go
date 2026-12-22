package main

import (
	"context"
	"flag"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	"skewtrace/internal/agent"
	"skewtrace/internal/config"
)

var version = "0.9.0"

func main() {
	server := flag.String("server", "", "адрес SkewTrace, переопределяет SKEWTRACE_SERVER")
	node := flag.String("node", "", "идентификатор узла, по умолчанию имя хоста")
	once := flag.Bool("once", false, "собрать и отправить один батч")
	show := flag.Bool("print", false, "только собрать и напечатать JSON, без отправки")
	flag.Parse()

	log.SetFlags(log.LstdFlags | log.LUTC)
	cfg := config.Default()
	serverURL := *server
	if serverURL == "" {
		serverURL = os.Getenv("SKEWTRACE_SERVER")
	}
	nodeID := *node
	if nodeID == "" {
		nodeID = os.Getenv("SKEWTRACE_NODE")
	}
	if nodeID == "" {
		nodeID, _ = os.Hostname()
	}
	token := os.Getenv("SKEWTRACE_INGEST_TOKEN")
	if path := os.Getenv("SKEWTRACE_INGEST_TOKEN_FILE"); path != "" {
		if b, err := os.ReadFile(path); err == nil {
			token = string(b)
		}
	}
	a := agent.New(agent.Config{
		ServerURL:  serverURL,
		NodeID:     nodeID,
		Token:      token,
		Interval:   cfg.AgentInterval,
		CgroupRoot: cfg.CgroupRoot,
		BufferDir:  cfg.AgentBufferDir,
		BufferMax:  int64(config.IntEnv("SKEWTRACE_AGENT_BUFFER_MB", 256)) << 20,
	})
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	if *show {
		if err := a.PrintSample(os.Stdout); err != nil {
			log.Fatal(err)
		}
		return
	}
	if *once {
		ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		if err := a.RunOnce(ctx); err != nil {
			log.Fatal(err)
		}
		return
	}
	log.Printf("SkewTrace agent %s, узел %s, интервал %s", version, nodeID, cfg.AgentInterval)
	if err := a.Run(ctx); err != nil && ctx.Err() == nil {
		log.Fatal(err)
	}
}
