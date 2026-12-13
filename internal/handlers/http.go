package handlers

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"gemini-net-bridge/internal/protocol"
)

const maxHTTPBodyBytes = 8 << 20 // 8 MiB

type cachedHTTP struct {
	CachedAt   float64 `json:"cached_at"`
	StatusCode int     `json:"status_code"`
	Body       string  `json:"body"`
	FinalURL   string  `json:"final_url"`
}

func (r *Router) handleHTTPRequest(ctx context.Context, req *protocol.Request) *protocol.Response {
	rawURL := strings.TrimSpace(req.String("url", ""))
	if rawURL == "" {
		return failed(req.Action, "missing required param: url")
	}
	host, err := r.cfg.ValidateHTTPHost(rawURL)
	if err != nil {
		return denied(req.Action, err.Error())
	}

	method := strings.ToUpper(strings.TrimSpace(req.String("method", "GET")))
	switch method {
	case "GET", "HEAD", "POST", "PUT", "PATCH", "DELETE":
	default:
		return denied(req.Action, "unsupported HTTP method: "+method)
	}

	var outFile string
	if rawOut := strings.TrimSpace(req.String("out_file", "")); rawOut != "" {
		clean, err := r.cfg.ValidateLocalPath(rawOut)
		if err != nil {
			return denied(req.Action, err.Error())
		}
		outFile = clean
	}

	ttlSec := req.Int("ttl_sec", r.cfg.DefaultCacheTTLSec)
	useCache := method == "GET" && outFile == "" && !req.Bool("no_cache", false) && ttlSec > 0
	cachePath := r.cacheFile(method, rawURL)

	if useCache {
		if hit, ok := loadHTTPCache(cachePath, ttlSec); ok {
			return &protocol.Response{
				Action:   req.Action,
				Status:   "completed",
				ExitCode: 0,
				Stdout:   hit.Body,
				Cached:   true,
				Data: map[string]any{
					"http_status": hit.StatusCode,
					"host":        host,
					"final_url":   hit.FinalURL,
				},
			}
		}
	}

	var body io.Reader
	if s := req.String("body", ""); s != "" {
		body = bytes.NewBufferString(s)
	}

	httpReq, err := http.NewRequestWithContext(ctx, method, rawURL, body)
	if err != nil {
		return failed(req.Action, err.Error())
	}
	httpReq.Header.Set("User-Agent", "gemini-bridge/"+protocol.Version)
	for k, v := range req.StringMap("headers") {
		httpReq.Header.Set(k, v)
	}

	hc := &http.Client{
		CheckRedirect: func(next *http.Request, via []*http.Request) error {
			if len(via) >= 10 {
				return fmt.Errorf("too many redirects")
			}
			if _, err := r.cfg.ValidateHTTPHost(next.URL.String()); err != nil {
				return fmt.Errorf("redirect blocked: %w", err)
			}
			return nil
		},
	}

	resp, err := hc.Do(httpReq)
	if err != nil {
		if ctx.Err() != nil {
			return &protocol.Response{Action: req.Action, Status: "timeout", ExitCode: 124, Stderr: err.Error()}
		}
		return failed(req.Action, err.Error())
	}
	defer resp.Body.Close()

	payload, err := io.ReadAll(io.LimitReader(resp.Body, maxHTTPBodyBytes))
	if err != nil {
		return failed(req.Action, "read response body: "+err.Error())
	}

	finalURL := resp.Request.URL.String()
	meta := map[string]any{
		"http_status":  resp.StatusCode,
		"host":         host,
		"final_url":    finalURL,
		"bytes":        len(payload),
		"content_type": resp.Header.Get("Content-Type"),
	}

	status, code := "completed", 0
	if resp.StatusCode >= 400 {
		status, code = "error", 1
	}

	if outFile != "" {
		if err := os.MkdirAll(filepath.Dir(outFile), 0o755); err != nil {
			return failed(req.Action, err.Error())
		}
		if err := os.WriteFile(outFile, payload, 0o644); err != nil {
			return failed(req.Action, err.Error())
		}
		meta["out_file"] = outFile
		return &protocol.Response{
			Action:   req.Action,
			Status:   status,
			ExitCode: code,
			Stdout:   fmt.Sprintf("wrote %d bytes to %s (HTTP %d)", len(payload), outFile, resp.StatusCode),
			Data:     meta,
		}
	}

	text := string(payload)
	if useCache && resp.StatusCode >= 200 && resp.StatusCode < 300 {
		_ = protocol.WriteJSONAtomic(cachePath, cachedHTTP{
			CachedAt:   protocol.UnixNow(),
			StatusCode: resp.StatusCode,
			Body:       text,
			FinalURL:   finalURL,
		})
	}

	return &protocol.Response{
		Action:   req.Action,
		Status:   status,
		ExitCode: code,
		Stdout:   text,
		Data:     meta,
	}
}

func (r *Router) cacheFile(method, rawURL string) string {
	sum := sha256.Sum256([]byte(method + " " + rawURL))
	return filepath.Join(r.cfg.QueueDir, "cache", hex.EncodeToString(sum[:])+".json")
}

func loadHTTPCache(path string, ttlSec int) (*cachedHTTP, bool) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, false
	}
	var entry cachedHTTP
	if err := json.Unmarshal(raw, &entry); err != nil {
		return nil, false
	}
	age := protocol.UnixNow() - entry.CachedAt
	if age < 0 || age > float64(ttlSec) {
		return nil, false
	}
	return &entry, true
}
