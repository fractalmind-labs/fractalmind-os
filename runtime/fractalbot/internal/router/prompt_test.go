package router

import (
	"strings"
	"testing"

	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalbot/pkg/localruntime"
	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalbot/pkg/protocol"
)

func TestInboundEnvelopeCarriesThreadID(t *testing.T) {
	env := inboundEnvelope("xiaoyi", map[string]interface{}{
		"channel":   "telegram",
		"chat_id":   "chat-1",
		"thread_id": "topic-42",
		"thread_ts": "",
	})
	if env.ThreadID != "topic-42" || env.ThreadTS != "" {
		t.Fatalf("thread metadata: %+v", env)
	}
}

func TestInboundPromptLocalAttachmentAndEmptyText(t *testing.T) {
	data := map[string]interface{}{
		"channel": "feishu",
		"text":    "",
		"attachments": []protocol.Attachment{{
			Type:      "image",
			Filename:  "shot.png",
			URL:       "feishu://message/m1/resource/img_1?type=image",
			Channel:   "feishu",
			MimeType:  "image/png",
			LocalPath: "/tmp/fractalbot/shot.png",
		}},
	}
	env := inboundEnvelope("xiaoyi", data)
	if len(env.Attachments) != 1 || env.Attachments[0].LocalPath != "/tmp/fractalbot/shot.png" {
		t.Fatalf("envelope attachments: %+v", env.Attachments)
	}
	prompt := buildInboundPrompt("codexApp", "feishu.xiaoyi", "xiaoyi", "default", false, env, data)
	if !strings.Contains(prompt, "User message:\n(no text; see attachments below)\n") {
		t.Fatalf("missing empty-text placeholder:\n%s", prompt)
	}
	if !strings.Contains(prompt, "- [image] shot.png (local_path: /tmp/fractalbot/shot.png, mime: image/png)\n") {
		t.Fatalf("missing local path line:\n%s", prompt)
	}
	if strings.Contains(prompt, "fractalbot file download") {
		t.Fatalf("local file asked for a download command:\n%s", prompt)
	}
}

func TestInboundPromptURLAttachmentUnchanged(t *testing.T) {
	env := localruntime.Envelope{
		Channel: "slack",
		Text:    "see file",
		Attachments: []localruntime.Attachment{{
			Type:     "file",
			Filename: "notes.txt",
			URL:      "https://files.example/notes.txt",
			Channel:  "slack",
		}},
	}
	prompt := buildInboundPrompt("codexApp", "slack.main", "xiaoyi", "default", false, env, map[string]interface{}{"text": "see file"})
	wantLink := "- [file] notes.txt (https://files.example/notes.txt)\n"
	wantDownload := "  Download: fractalbot file download --channel slack --url \"https://files.example/notes.txt\" --output /tmp/notes.txt\n"
	if !strings.Contains(prompt, wantLink) || !strings.Contains(prompt, wantDownload) {
		t.Fatalf("url attachment format changed:\n%s", prompt)
	}
	if strings.Contains(prompt, "local_path:") || strings.Contains(prompt, "(no text; see attachments below)") {
		t.Fatalf("url attachment used the local-file format:\n%s", prompt)
	}
	if !strings.Contains(prompt, "User message:\nsee file\n") {
		t.Fatalf("text body changed:\n%s", prompt)
	}
}
