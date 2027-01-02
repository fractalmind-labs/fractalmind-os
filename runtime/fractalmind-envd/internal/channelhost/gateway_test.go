package channelhost

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"log"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatal("never: " + what)
}

type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}
func (l *lockedBuffer) String() string { l.mu.Lock(); defer l.mu.Unlock(); return l.b.String() }

func capture(t *testing.T) *lockedBuffer {
	logs := &lockedBuffer{}
	log.SetOutput(logs)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	return logs
}

// run starts the gateway and returns a function that stops it and waits.
func run(t *testing.T, g *Gateway) func() {
	t.Helper()
	g.restart = 20 * time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); g.Run(ctx) }()
	stop := sync.OnceFunc(func() { cancel(); <-done })
	t.Cleanup(stop)
	return stop
}
func (f *fixture) state() string { return f.handle(`{"op":"status"}`).Channels[0].State }

// TestGatewayHelperProcess is the gateway of the next test: it notes what it
// was given and asks one question.
func TestGatewayHelperProcess(t *testing.T) {
	notes := os.Getenv("GATEWAY_HELPER_NOTES")
	if notes == "" {
		return
	}
	note := func(text string) {
		file, _ := os.OpenFile(notes, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
		fmt.Fprintln(file, text)
		file.Close()
	}
	in := bufio.NewReader(os.Stdin)
	line, _ := in.ReadString('\n')
	note("hello " + strings.TrimSpace(line))
	var hello struct {
		Channels []struct {
			BindingID string `json:"binding_id"`
		} `json:"channels"`
	}
	_ = json.Unmarshal([]byte(line), &hello)
	binding := hello.Channels[0].BindingID
	fmt.Printf(`{"jsonrpc":"2.0","method":"channel.state","params":{"binding_id":%q,"state":"running"}}`+"\n", binding)
	fmt.Println("noise from a library")
	fmt.Printf(`{"jsonrpc":"2.0","id":7,"method":"channel.authorize","params":{"binding_id":"0x0","account":"42","private":true,"action":"converse","text":"x"}}` + "\n")
	line, _ = in.ReadString('\n')
	note("other " + strings.TrimSpace(line))
	fmt.Printf(`{"jsonrpc":"2.0","id":8,"method":"channel.authorize","params":{"binding_id":%q,"account":"42","private":true,"action":"converse","text":"x"}}`+"\n", binding)
	line, _ = in.ReadString('\n')
	note("answer " + strings.TrimSpace(line))
	_, _ = io.Copy(io.Discard, in)
	note("end")
	os.Exit(0)
}

func TestTheGatewayRunsWhatTheChainSays(t *testing.T) {
	logs := capture(t)
	f := newFixture(t)
	f.linked("converse")
	notes := filepath.Join(t.TempDir(), "notes")
	t.Setenv("GATEWAY_HELPER_NOTES", notes)
	// The gateway's own arguments follow, so the command is a script.
	script := filepath.Join(t.TempDir(), "fractalbot")
	if err := os.WriteFile(script, []byte("#!/bin/sh\necho \"args $*\" >> \"$GATEWAY_HELPER_NOTES\"\nexec '"+os.Args[0]+"' -test.run='^TestGatewayHelperProcess$'\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS == "windows" {
		t.Skip("needs a shell")
	}
	g, err := NewGateway(f.s, script, "/etc/fractalbot.yaml")
	if err != nil {
		t.Fatal(err)
	}
	read := func() string { raw, _ := os.ReadFile(notes); return string(raw) }
	stop := run(t, g)
	time.Sleep(50 * time.Millisecond)
	if read() != "" {
		t.Fatal("a gateway runs without a channel")
	}
	f.deliver()
	eventually(t, "the gateway runs", func() bool { return strings.Contains(read(), "answer ") && f.state() == "running" })
	got := read()
	for _, want := range []string{"args --config /etc/fractalbot.yaml hosted\n", `hello {"version":1,"channels":[{"binding_id":"` + f.v.Binding + `","kind":"telegram","credentials":{"bot_token":"` + token + `"}}]}`, `other {"jsonrpc":"2.0","id":7,"result":{"allowed":false,"code":"invalid_request"}}`, `answer {"jsonrpc":"2.0","id":8,"result":{"allowed":true,`} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in\n%s", want, got)
		}
	}
	// Linking someone is no reason to interrupt the others.
	f.chain.channels[0].Accounts["another"] = f.chain.channels[0].Accounts[f.v.AccountTag]
	f.state()
	time.Sleep(100 * time.Millisecond)
	if strings.Count(read(), "hello ") != 1 {
		t.Fatal("the gateway was restarted for an account")
	}
	f.chain.channels[0].Enabled = false
	f.state()
	eventually(t, "a channel that is off stops its gateway", func() bool { return f.state() == "off" && strings.Contains(logs.String(), "] stopped") })
	f.chain.channels[0].Enabled = true
	f.state()
	eventually(t, "it runs again", func() bool { return strings.Count(read(), "hello ") == 2 })
	// The Host loses the channel.
	f.chain.channels = nil
	f.handle(`{"op":"status"}`)
	eventually(t, "a channel that moved away stops its gateway", func() bool { return strings.Count(logs.String(), "] stopped") == 2 })
	stop()
	if strings.Contains(logs.String(), token) {
		t.Fatal("the token is in the log")
	}
}

