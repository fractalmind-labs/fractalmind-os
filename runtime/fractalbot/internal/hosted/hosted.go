// Package hosted connects a gateway to the envd that started it.
//
// envd writes one line with the channels to run, then the two sides speak
// JSON-RPC 2.0, one message a line, over the same standard streams. The gateway
// asks before it passes any chat message on. When envd closes the stream or
// dies, the gateway stops: a channel must not keep running on a Host that
// nobody checks any more.
package hosted

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalbot/internal/channels"
	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalbot/internal/configv2"
)

const (
	maxLine     = 1 << 20
	askTimeout  = 20 * time.Second
	unavailable = "现在无法核对这个账号，消息没有送出，请稍后再试。\nThis account cannot be checked right now, so nothing was sent. Try again later."
	notHere     = "这个命令在这里不可用。请在 FractalMind App 里处理。\nThis command is not available here. Use the FractalMind App."
	noPause     = "聊天里还不能暂停。请在 FractalMind App 里暂停。\nPausing from a chat is not available yet. Pause in the FractalMind App."
)

var bindingID = regexp.MustCompile(`^0x[0-9a-f]{64}$`)

// Session is one run of the gateway under envd.
type Session struct {
	Channels []configv2.HostedChannel

	bindings map[string]string // instance name -> binding
	out      io.Writer
	writing  sync.Mutex
	mu       sync.Mutex
	next     uint64
	waiting  map[uint64]chan decision
	closed   chan struct{}
}

type hello struct {
	Version  int `json:"version"`
	Channels []struct {
		BindingID   string            `json:"binding_id"`
		Kind        string            `json:"kind"`
		Credentials map[string]string `json:"credentials"`
	} `json:"channels"`
}

// message is one JSON-RPC 2.0 line to envd; without an ID it asks for no answer.
type message struct {
	Version string  `json:"jsonrpc"`
	ID      *uint64 `json:"id,omitempty"`
	Method  string  `json:"method"`
	Params  any     `json:"params"`
}
type question struct {
	BindingID string `json:"binding_id"`
	Account   string `json:"account"`
	Private   bool   `json:"private"`
	Action    string `json:"action"`
	Text      string `json:"text"`
}
type decision struct {
	Allowed bool   `json:"allowed"`
	HumanID string `json:"human_id,omitempty"`
	Code    string `json:"code"`
	Reply   string `json:"reply,omitempty"`
}

// Open reads the first line and keeps listening for answers.
func Open(in io.Reader, out io.Writer) (*Session, error) {
	reader := bufio.NewReaderSize(in, 64<<10)
	line, err := readLine(reader)
	if err != nil {
		return nil, errors.New("hosted mode is started by envd; nothing was received from it")
	}
	defer clear(line)
	var first hello
	decoder := json.NewDecoder(bytes.NewReader(line))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&first) != nil || first.Version != 1 || len(first.Channels) == 0 {
		return nil, errors.New("the channels from envd are not readable")
	}
	s := &Session{bindings: map[string]string{}, out: out, waiting: map[uint64]chan decision{}, closed: make(chan struct{})}
	for _, c := range first.Channels {
		if !bindingID.MatchString(c.BindingID) {
			return nil, errors.New("the channels from envd are not readable")
		}
		name := "h" + c.BindingID[2:18]
		if s.bindings[name] != "" {
			return nil, errors.New("envd named a channel twice")
		}
		s.bindings[name] = c.BindingID
		s.Channels = append(s.Channels, configv2.HostedChannel{Name: name, Kind: c.Kind, Values: c.Credentials})
	}
	go s.listen(reader)
	return s, nil
}

func readLine(r *bufio.Reader) ([]byte, error) {
	var line []byte
	for {
		part, more, err := r.ReadLine()
		if err != nil {
			return nil, err
		}
		line = append(line, part...)
		if len(line) > maxLine {
			return nil, errors.New("line too long")
		}
		if !more {
			return line, nil
		}
	}
}

// Done closes when envd is gone.
func (s *Session) Done() <-chan struct{} { return s.closed }

