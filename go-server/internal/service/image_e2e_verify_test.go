package service

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/AutoX/go-server/internal/config"
	"github.com/AutoX/go-server/internal/dao"
)

// 1x1 transparent PNG
const tinyPNGBase64 = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg=="

// TestImageE2EChain verifies the full chain:
// base64 -> PersistQueueAttachments(disk) -> JSON(queued) -> LoadQueueAttachments
// -> buildMessages(image_url part)
func TestImageE2EChain(t *testing.T) {
	tmp := t.TempDir()
	oldDataDir := config.DataDir
	config.DataDir = tmp
	defer func() { config.DataDir = oldDataDir }()

	sessionID := "session-e2e-test"
	raw, err := base64.StdEncoding.DecodeString(tinyPNGBase64)
	if err != nil {
		t.Fatalf("decode png: %v", err)
	}
	if len(raw) == 0 {
		t.Fatal("png bytes empty")
	}

	atts := []dao.QueueAttachment{{
		Name: "test.png", Type: "image", Size: int64(len(raw)),
		MimeType: "image/png", Content: tinyPNGBase64,
	}}

	// Stage 1: persist to disk
	if err := PersistQueueAttachments(sessionID, atts); err != nil {
		t.Fatalf("PersistQueueAttachments: %v", err)
	}
	t.Logf("after persist: URL=%q ContentLen=%d", atts[0].URL, len(atts[0].Content))
	if atts[0].URL == "" {
		t.Fatal("URL not filled, persist failed")
	}
	abs := filepath.Join(config.DataDir, filepath.FromSlash(atts[0].URL))
	if st, err := os.Stat(abs); err != nil {
		t.Fatalf("file missing %s: %v", abs, err)
	} else {
		t.Logf("disk file: %s (%d bytes)", abs, st.Size())
	}

	// Stage 2: serialize as queued JSON
	payload, err := json.Marshal(atts)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	t.Logf("queue JSON size: %d bytes", len(payload))
	if len(payload) > 4096 {
		t.Errorf("queue JSON too large (%d), base64 not cleared", len(payload))
	}

	// Stage 3: scheduler restores
	loaded := LoadQueueAttachments(sessionID, string(payload))
	if len(loaded) != 1 {
		t.Fatalf("LoadQueueAttachments returned %d, want 1", len(loaded))
	}
	la := loaded[0]
	t.Logf("restored: Name=%s Type=%s Mime=%s ContentLen=%d", la.Name, la.Type, la.MimeType, len(la.Content))
	if la.Type != "image" {
		t.Fatalf("bad type: %s", la.Type)
	}
	if la.Content == "" {
		t.Fatal("image content empty, model cannot see it")
	}

	// Stage 4: buildMessages -> multimodal parts
	msgs := []ChatMessage{{Role: "user", Content: "what is in this image?"}}
	built := buildMessages(msgs, loaded, "you are an assistant")
	if len(built) < 2 {
		t.Fatalf("buildMessages returned %d, want >= 2", len(built))
	}
	last := built[len(built)-1]
	parts, ok := last.Content.([]map[string]any)
	if !ok {
		t.Fatalf("last message Content type = %T, want []map[string]any", last.Content)
	}
	t.Logf("multimodal parts: %d", len(parts))

	var hasImage, hasText bool
	for _, p := range parts {
		switch p["type"] {
		case "image_url":
			hasImage = true
			iu, _ := p["image_url"].(map[string]any)
			url, _ := iu["url"].(string)
			if len(url) < 30 || url[:22] != "data:image/png;base64," {
				t.Errorf("bad image_url: %.60s", url)
			}
			t.Logf("image_url prefix: %.40s...", url)
		case "text":
			hasText = true
		}
	}
	if !hasImage {
		t.Fatal("no image_url part -> model cannot see image")
	}
	if !hasText {
		t.Error("no text part (user text lost)")
	}

	// Stage 5: final request JSON
	body := map[string]any{"model": "gpt-4o", "messages": built}
	reqJSON, err := json.Marshal(body)
	if err != nil {
		t.Fatalf("marshal request: %v", err)
	}
	t.Logf("request body %d bytes, hasImage=%v", len(reqJSON), hasImage)
	t.Logf("PASS: image will be sent as multimodal input")
}
