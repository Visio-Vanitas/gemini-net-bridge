package agents

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"gemini-net-bridge/internal/config"
)

type AgentInfo struct {
	Name      string `json:"name"`
	Transport string `json:"transport"` // "headless-cli", "bus+ide", or "custom-cli"
	Installed bool   `json:"installed"`
	Allowed   bool   `json:"allowed"`
	Binary    string `json:"binary,omitempty"`
	Version   string `json:"version,omitempty"`
}

var builtinNames = []string{"codex", "gemini", "claude", "agy"}

func Discover(cfg *config.Config) []AgentInfo {
	seen := map[string]bool{}
	var names []string
	for _, n := range builtinNames {
		seen[n] = true
		names = append(names, n)
	}
	for n := range cfg.AgentProfiles {
		low := strings.ToLower(strings.TrimSpace(n))
		if low != "" && !seen[low] {
			seen[low] = true
			names = append(names, low)
		}
	}
	sort.Strings(names)

	searchDirs := candidateBinDirs()
	out := make([]AgentInfo, 0, len(names))
	for _, name := range names {
		info := AgentInfo{
			Name:      name,
			Transport: transportKind(name, cfg),
			Allowed:   cfg.IsAgentAllowed(name),
		}
		bin := ResolveBinary(name, cfg, searchDirs)
		if bin != "" {
			info.Installed = true
			info.Binary = bin
			info.Version = probeVersion(bin)
		}
		out = append(out, info)
	}
	return out
}

func transportKind(name string, cfg *config.Config) string {
	if _, ok := cfg.AgentProfiles[name]; ok {
		return "custom-cli"
	}
	if name == "agy" {
		return "bus+ide"
	}
	return "headless-cli"
}

func ResolveBinary(name string, cfg *config.Config, dirs []string) string {
	if prof, ok := cfg.AgentProfiles[name]; ok && prof.Binary != "" {
		if isExecutable(prof.Binary) {
			return prof.Binary
		}
	}
	if len(dirs) == 0 {
		dirs = candidateBinDirs()
	}

	candidates := []string{name}
	if name == "agy" {
		candidates = []string{"agy", "antigravity"}
	}

	for _, binName := range candidates {
		if p, err := exec.LookPath(binName); err == nil && isExecutable(p) {
			return p
		}
		for _, dir := range dirs {
			full := filepath.Join(dir, binName)
			if isExecutable(full) {
				return full
			}
		}
	}
	return ""
}

func candidateBinDirs() []string {
	var dirs []string
	add := func(p string) {
		if p != "" {
			dirs = append(dirs, p)
		}
	}

	for _, p := range filepath.SplitList(os.Getenv("PATH")) {
		add(p)
	}
	add("/opt/homebrew/bin")
	add("/usr/local/bin")

	if home, err := os.UserHomeDir(); err == nil && home != "" {
		add(filepath.Join(home, ".local", "bin"))
		add(filepath.Join(home, "bin"))
		add(filepath.Join(home, ".bun", "bin"))
		add(filepath.Join(home, ".npm-global", "bin"))
		add(filepath.Join(home, "Library", "pnpm"))
		add(filepath.Join(home, ".antigravity", "antigravity", "bin"))

		if matches, err := filepath.Glob(filepath.Join(home, ".nvm", "versions", "node", "*", "bin")); err == nil {
			for i := len(matches) - 1; i >= 0; i-- {
				add(matches[i])
			}
		}
		if matches, err := filepath.Glob(filepath.Join(home, "Library", "Application Support", "fnm", "node-versions", "*", "installation", "bin")); err == nil {
			for i := len(matches) - 1; i >= 0; i-- {
				add(matches[i])
			}
		}
	}

	add("/Applications/Antigravity.app/Contents/Resources/app/bin")
	return dirs
}

func isExecutable(path string) bool {
	st, err := os.Stat(path)
	if err != nil || st.IsDir() {
		return false
	}
	return st.Mode()&0o111 != 0
}

func probeVersion(bin string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, bin, "--version")
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	if err := cmd.Run(); err != nil && out.Len() == 0 {
		return ""
	}
	line := strings.TrimSpace(strings.SplitN(out.String(), "\n", 2)[0])
	if len(line) > 80 {
		line = line[:80]
	}
	return line
}