func (s *Session) listen(reader *bufio.Reader) {
	defer close(s.closed)
	for {
		line, err := readLine(reader)
		if err != nil {
			return
		}
		var answer struct {
			Version string   `json:"jsonrpc"`
			ID      uint64   `json:"id"`
			Result  decision `json:"result"`
		}
		if json.Unmarshal(line, &answer) != nil || answer.Version != "2.0" {
			continue
		}
		s.mu.Lock()
		waiting := s.waiting[answer.ID]
		delete(s.waiting, answer.ID)
		s.mu.Unlock()
		if waiting != nil {
			waiting <- answer.Result
		}
	}
}

// ask returns false when there was no answer. That is never a yes.
func (s *Session) ask(ctx context.Context, q question) (decision, bool) {
	answer := make(chan decision, 1)
	s.mu.Lock()
	s.next++
	id := s.next
	s.waiting[id] = answer
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.waiting, id)
		s.mu.Unlock()
	}()
	if s.write(message{ID: &id, Method: "channel.authorize", Params: q}) != nil {
		return decision{}, false
	}
	timer := time.NewTimer(askTimeout)
	defer timer.Stop()
	select {
	case d := <-answer:
		return d, true
	case <-s.closed:
	case <-ctx.Done():
	case <-timer.C:
	}
	return decision{}, false
}

func (s *Session) write(m message) error {
	m.Version = "2.0"
	line, err := json.Marshal(m)
	if err != nil {
		return err
	}
	s.writing.Lock()
	defer s.writing.Unlock()
	_, err = s.out.Write(append(line, '\n'))
	return err
}

// state tells envd what became of a channel. Nothing depends on it arriving.
func (s *Session) state(name, state string) {
	if binding := s.bindings[name]; binding != "" {
		_ = s.write(message{Method: "channel.state", Params: map[string]string{"binding_id": binding, "state": state}})
	}
}

// Skipped reports channels this gateway cannot run beside the others.
func (s *Session) Skipped(names []string) {
	for _, name := range names {
		s.state(name, "one_per_kind")
	}
}

// Running reports which channels run, by the name they are registered under.
func (s *Session) Running(channels map[string]bool) {
	for channel, running := range channels {
		state := "not_running"
		if running {
			state = "running"
		}
		s.state(instance(channel, s.Channels), state)
	}
}

// commands a chat may use. The rest changes which agent receives messages,
// starts and stops agents or edits the configuration, and belongs in the App.
var commands = map[string]string{"/help": "read", "/start": "read", "/whoami": "read", "/who": "read", "/agents": "read", "/agent": "converse", "/to": "converse", "/pause": "pause"}

// classify says what kind of request a message is. A message that is not a
// command is talk, whatever it says: "OK" and "同意" approve nothing.
func classify(text string) (action, command string, known bool) {
	text = strings.TrimSpace(text)
	if !strings.HasPrefix(text, "/") {
		return "converse", "", true
	}
	command, _, _ = strings.Cut(strings.Fields(text)[0], "@")
	command = strings.ToLower(command)
	action, known = commands[command]
	if !known {
		action = "read"
	}
	return action, command, known
}

// Gate asks envd about each message. Accounts that are not linked get envd's
// own explanation, also for commands.
func (s *Session) Gate(ctx context.Context, r channels.GateRequest) channels.GateDecision {
	binding := s.bindings[instance(r.Channel, s.Channels)]
	if binding == "" {
		return channels.GateDecision{}
	}
	action, command, known := classify(r.Text)
	d, answered := s.ask(ctx, question{BindingID: binding, Account: r.Account, Private: r.Private, Action: action, Text: r.Text})
	switch {
	case !answered:
		if !r.Private {
			return channels.GateDecision{}
		}
		return channels.GateDecision{Reply: unavailable}
	case !d.Allowed:
		return channels.GateDecision{Reply: d.Reply}
	case command == "/pause":
		return channels.GateDecision{Reply: noPause}
	case !known:
		return channels.GateDecision{Reply: notHere}
	}
	return channels.GateDecision{Allowed: true}
}

// instance turns a registered channel name, feishu/<name> or a kind, into the
// instance name.
func instance(channel string, list []configv2.HostedChannel) string {
	if kind, name, ok := strings.Cut(channel, "/"); ok && kind == configv2.ChannelFeishu {
		return name
	}
	for _, c := range list {
		if c.Kind == channel {
			return c.Name
		}
	}
	return ""
}

// String keeps the credentials out of logs.
func (s *Session) String() string { return fmt.Sprintf("%d hosted channels", len(s.Channels)) }
