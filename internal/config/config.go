package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"gemini-net-bridge/internal/protocol"
)

type Config struct {
	QueueDir           string   `json:"queue_dir"`
	ExtraQueues        []string `json:"extra_queues,omitempty"`
	Workers            int      `json:"workers"`
	PollIntervalMs     int      `json:"poll_interval_ms"`
	DefaultTimeoutSec  int      `json:"default_timeout_sec"`
	MaxTimeoutSec      int      `json:"max_timeout_sec"`
	DefaultCacheTTLSec int      `json:"default_cache_ttl_sec"`
	AllowedHTTPHosts   []string `json:"allowed_http_hosts"`
	AllowHTTPWildcard  bool     `json:"allow_http_wildcard"`
	AllowedSSHHosts    []string `json:"allowed_ssh_hosts"`
	AllowAnySSHHost    bool     `json:"allow_any_ssh_host"`
	DefaultSSHHost     string   `json:"default_ssh_host,omitempty"`
	AllowedGitHosts    []string `json:"allowed_git_hosts"`
	AllowGitWildcard   bool     `json:"allow_git_wildcard"`
	AllowedBaseDirs    []string `json:"allowed_base_dirs"`

	LegacyAllowedGitBaseDirs []string `json:"allowed_git_base_dirs,omitempty"`
	LoadedFrom               string   `json:"-"`
}

func Default() *Config {
	baseDirs := []string{"/tmp", "/private/tmp", "/Volumes"}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		baseDirs = append(baseDirs, home)
	}
	return &Config{
		QueueDir:           protocol.DefaultQueueDir,
		Workers:            6,
		PollIntervalMs:     100,
		DefaultTimeoutSec:  120,
		MaxTimeoutSec:      600,
		DefaultCacheTTLSec: 300,
		AllowedHTTPHosts: []string{
			"github.com",
			"api.github.com",
			"raw.githubusercontent.com",
			"objects.githubusercontent.com",
			"codeload.github.com",
			"arxiv.org",
			"export.arxiv.org",
			"pypi.org",
			"files.pythonhosted.org",
			"proxy.golang.org",
		},
		AllowAnySSHHost: true,
		AllowedGitHosts: []string{
			"github.com",
			"gitlab.com",
			"bitbucket.org",
			"codeberg.org",
			"gitee.com",
			"huggingface.co",
		},
		AllowedBaseDirs: baseDirs,
	}
}

func Load(explicitPath string) (*Config, error) {
	cfg := Default()

	var candidates []string
	if explicitPath != "" {
		candidates = append(candidates, explicitPath)
	}
	if envPath := os.Getenv("GEMINI_BRIDGE_CONFIG"); envPath != "" {
		candidates = append(candidates, envPath)
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		candidates = append(candidates,
			filepath.Join(home, ".config", "gemini-bridge", "config.json"),
		)
	}

	for _, p := range candidates {
		expanded := expandHome(p)
		data, err := os.ReadFile(expanded)
		if err != nil {
			if p == explicitPath {
				return nil, err
			}
			continue
		}
		if err := json.Unmarshal(data, cfg); err != nil {
			return nil, fmt.Errorf("parse %s: %w", expanded, err)
		}
		cfg.LoadedFrom = expanded
		break
	}

	cfg.normalize()
	return cfg, nil
}

func (c *Config) normalize() {
	if c.QueueDir == "" {
		c.QueueDir = protocol.DefaultQueueDir
	}
	c.QueueDir = expandHome(c.QueueDir)

	if len(c.AllowedBaseDirs) == 0 && len(c.LegacyAllowedGitBaseDirs) > 0 {
		c.AllowedBaseDirs = c.LegacyAllowedGitBaseDirs
	}
	for i, d := range c.AllowedBaseDirs {
		c.AllowedBaseDirs[i] = expandHome(d)
	}
	for i, q := range c.ExtraQueues {
		c.ExtraQueues[i] = expandHome(q)
	}

	if c.Workers < 1 {
		c.Workers = 4
	}
	if c.PollIntervalMs < 20 {
		c.PollIntervalMs = 50
	}
	if c.DefaultTimeoutSec < 5 {
		c.DefaultTimeoutSec = 120
	}
	if c.MaxTimeoutSec < c.DefaultTimeoutSec {
		c.MaxTimeoutSec = 600
	}
}

