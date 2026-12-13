package protocol_test

import (
	"strings"
	"testing"

	"gemini-net-bridge/internal/protocol"
)

func TestRedactSecrets(t *testing.T) {
	pat := "gh" + "p_" + strings.Repeat("a", 24)
	kvVal := "mySecretVal42"
	sample := "Authorization: Bearer " + pat + " api_key=" + kvVal
	got := protocol.RedactSecrets(sample)

	if strings.Contains(got, pat) {
		t.Fatalf("token was not redacted: %s", got)
	}
	if strings.Contains(got, kvVal) {
		t.Fatalf("key-value secret was not redacted: %s", got)
	}
}

func TestTruncateTail(t *testing.T) {
	src := strings.Repeat("x", 100) + "TAIL"
	out := protocol.TruncateTail(src, 16)
	if !strings.HasSuffix(out, "TAIL") || !strings.HasPrefix(out, "...[truncated]...") {
		t.Fatalf("unexpected truncated output: %q", out)
	}
}
