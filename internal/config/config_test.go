package config_test

import (
	"testing"

	"gemini-net-bridge/internal/config"
)

func TestHostAndPathValidation(t *testing.T) {
	cfg := config.Default()
	cfg.AllowedHTTPHosts = []string{"api.github.com", "*.githubusercontent.com"}
	cfg.AllowedGitHosts = []string{"github.com", "gitlab.com"}
	cfg.AllowedBaseDirs = []string{"/tmp/bridge_test"}

	if _, err := cfg.ValidateHTTPHost("https://api.github.com/repos/org/repo"); err != nil {
		t.Fatalf("expected api.github.com to be allowed: %v", err)
	}
	if _, err := cfg.ValidateHTTPHost("https://raw.githubusercontent.com/org/repo/main/README.md"); err != nil {
		t.Fatalf("expected wildcard subdomain to be allowed: %v", err)
	}
	if _, err := cfg.ValidateHTTPHost("https://blocked.example.invalid/data"); err == nil {
		t.Fatalf("expected unlisted host to be rejected")
	}

	if err := cfg.ValidateGitURL("git@github.com:org/repo.git"); err != nil {
		t.Fatalf("expected SCP-style git URL to be allowed: %v", err)
	}
	if err := cfg.ValidateGitURL("https://blocked.example.invalid/org/repo.git"); err == nil {
		t.Fatalf("expected unlisted git host to be rejected")
	}

	if _, err := cfg.ValidateLocalPath("/tmp/bridge_test/sub/repo"); err != nil {
		t.Fatalf("expected child path to be allowed: %v", err)
	}
	if _, err := cfg.ValidateLocalPath("/etc/forbidden_dir"); err == nil {
		t.Fatalf("expected path outside allowed_base_dirs to be rejected")
	}
	if err := cfg.ValidateSSHHost("-oProxyCommand=bad"); err == nil {
		t.Fatalf("expected leading-dash SSH host to be rejected")
	}
}