func (c *Config) EffectiveTimeout(requested int) int {
	if requested <= 0 {
		return c.DefaultTimeoutSec
	}
	if requested > c.MaxTimeoutSec {
		return c.MaxTimeoutSec
	}
	return requested
}

func (c *Config) ValidateHTTPHost(rawURL string) (string, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return "", errors.New("invalid URL")
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return "", errors.New("unsupported URL scheme (only http/https)")
	}
	host := strings.ToLower(u.Hostname())
	if host == "" {
		return "", errors.New("missing URL hostname")
	}
	if c.AllowHTTPWildcard || matchHostList(host, c.AllowedHTTPHosts) {
		return host, nil
	}
	return host, fmt.Errorf("HTTP host %q is not in allowed_http_hosts", host)
}

var reSSHHost = regexp.MustCompile(`^[A-Za-z0-9._@\-:]+$`)

func (c *Config) ValidateSSHHost(host string) error {
	h := strings.TrimSpace(host)
	if h == "" || strings.HasPrefix(h, "-") || !reSSHHost.MatchString(h) {
		return errors.New("invalid SSH target")
	}
	if c.AllowAnySSHHost && len(c.AllowedSSHHosts) == 0 {
		return nil
	}
	for _, allowed := range c.AllowedSSHHosts {
		if allowed == "*" || strings.EqualFold(strings.TrimSpace(allowed), h) {
			return nil
		}
	}
	return fmt.Errorf("SSH host %q is not in allowed_ssh_hosts", h)
}

var reSCPURL = regexp.MustCompile(`^(?:[A-Za-z0-9._\-]+@)?([A-Za-z0-9.\-]+):(.+)$`)

func (c *Config) ValidateGitURL(rawURL string) error {
	uStr := strings.TrimSpace(rawURL)
	if uStr == "" || strings.HasPrefix(uStr, "-") {
		return errors.New("invalid git URL")
	}

	var host string
	switch {
	case strings.HasPrefix(uStr, "https://"),
		strings.HasPrefix(uStr, "http://"),
		strings.HasPrefix(uStr, "ssh://"),
		strings.HasPrefix(uStr, "git://"):
		u, err := url.Parse(uStr)
		if err != nil || u.Hostname() == "" {
			return errors.New("malformed git URL")
		}
		host = strings.ToLower(u.Hostname())
	default:
		m := reSCPURL.FindStringSubmatch(uStr)
		if len(m) != 3 {
			return errors.New("unsupported git URL format")
		}
		host = strings.ToLower(m[1])
	}

	if c.AllowGitWildcard || matchHostList(host, c.AllowedGitHosts) {
		return nil
	}
	return fmt.Errorf("git host %q is not in allowed_git_hosts", host)
}

func (c *Config) ValidateLocalPath(targetPath string) (string, error) {
	p := strings.TrimSpace(targetPath)
	if p == "" {
		return "", errors.New("empty local path")
	}
	abs, err := filepath.Abs(expandHome(p))
	if err != nil {
		return "", err
	}
	clean := filepath.Clean(abs)
	for _, base := range c.AllowedBaseDirs {
		b := filepath.Clean(base)
		if clean == b || strings.HasPrefix(clean, b+string(filepath.Separator)) {
			return clean, nil
		}
	}
	return clean, fmt.Errorf("path %q is outside allowed_base_dirs", clean)
}

func matchHostList(host string, patterns []string) bool {
	for _, item := range patterns {
		pat := strings.ToLower(strings.TrimSpace(item))
		switch {
		case pat == "*":
			return true
		case pat == host:
			return true
		case strings.HasPrefix(pat, "*.") && strings.HasSuffix(host, pat[1:]):
			return true
		}
	}
	return false
}

func expandHome(p string) string {
	if p == "~" || strings.HasPrefix(p, "~/") {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			if p == "~" {
				return home
			}
			return filepath.Join(home, p[2:])
		}
	}
	return p
}
