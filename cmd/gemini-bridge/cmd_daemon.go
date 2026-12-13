package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"gemini-net-bridge/internal/client"
	"gemini-net-bridge/internal/config"
	"gemini-net-bridge/internal/daemon"
)

func runDaemon(args []string) int {
	fs := flag.NewFlagSet("daemon", flag.ExitOnError)
	cfgPath := fs.String("config", "", "Path to JSON config file")
	queueDir := fs.String("queue", "", "Override primary IPC queue directory")
	workers := fs.Int("workers", 0, "Override concurrent worker count")
	_ = fs.Parse(args)

	cfg, err := config.Load(*cfgPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "load config: %v\n", err)
		return 1
	}
	if *queueDir != "" {
		cfg.QueueDir = *queueDir
	}
	if *workers > 0 {
		cfg.Workers = *workers
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	if err := daemon.New(cfg, nil).Run(ctx); err != nil {
		fmt.Fprintf(os.Stderr, "daemon error: %v\n", err)
		return 1
	}
	return 0
}

func runStatus(args []string) int {
	fs := flag.NewFlagSet("status", flag.ExitOnError)
	queueDir := fs.String("queue", defaultQueueDir(), "IPC queue directory")
	asJSON := fs.Bool("json", false, "Print raw JSON")
	_ = fs.Parse(args)

	hb, alive, err := client.New(*queueDir).ReadHeartbeat()
	if err != nil {
		if *asJSON {
			fmt.Printf(`{"alive":false,"queue_dir":%q,"error":%q}`+"\n", *queueDir, err.Error())
		} else {
			fmt.Fprintf(os.Stderr, "OFFLINE: %s (%v)\n", *queueDir, err)
		}
		return 1
	}

	if *asJSON {
		b, _ := json.MarshalIndent(map[string]any{"alive": alive, "heartbeat": hb}, "", "  ")
		fmt.Println(string(b))
	} else {
		state := "ONLINE"
		if !alive {
			state = "STALE"
		}
		fmt.Printf("%s | version=%s pid=%d workers=%d jobs=%d queue=%s\n",
			state, hb.Version, hb.PID, hb.Workers, hb.JobsHandled, hb.QueueDir)
		if len(hb.ExtraQueues) > 0 {
			fmt.Printf("extra_queues=%s\n", strings.Join(hb.ExtraQueues, ", "))
		}
		fmt.Printf("actions=%s\n", strings.Join(hb.Actions, ", "))
	}

	if !alive {
		return 1
	}
	return 0
}
