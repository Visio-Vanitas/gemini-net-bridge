package daemon

import (
	"context"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"gemini-net-bridge/internal/config"
	"gemini-net-bridge/internal/handlers"
	"gemini-net-bridge/internal/protocol"
)

type queueLayout struct {
	root       string
	inbox      string
	processing string
	outbox     string
	processed  string
	cache      string
}

type job struct {
	q        queueLayout
	fileName string
	id       string
	procPath string
}

type Daemon struct {
	cfg         *config.Config
	router      *handlers.Router
	queues      []queueLayout
	startedAt   float64
	jobsHandled atomic.Int64
	log         *log.Logger
}

func New(cfg *config.Config, logger *log.Logger) *Daemon {
	if logger == nil {
		logger = log.New(os.Stdout, "[gemini-bridge] ", log.LstdFlags)
	}

	seen := map[string]bool{cfg.QueueDir: true}
	queues := []queueLayout{newQueueLayout(cfg.QueueDir)}
	for _, extra := range cfg.ExtraQueues {
		if extra != "" && !seen[extra] {
			seen[extra] = true
			queues = append(queues, newQueueLayout(extra))
		}
	}

	return &Daemon{
		cfg:       cfg,
		router:    handlers.NewRouter(cfg),
		queues:    queues,
		startedAt: protocol.UnixNow(),
		log:       logger,
	}
}

func newQueueLayout(root string) queueLayout {
	return queueLayout{
		root:       root,
		inbox:      filepath.Join(root, "inbox"),
		processing: filepath.Join(root, "processing"),
		outbox:     filepath.Join(root, "outbox"),
		processed:  filepath.Join(root, "processed"),
		cache:      filepath.Join(root, "cache"),
	}
}

func (q queueLayout) initDirs() error {
	for _, d := range []string{q.root, q.inbox, q.processing, q.outbox, q.processed, q.cache} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return fmt.Errorf("mkdir %s: %w", d, err)
		}
	}
	return nil
}

func (d *Daemon) Run(ctx context.Context) error {
	for _, q := range d.queues {
		if err := q.initDirs(); err != nil {
			return err
		}
	}
	d.writeHeartbeat()

	jobs := make(chan job, d.cfg.Workers*4)
	var wg sync.WaitGroup
	for i := 0; i < d.cfg.Workers; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for item := range jobs {
				d.handleJob(ctx, id, item)
			}
		}(i + 1)
	}

	poll := time.NewTicker(time.Duration(d.cfg.PollIntervalMs) * time.Millisecond)
	defer poll.Stop()

	hb := time.NewTicker(2 * time.Second)
	defer hb.Stop()

	d.log.Printf("listening on %s (version=%s pid=%d workers=%d)",
		d.cfg.QueueDir, protocol.Version, os.Getpid(), d.cfg.Workers)

	for {
		select {
		case <-ctx.Done():
			close(jobs)
			wg.Wait()
			d.log.Printf("shutdown complete (jobs=%d)", d.jobsHandled.Load())
			return nil
		case <-hb.C:
			d.writeHeartbeat()
		case <-poll.C:
			for _, q := range d.queues {
				d.scanQueue(ctx, q, jobs)
			}
		}
	}
}

func (d *Daemon) scanQueue(ctx context.Context, q queueLayout, jobs chan<- job) {
	entries, err := os.ReadDir(q.inbox)
	if err != nil {
		return
	}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		if strings.HasPrefix(name, ".") || !strings.HasSuffix(name, ".json") {
			continue
		}
		src := filepath.Join(q.inbox, name)
		dst := filepath.Join(q.processing, name)
		if err := os.Rename(src, dst); err != nil {
			continue
		}
		select {
		case jobs <- job{
			q:        q,
			fileName: name,
			id:       strings.TrimSuffix(name, ".json"),
			procPath: dst,
		}:
		case <-ctx.Done():
			return
		}
	}
}

func (d *Daemon) handleJob(ctx context.Context, workerID int, item job) {
	var req protocol.Request
	if err := protocol.ReadJSON(item.procPath, &req); err != nil {
		d.finishJob(item, &protocol.Response{
			ID:        item.id,
			Job:       item.id,
			Action:    "invalid",
			Status:    "error",
			ExitCode:  2,
			Stderr:    "invalid request JSON: " + err.Error(),
			Timestamp: protocol.UnixNow(),
		})
		return
	}
	if req.ID == "" {
		req.ID = item.id
	}

	resp := d.router.Execute(ctx, &req)
	resp.Job = item.id
	d.finishJob(item, resp)
	d.jobsHandled.Add(1)

	d.log.Printf("[w%d] %s id=%s status=%s code=%d (%.2fs)",
		workerID, resp.Action, item.id, resp.Status, resp.ExitCode, resp.ElapsedSec)
}

func (d *Daemon) finishJob(item job, resp *protocol.Response) {
	outPath := filepath.Join(item.q.outbox, item.id+".result.json")
	if err := protocol.WriteJSONAtomic(outPath, resp); err != nil {
		d.log.Printf("write outbox %s: %v", outPath, err)
	}
	archPath := filepath.Join(item.q.processed, item.fileName)
	if err := os.Rename(item.procPath, archPath); err != nil {
		_ = os.Remove(item.procPath)
	}
}

func (d *Daemon) writeHeartbeat() {
	exe, _ := os.Executable()
	hb := protocol.Heartbeat{
		Version:     protocol.Version,
		PID:         os.Getpid(),
		StartedAt:   d.startedAt,
		UpdatedAt:   protocol.UnixNow(),
		QueueDir:    d.cfg.QueueDir,
		ExtraQueues: d.cfg.ExtraQueues,
		Workers:     d.cfg.Workers,
		Actions:     d.router.SupportedActions(),
		ConfigPath:  d.cfg.LoadedFrom,
		BinaryPath:  exe,
		JobsHandled: d.jobsHandled.Load(),
	}
	_ = protocol.WriteJSONAtomic(filepath.Join(d.cfg.QueueDir, "heartbeat.json"), hb)
}
