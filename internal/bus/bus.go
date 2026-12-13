package bus

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"gemini-net-bridge/internal/protocol"
)

var rePeerName = regexp.MustCompile(`^[a-zA-Z0-9._\-]{1,40}$`)

type Message struct {
	ID        string   `json:"id"`
	From      string   `json:"from"`
	To        string   `json:"to"`
	Cwd       string   `json:"cwd,omitempty"`
	Prompt    string   `json:"prompt"`
	Files     []string `json:"files,omitempty"`
	Depth     int      `json:"depth,omitempty"`
	CreatedAt float64  `json:"created_at"`
	ClaimedAt float64  `json:"claimed_at,omitempty"`
}

type Reply struct {
	MessageID   string  `json:"message_id"`
	From        string  `json:"from"`
	Status      string  `json:"status"` // "completed" | "error"
	Output      string  `json:"output"`
	CompletedAt float64 `json:"completed_at"`
}

type SendRequest struct {
	From   string
	To     string
	Cwd    string
	Prompt string
	Files  []string
	Depth  int
}

type QueueSummary struct {
	Agent   string `json:"agent"`
	Pending int    `json:"pending"`
	Claimed int    `json:"claimed"`
}

type Bus struct {
	root string
}

func New(queueDir string) *Bus {
	if strings.TrimSpace(queueDir) == "" {
		queueDir = protocol.DefaultQueueDir
	}
	return &Bus{root: filepath.Join(queueDir, "bus")}
}

func sanitizePeer(name string) (string, error) {
	s := strings.ToLower(strings.TrimSpace(name))
	if !rePeerName.MatchString(s) {
		return "", fmt.Errorf("invalid agent name %q", name)
	}
	return s, nil
}

func (b *Bus) inboxDir(peer string) string   { return filepath.Join(b.root, "inbox", peer) }
func (b *Bus) claimedDir(peer string) string { return filepath.Join(b.root, "claimed", peer) }
func (b *Bus) doneDir(peer string) string    { return filepath.Join(b.root, "done", peer) }
func (b *Bus) replyPath(id string) string    { return filepath.Join(b.root, "replies", id+".json") }

func (b *Bus) Send(req SendRequest) (*Message, error) {
	to, err := sanitizePeer(req.To)
	if err != nil {
		return nil, err
	}
	from := strings.TrimSpace(req.From)
	if from == "" {
		from = "anonymous"
	} else if cleanFrom, err := sanitizePeer(from); err == nil {
		from = cleanFrom
	}
	if strings.TrimSpace(req.Prompt) == "" {
		return nil, errors.New("empty bus message prompt")
	}

	msg := &Message{
		ID:        protocol.NewRequestID("msg_" + to),
		From:      from,
		To:        to,
		Cwd:       strings.TrimSpace(req.Cwd),
		Prompt:    req.Prompt,
		Files:     req.Files,
		Depth:     req.Depth,
		CreatedAt: protocol.UnixNow(),
	}

	targetPath := filepath.Join(b.inboxDir(to), msg.ID+".json")
	if err := protocol.WriteJSONAtomic(targetPath, msg); err != nil {
		return nil, err
	}
	return msg, nil
}

func (b *Bus) WaitReply(msgID string, timeout time.Duration) (*Reply, error) {
	if timeout <= 0 {
		timeout = 60 * time.Second
	}
	path := b.replyPath(msgID)
	deadline := time.Now().Add(timeout)
	backoff := 40 * time.Millisecond

	for {
		var rep Reply
		if err := protocol.ReadJSON(path, &rep); err == nil {
			return &rep, nil
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("timed out after %s waiting for bus reply %s", timeout, msgID)
		}
		time.Sleep(backoff)
		if backoff < 250*time.Millisecond {
			backoff += 20 * time.Millisecond
		}
	}
}

func (b *Bus) Recv(agent string, claim bool, limit int) ([]Message, error) {
	peer, err := sanitizePeer(agent)
	if err != nil {
		return nil, err
	}
	if limit <= 0 {
		limit = 10
	}

	inDir := b.inboxDir(peer)
	entries, err := os.ReadDir(inDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}

	var names []string
	for _, e := range entries {
		if !e.IsDir() && !strings.HasPrefix(e.Name(), ".") && strings.HasSuffix(e.Name(), ".json") {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)

	var out []Message
	if claim {
		if err := os.MkdirAll(b.claimedDir(peer), 0o755); err != nil {
			return nil, err
		}
	}

	for _, name := range names {
		if len(out) >= limit {
			break
		}
		src := filepath.Join(inDir, name)
		readPath := src
		if claim {
			dst := filepath.Join(b.claimedDir(peer), name)
			if err := os.Rename(src, dst); err != nil {
				continue
			}
			readPath = dst
		}

		var msg Message
		if err := protocol.ReadJSON(readPath, &msg); err != nil {
			continue
		}
		if claim {
			msg.ClaimedAt = protocol.UnixNow()
			_ = protocol.WriteJSONAtomic(readPath, &msg)
		}
		out = append(out, msg)
	}
	return out, nil
}

func (b *Bus) WriteReply(msgID, from, status, output string) (*Reply, error) {
	id := strings.TrimSpace(msgID)
	if id == "" || strings.ContainsAny(id, `/\`) {
		return nil, errors.New("invalid message_id")
	}
	if status == "" {
		status = "completed"
	}
	if from == "" {
		from = "peer"
	}

	rep := &Reply{
		MessageID:   id,
		From:        from,
		Status:      status,
		Output:      protocol.TruncateTail(protocol.RedactSecrets(output), protocol.MaxOutputBytes),
		CompletedAt: protocol.UnixNow(),
	}
	if err := protocol.WriteJSONAtomic(b.replyPath(id), rep); err != nil {
		return nil, err
	}

	b.archiveMessage(id)
	return rep, nil
}

func (b *Bus) archiveMessage(msgID string) {
	fileName := msgID + ".json"
	for _, sub := range []string{"claimed", "inbox"} {
		base := filepath.Join(b.root, sub)
		peers, err := os.ReadDir(base)
		if err != nil {
			continue
		}
		for _, p := range peers {
			if !p.IsDir() {
				continue
			}
			src := filepath.Join(base, p.Name(), fileName)
			if _, err := os.Stat(src); err == nil {
				doneDir := b.doneDir(p.Name())
				_ = os.MkdirAll(doneDir, 0o755)
				_ = os.Rename(src, filepath.Join(doneDir, fileName))
				return
			}
		}
	}
}

func (b *Bus) Summary() []QueueSummary {
	peers := map[string]*QueueSummary{}
	collect := func(sub string, setCount func(*QueueSummary, int)) {
		entries, err := os.ReadDir(filepath.Join(b.root, sub))
		if err != nil {
			return
		}
		for _, p := range entries {
			if !p.IsDir() {
				continue
			}
			files, _ := os.ReadDir(filepath.Join(b.root, sub, p.Name()))
			cnt := 0
			for _, f := range files {
				if !f.IsDir() && !strings.HasPrefix(f.Name(), ".") && strings.HasSuffix(f.Name(), ".json") {
					cnt++
				}
			}
			item, ok := peers[p.Name()]
			if !ok {
				item = &QueueSummary{Agent: p.Name()}
				peers[p.Name()] = item
			}
			setCount(item, cnt)
		}
	}

	collect("inbox", func(s *QueueSummary, n int) { s.Pending = n })
	collect("claimed", func(s *QueueSummary, n int) { s.Claimed = n })

	out := make([]QueueSummary, 0, len(peers))
	for _, v := range peers {
		out = append(out, *v)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Agent < out[j].Agent })
	return out
}
