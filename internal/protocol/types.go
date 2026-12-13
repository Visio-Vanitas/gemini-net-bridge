package protocol

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"strings"
	"time"
)

const (
	Version         = "0.1.0"
	DefaultQueueDir = "/tmp/gemini_bridge"
	MaxOutputBytes  = 64 * 1024
)

// Request describes an IPC job written to <queue>/inbox/<id>.json.
type Request struct {
	ID         string         `json:"id,omitempty"`
	Action     string         `json:"action"`
	TimeoutSec int            `json:"timeout_sec,omitempty"`
	CreatedAt  float64        `json:"created_at,omitempty"`
	Params     map[string]any `json:"params,omitempty"`
}

// Response is written atomically to <queue>/outbox/<id>.result.json.
type Response struct {
	ID         string         `json:"id,omitempty"`
	Job        string         `json:"job,omitempty"`
	Action     string         `json:"action"`
	Status     string         `json:"status"` // completed | error | timeout | denied
	ExitCode   int            `json:"exit_code"`
	Stdout     string         `json:"stdout"`
	Stderr     string         `json:"stderr"`
	Data       map[string]any `json:"data,omitempty"`
	Cached     bool           `json:"cached,omitempty"`
	ElapsedSec float64        `json:"elapsed_sec"`
	Timestamp  float64        `json:"timestamp"`
}

// Heartbeat is updated periodically in <queue>/heartbeat.json so sandboxed
// clients can check daemon liveness without process-table access.
type Heartbeat struct {
	Version     string   `json:"version"`
	PID         int      `json:"pid"`
	StartedAt   float64  `json:"started_at"`
	UpdatedAt   float64  `json:"updated_at"`
	QueueDir    string   `json:"queue_dir"`
	ExtraQueues []string `json:"extra_queues,omitempty"`
	Workers     int      `json:"workers"`
	Actions     []string `json:"actions"`
	ConfigPath  string   `json:"config_path,omitempty"`
	BinaryPath  string   `json:"binary_path,omitempty"`
	JobsHandled int64    `json:"jobs_handled"`
}

func UnixNow() float64 {
	return float64(time.Now().UnixMilli()) / 1e3
}

func NewRequestID(prefix string) string {
	var b [6]byte
	_, _ = rand.Read(b[:])

	p := strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '_', r == '-':
			return r
		default:
			return '_'
		}
	}, prefix)
	if p == "" {
		p = "req"
	}
	return fmt.Sprintf("%s_%d_%s", p, time.Now().UnixMilli(), hex.EncodeToString(b[:]))
}

func (r *Request) String(key, fallback string) string {
	v, ok := r.Params[key]
	if !ok || v == nil {
		return fallback
	}
	if s, ok := v.(string); ok {
		return s
	}
	return fmt.Sprintf("%v", v)
}

func (r *Request) Bool(key string, fallback bool) bool {
	v, ok := r.Params[key]
	if !ok || v == nil {
		return fallback
	}
	if b, ok := v.(bool); ok {
		return b
	}
	return fallback
}

func (r *Request) Int(key string, fallback int) int {
	v, ok := r.Params[key]
	if !ok || v == nil {
		return fallback
	}
	switch n := v.(type) {
	case float64:
		return int(n)
	case int:
		return n
	case int64:
		return int(n)
	default:
		return fallback
	}
}

func (r *Request) StringSlice(key string) []string {
	raw, ok := r.Params[key]
	if !ok || raw == nil {
		return nil
	}
	switch v := raw.(type) {
	case []string:
		return v
	case []any:
		out := make([]string, 0, len(v))
		for _, item := range v {
			if item != nil {
				out = append(out, fmt.Sprintf("%v", item))
			}
		}
		return out
	default:
		return nil
	}
}

func (r *Request) StringMap(key string) map[string]string {
	raw, ok := r.Params[key]
	if !ok || raw == nil {
		return nil
	}
	switch v := raw.(type) {
	case map[string]string:
		out := make(map[string]string, len(v))
		for k, val := range v {
			out[k] = val
		}
		return out
	case map[string]any:
		out := make(map[string]string, len(v))
		for k, val := range v {
			if val != nil {
				out[k] = fmt.Sprintf("%v", val)
			}
		}
		return out
	default:
		return nil
	}
}
