package channelhost

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"path/filepath"
	"sync"
	"time"

	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalmind-envd/internal/processsupervisor"
)

// maxAsking bounds the questions of a gateway that are open at once.
const maxAsking = 16

// Gateway runs this Host's channels in a fractalbot process. The process gets
// its credentials over standard input, never in arguments, the environment or a
// file, and asks here about each message. It stops when the stream closes, so
// it does not outlive envd.
type Gateway struct {
	service         *Service
	command, config string
	restart         time.Duration
}

func NewGateway(service *Service, command, config string) (*Gateway, error) {
	if !filepath.IsAbs(command) || !filepath.IsAbs(config) {
		return nil, fmt.Errorf("channels.gateway_command and channels.gateway_config must both be absolute paths")
	}
	return &Gateway{service: service, command: command, config: config, restart: 5 * time.Second}, nil
}

// wanted names what a running gateway was started for.
func wanted(list []Active) string {
	out := ""
	for _, a := range list {
		out += a.Channel.BindingID + a.Channel.CredentialHash + "\n"
	}
	return out
}

// Run keeps one gateway for the channels this Host should run, and none when
// there are none.
func (g *Gateway) Run(ctx context.Context) {
	stop := func() {}
	running := ""
	for {
		list := g.service.Active()
		if want := wanted(list); want != running {
			stop()
			stop, running = func() {}, want
			if want != "" {
				stop = g.start(ctx, list)
			}
		}
		select {
		case <-ctx.Done():
			stop()
			return
		case <-g.service.Changed():
		}
	}
}

// start returns a function that stops the process and waits for its end, so
// that two gateways never use one token at the same time.
func (g *Gateway) start(parent context.Context, list []Active) func() {
	ctx, cancel := context.WithCancel(parent)
	done := make(chan struct{})
	supervisor, err := processsupervisor.New(processsupervisor.Config{
		Name: "fractalbot", Command: g.command, Args: []string{"--config", g.config, "hosted"}, RestartDelay: g.restart,
		Connect: func(ctx context.Context, in io.WriteCloser, out io.Reader) { g.talk(ctx, list, in, out) },
	})
	if err != nil {
		log.Printf("[channels] %v", err)
		close(done)
	} else {
		go func() {
			defer close(done)
			_ = supervisor.Run(ctx)
		}()
	}
	return func() {
		cancel()
		<-done
	}
}

type helloChannel struct {
	BindingID   string            `json:"binding_id"`
	Kind        string            `json:"kind"`
	Credentials map[string]string `json:"credentials"`
}

// gatewayAnswer is one JSON-RPC 2.0 line to the gateway.
type gatewayAnswer struct {
	Version string   `json:"jsonrpc"`
	ID      uint64   `json:"id"`
	Result  Decision `json:"result"`
}

// talk hands the channels over and answers until the process ends.
func (g *Gateway) talk(ctx context.Context, list []Active, in io.WriteCloser, out io.Reader) {
	defer in.Close()
	hello := struct {
		Version  int            `json:"version"`
		Channels []helloChannel `json:"channels"`
	}{Version: 1}
	ours := map[string]bool{}
	for _, a := range list {
		ours[a.Channel.BindingID] = true
		hello.Channels = append(hello.Channels, helloChannel{a.Channel.BindingID, a.Channel.Kind, a.Credentials.Values})
	}
	line, err := json.Marshal(hello)
	if err != nil {
		return
	}
	_, err = in.Write(append(line, '\n'))
	clear(line)
	if err != nil {
		log.Printf("[channels] the gateway did not take its channels")
		return
	}
	g.service.heard(map[string]string{})
	defer g.service.heard(nil)
	var writing sync.Mutex
	var asking sync.WaitGroup
	defer asking.Wait()
	slots := make(chan struct{}, maxAsking)
	states := map[string]string{}
	lines := bufio.NewScanner(out)
	lines.Buffer(make([]byte, 64<<10), 1<<20)
	for lines.Scan() {
		var call struct {
			Version string          `json:"jsonrpc"`
			ID      *uint64         `json:"id"`
			Method  string          `json:"method"`
			Params  json.RawMessage `json:"params"`
		}
		if json.Unmarshal(lines.Bytes(), &call) != nil || call.Version != "2.0" {
			continue
		}
		switch {
		case call.Method == "channel.state" && call.ID == nil:
			var told Status
			if json.Unmarshal(call.Params, &told) == nil && ours[told.BindingID] && (told.State == "running" || told.State == "not_running" || told.State == "one_per_kind") {
				next := map[string]string{told.BindingID: told.State}
				for id, state := range states {
					if id != told.BindingID {
						next[id] = state
					}
				}
				states = next
				g.service.heard(states)
			}
		case call.Method == "channel.authorize" && call.ID != nil:
			var message Message
			answer := Decision{Code: "invalid_request"}
			known := json.Unmarshal(call.Params, &message) == nil && ours[message.BindingID]
			slots <- struct{}{}
			asking.Add(1)
			go func(id uint64) {
				defer func() { <-slots; asking.Done() }()
				if known {
					ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
					defer cancel()
					answer = g.service.Decide(ctx, message)
				}
				line, err := json.Marshal(gatewayAnswer{Version: "2.0", ID: id, Result: answer})
				if err != nil {
					return
				}
				writing.Lock()
				defer writing.Unlock()
				_, _ = in.Write(append(line, '\n'))
			}(*call.ID)
		}
	}
}

// heard keeps what the gateway says of its channels, for the status.
func (s *Service) heard(states map[string]string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.gateway = states
}