func TestAGatewayNeedsFullPaths(t *testing.T) {
	for _, pair := range [][2]string{{"fractalbot", "/a"}, {"/a", ""}, {"", "/a"}} {
		if _, err := NewGateway(nil, pair[0], pair[1]); err == nil {
			t.Fatal(pair)
		}
	}
}

// telegram is api.telegram.org as the gateway sees it, behind a local proxy.
// Nothing of this test leaves the computer.
type telegram struct {
	mu      sync.Mutex
	updates []string
	sent    []string
	polled  int
}

func (tg *telegram) say(account int, text string) {
	tg.mu.Lock()
	defer tg.mu.Unlock()
	id := len(tg.updates) + 1
	tg.updates = append(tg.updates, fmt.Sprintf(`{"update_id":%d,"message":{"message_id":%d,"text":%q,"from":{"id":%d,"username":"someone"},"chat":{"id":%d,"type":"private"}}}`, id, id, text, account, account))
}
func (tg *telegram) answers() []string {
	tg.mu.Lock()
	defer tg.mu.Unlock()
	return append([]string(nil), tg.sent...)
}
func (tg *telegram) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	tg.mu.Lock()
	defer tg.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	if !strings.HasPrefix(r.URL.Path, "/bot"+token+"/") {
		http.Error(w, `{"ok":false}`, http.StatusUnauthorized)
		return
	}
	switch filepath.Base(r.URL.Path) {
	case "getUpdates":
		tg.polled++
		var request struct {
			Offset int `json:"offset"`
		}
		_ = json.Unmarshal(body, &request)
		if request.Offset == 0 {
			_, _ = fmt.Sscan(r.URL.Query().Get("offset"), &request.Offset)
		}
		from := max(request.Offset-1, 0)
		if from >= len(tg.updates) {
			fmt.Fprint(w, `{"ok":true,"result":[]}`)
			return
		}
		fmt.Fprintf(w, `{"ok":true,"result":[%s]}`, strings.Join(tg.updates[from:], ","))
	case "sendMessage":
		var message struct {
			ChatID int64  `json:"chat_id"`
			Text   string `json:"text"`
		}
		_ = json.Unmarshal(body, &message)
		tg.sent = append(tg.sent, fmt.Sprintf("%d: %s", message.ChatID, message.Text))
		fmt.Fprint(w, `{"ok":true,"result":{"message_id":1}}`)
	default:
		fmt.Fprint(w, `{"ok":true,"result":true}`)
	}
}

// reachable puts tg where the child process looks for Telegram.
func reachable(t *testing.T, tg *telegram) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "test"}, DNSNames: []string{"api.telegram.org"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	site := httptest.NewUnstartedServer(tg)
	site.TLS = &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}}
	site.StartTLS()
	t.Cleanup(site.Close)
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodConnect || r.Host != "api.telegram.org:443" {
			t.Errorf("the gateway wants to reach %s", r.Host)
			http.Error(w, "no", http.StatusForbidden)
			return
		}
		far, err := net.Dial("tcp", site.Listener.Addr().String())
		if err != nil {
			http.Error(w, "no", http.StatusBadGateway)
			return
		}
		defer far.Close()
		near, buffered, err := w.(http.Hijacker).Hijack()
		if err != nil {
			return
		}
		defer near.Close()
		fmt.Fprint(near, "HTTP/1.1 200 OK\r\n\r\n")
		go func() { _, _ = io.Copy(far, buffered); far.Close() }()
		_, _ = io.Copy(near, far)
	}))
	t.Cleanup(proxy.Close)
	roots := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(roots, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SSL_CERT_FILE", roots)
	t.Setenv("SSL_CERT_DIR", t.TempDir())
	for _, name := range []string{"HTTPS_PROXY", "https_proxy"} {
		t.Setenv(name, proxy.URL)
	}
	for _, name := range []string{"NO_PROXY", "no_proxy"} {
		t.Setenv(name, "")
	}
}

