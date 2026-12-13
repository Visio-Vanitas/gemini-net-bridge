package bus_test

import (
	"testing"
	"time"

	"gemini-net-bridge/internal/bus"
)

func TestBusSendClaimAndReply(t *testing.T) {
	b := bus.New(t.TempDir())

	sent, err := b.Send(bus.SendRequest{
		From:   "codex",
		To:     "agy",
		Cwd:    "/tmp",
		Prompt: "inspect handler concurrency",
	})
	if err != nil {
		t.Fatalf("send error: %v", err)
	}

	msgs, err := b.Recv("agy", true, 5)
	if err != nil {
		t.Fatalf("recv error: %v", err)
	}
	if len(msgs) != 1 || msgs[0].ID != sent.ID {
		t.Fatalf("unexpected claimed messages: %+v", msgs)
	}

	// Second claim should find inbox empty.
	again, err := b.Recv("agy", true, 5)
	if err != nil || len(again) != 0 {
		t.Fatalf("expected empty inbox after claim, got %+v (err=%v)", again, err)
	}

	go func() {
		time.Sleep(30 * time.Millisecond)
		_, _ = b.WriteReply(sent.ID, "agy", "completed", "no data race found")
	}()

	rep, err := b.WaitReply(sent.ID, 2*time.Second)
	if err != nil {
		t.Fatalf("wait reply error: %v", err)
	}
	if rep.Status != "completed" || rep.Output != "no data race found" {
		t.Fatalf("unexpected reply: %+v", rep)
	}
}
