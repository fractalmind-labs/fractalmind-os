package hosted

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalbot/internal/channels"
)

var binding = "0x" + strings.Repeat("ab", 32)

// envd stands in for the process that starts the gateway.
type envd struct {
	t       *testing.T
	in      *io.PipeWriter
	session *Session
	asked   chan question
	states  chan string
	answer  func(question) string
}

func start(t *testing.T, answer func(question) string) *envd {
	t.Helper()
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	e := &envd{t: t, in: inW, asked: make(chan question, 16), states: make(chan string, 16), answer: answer}
	go fmt.Fprintf(inW, `{"version":1,"channels":[{"binding_id":%q,"kind":"telegram","credentials":{"bot_token":"1:SECRET"}},{"binding_id":%q,"kind":"feishu","credentials":{"app_id":"cli_a"}}]}`+"\n", binding, "0x"+strings.Repeat("cd", 32))
	session, err := Open(inR, outW)
	if err != nil {
		t.Fatal(err)
	}
	e.session = session
	go func() {
		lines := bufio.NewScanner(outR)
		for lines.Scan() {
			var call struct {
				Version string   `json:"jsonrpc"`
				ID      uint64   `json:"id"`
				Method  string   `json:"method"`
				Params  question `json:"params"`
			}
			var told struct {
				Method string            `json:"method"`
				Params map[string]string `json:"params"`
			}
			if json.Unmarshal(lines.Bytes(), &told) == nil && told.Method == "channel.state" {
				e.states <- told.Params["binding_id"][:6] + " " + told.Params["state"]
				continue
			}
			if json.Unmarshal(lines.Bytes(), &call) != nil || call.Version != "2.0" || call.Method != "channel.authorize" {
				t.Errorf("unexpected line %q", lines.Text())
				return
			}
			e.asked <- call.Params
			if reply := e.answer(call.Params); reply != "" {
				fmt.Fprintf(inW, `{"jsonrpc":"2.0","id":%d,"result":%s}`+"\n", call.ID, reply)
			}
		}
	}()
	t.Cleanup(func() { inW.Close(); outR.Close() })
	return e
}
func (e *envd) say(channel, text string, private bool) channels.GateDecision {
	return e.session.Gate(context.Background(), channels.GateRequest{Channel: channel, Account: "42", Private: private, Text: text})
}

func TestEveryMessageIsAskedAbout(t *testing.T) {
	e := start(t, func(question) string { return `{"allowed":true,"code":"ok"}` })
	for _, test := range []struct {
		text, action string
		allowed      bool
	}{
		{"hello", "converse", true}, {"OK", "converse", true}, {"同意", "converse", true}, {"/help", "read", true}, {"/WHO@bot", "read", true}, {"/agent qa-1 look", "converse", true},
		// Known to envd as harmless, refused here: they change how messages are
		// routed or what runs on this computer.
		{"/use qa-1", "read", false}, {"/stopagent qa-1", "read", false}, {"/adduser 7", "read", false}, {"/admin", "read", false}, {"/pause", "pause", false},
	} {
		d := e.say("telegram", test.text, true)
		q := <-e.asked
		if q.BindingID != binding || q.Account != "42" || q.Action != test.action || q.Text != test.text || !q.Private {
			t.Fatalf("%q: %+v", test.text, q)
		}
		if d.Allowed != test.allowed || !d.Allowed && d.Reply == "" {
			t.Fatalf("%q: %+v", test.text, d)
		}
	}
	if d := e.say("feishu/hcdcdcdcdcdcdcdcd", "hi", true); !d.Allowed || (<-e.asked).BindingID != "0x"+strings.Repeat("cd", 32) {
		t.Fatal("the Feishu channel lost its binding")
	}
	if d := e.say("slack", "hi", true); d.Allowed {
		t.Fatal("a channel nobody bound got through")
	}
}

func TestARefusalIsEnvdsToExplain(t *testing.T) {
	e := start(t, func(q question) string {
		if q.Private {
			return `{"allowed":false,"code":"not_linked","reply":"link it"}`
		}
		return `{"allowed":false,"code":"not_linked"}`
	})
	// Also for a command that is refused here: a stranger learns nothing else.
	for _, text := range []string{"hi", "/help", "/use x"} {
		if d := e.say("telegram", text, true); d.Allowed || d.Reply != "link it" {
			t.Fatalf("%q: %+v", text, d)
		}
	}
	if d := e.say("telegram", "hi", false); d.Allowed || d.Reply != "" {
		t.Fatalf("%+v", d)
	}
}

func TestNoAnswerIsNotAYes(t *testing.T) {
	e := start(t, func(question) string { return "" })
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if d := e.session.Gate(ctx, channels.GateRequest{Channel: "telegram", Account: "42", Private: true, Text: "hi"}); d.Allowed || d.Reply == "" {
		t.Fatalf("%+v", d)
	}
	done := make(chan channels.GateDecision)
	go func() { done <- e.say("telegram", "hi", true) }()
	<-e.asked
	<-e.asked
	e.in.Close()
	if d := <-done; d.Allowed {
		t.Fatal("envd went away and the message went through")
	}
	select {
	case <-e.session.Done():
	case <-time.After(time.Second):
		t.Fatal("the gateway does not notice that envd is gone")
	}
	if text := fmt.Sprintf("%v %s", e.session, e.session); strings.Contains(text, "SECRET") {
		t.Fatal(text)
	}
}

func TestEnvdHearsWhichChannelsRun(t *testing.T) {
	e := start(t, func(question) string { return "" })
	e.session.Running(map[string]bool{"telegram": true})
	e.session.Running(map[string]bool{"feishu/hcdcdcdcdcdcdcdcd": false, "slack": true})
	e.session.Skipped([]string{"hcdcdcdcdcdcdcdcd"})
	if got := <-e.states + "," + <-e.states + "," + <-e.states; got != "0xabab running,0xcdcd not_running,0xcdcd one_per_kind" {
		t.Fatal(got)
	}
}

func TestOnlyEnvdsFirstLineStartsAGateway(t *testing.T) {
	for _, line := range []string{"", "\n", "{}\n", `{"version":2,"channels":[]}` + "\n", `{"version":1,"channels":[]}` + "\n", `{"version":1,"channels":[{"binding_id":"x","kind":"telegram","credentials":{}}]}` + "\n",
		fmt.Sprintf(`{"version":1,"channels":[{"binding_id":%q,"kind":"telegram","credentials":{}},{"binding_id":%q,"kind":"slack","credentials":{}}]}`+"\n", binding, binding)} {
		if _, err := Open(strings.NewReader(line), io.Discard); err == nil || strings.Contains(err.Error(), "telegram") {
			t.Fatalf("%q: %v", line, err)
		}
	}
}