// TestWithTheRealGateway runs a built fractalbot, named in FRACTALBOT_BINARY,
// against a stand-in for Telegram.
func TestWithTheRealGateway(t *testing.T) {
	binary := os.Getenv("FRACTALBOT_BINARY")
	if binary == "" || runtime.GOOS != "linux" {
		t.Skip("FRACTALBOT_BINARY is not set")
	}
	logs := capture(t)
	// The child writes to this process's standard error.
	real := os.Stderr
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stderr = writer
	copied := make(chan struct{})
	go func() { defer close(copied); _, _ = io.Copy(logs, reader) }()
	restore := sync.OnceFunc(func() { os.Stderr = real; writer.Close(); <-copied })
	t.Cleanup(restore)

	tg := &telegram{}
	reachable(t, tg)
	f := newFixture(t)
	f.linked("read", "converse")
	home, err := os.MkdirTemp("", "fb")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(home) })
	config := filepath.Join(home, "config.yaml")
	if err = os.WriteFile(config, []byte("version: 2\ndataDir: "+home+"/data\nhosted: {}\nagents:\n  ops: {workspace: "+home+", runtime: agentManager}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	g, err := NewGateway(f.s, binary, config)
	if err != nil {
		t.Fatal(err)
	}
	stop := run(t, g)
	f.deliver()
	eventually(t, "the real gateway says that it runs", func() bool { return f.state() == "running" })

	code := f.v.Code
	f.handle(`{"op":"link","binding_id":%q,"human_id":%q,"code_hash":%q,"expires_at_ms":"1700000300000"}`, f.v.Binding, f.v.Human, f.v.CodeHash)
	for _, step := range []struct {
		account    int
		text, want string
	}{
		{43, "hello", "This chat account is not linked"},
		{43, "/whoami", "This chat account is not linked"},
		{43, code, "The code arrived"},
		{42, "/help", "/agents"},
		{42, "/use ops", "not available here"},
	} {
		before := len(tg.answers())
		tg.say(step.account, step.text)
		eventually(t, step.text+" is answered with "+step.want, func() bool {
			for _, answer := range tg.answers()[before:] {
				if strings.HasPrefix(answer, fmt.Sprintf("%d: ", step.account)) && strings.Contains(answer, step.want) {
					return true
				}
			}
			return false
		})
	}
	if r := f.handle(`{"op":"link","binding_id":%q,"human_id":%q,"code_hash":%q,"expires_at_ms":"1700000300000"}`, f.v.Binding, f.v.Human, f.v.CodeHash); r.Proof == nil {
		t.Fatal("the code reached no proof")
	}
	// The Host is replaced: its gateway must not go on receiving.
	f.chain.channels = nil
	f.handle(`{"op":"status"}`)
	eventually(t, "the gateway stops", func() bool { return strings.Contains(logs.String(), "fractalbot] stopped") })
	tg.mu.Lock()
	polled := tg.polled
	tg.mu.Unlock()
	time.Sleep(1500 * time.Millisecond)
	tg.mu.Lock()
	if tg.polled != polled {
		t.Error("it still asks Telegram for messages")
	}
	tg.mu.Unlock()
	stop()
	restore()
	secret := strings.SplitN(token, ":", 2)[1]
	if strings.Contains(logs.String(), secret) {
		t.Fatal("the token is in the log")
	}
	for _, dir := range []string{home, f.dir} {
		_ = filepath.WalkDir(dir, func(path string, entry os.DirEntry, err error) error {
			if err == nil && entry.Type().IsRegular() {
				if raw, _ := os.ReadFile(path); bytes.Contains(raw, []byte(secret)) {
					t.Errorf("the token is on disk in %s", path)
				}
			}
			return nil
		})
	}
	if t.Failed() {
		t.Log(logs.String())
	}
}
