package protocol

import (
	"os"
	"regexp"
	"strings"
)

var (
	rePrivateKey  = regexp.MustCompile(`(?s)-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----.*?-----END [A-Z0-9 ]*PRIVATE KEY-----`)
	reBearer      = regexp.MustCompile(`(?i)(Bearer\s+)[A-Za-z0-9._\-~+/]+=*`)
	reBasicAuth   = regexp.MustCompile(`(?i)(Basic\s+)[A-Za-z0-9+/]+=*`)
	reGHToken     = regexp.MustCompile(`(ghp|gho|ghu|ghs|ghr)_[A-Za-z0-9]{16,}`)
	reGitHubPAT   = regexp.MustCompile(`github_pat_[A-Za-z0-9_]{20,}`)
	reURLPassword = regexp.MustCompile(`(https?://[^/\s:@]+:)([^/\s@]+)(@)`)
	reKVSecret    = regexp.MustCompile(`(?i)\b(token|api[_-]?key|password|passwd|secret)(\s*[=:]\s*)([^\s"'&,;]+)`)
)

var secretEnvVars = []string{
	"GH_TOKEN",
	"GITHUB_TOKEN",
	"GITLAB_TOKEN",
	"OPENAI_API_KEY",
	"GEMINI_API_KEY",
	"ANTHROPIC_API_KEY",
}

// RedactSecrets masks common credentials and private keys in command output.
func RedactSecrets(text string) string {
	if text == "" {
		return ""
	}
	for _, name := range secretEnvVars {
		if val := os.Getenv(name); len(val) >= 8 {
			text = strings.ReplaceAll(text, val, "[REDACTED]")
		}
	}
	text = rePrivateKey.ReplaceAllString(text, "[REDACTED_PRIVATE_KEY]")
	text = reBearer.ReplaceAllString(text, "${1}[REDACTED]")
	text = reBasicAuth.ReplaceAllString(text, "${1}[REDACTED]")
	text = reGHToken.ReplaceAllString(text, "[REDACTED_TOKEN]")
	text = reGitHubPAT.ReplaceAllString(text, "[REDACTED_TOKEN]")
	text = reURLPassword.ReplaceAllString(text, "${1}[REDACTED]${3}")
	text = reKVSecret.ReplaceAllString(text, "${1}${2}[REDACTED]")
	return text
}

func TruncateTail(s string, maxBytes int) string {
	if maxBytes <= 0 || len(s) <= maxBytes {
		return s
	}
	return "...[truncated]...\n" + s[len(s)-maxBytes:]
}
