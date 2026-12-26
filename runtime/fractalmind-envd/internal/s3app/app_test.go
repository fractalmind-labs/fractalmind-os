package s3app

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"golang.org/x/crypto/nacl/box"
)

func sample() (Config, request) {
	c := Config{Client: "0x" + strings.Repeat("a", 64), Store: "0x" + strings.Repeat("b", 64), Bucket: "sample", Prefix: "quant/"}
	q := request{Method: "PUT", URI: "/sample/quant/item", Body: []byte("synthetic-body"), Condition: "*", Date: "20250101T000000Z",
		Auth: "AWS4-HMAC-SHA256 Credential=example/20250101/us-east-1/s3/aws4_request, SignedHeaders=host;if-none-match;x-amz-content-sha256;x-amz-date, Signature=" + strings.Repeat("0", 64)}
	q.Hash = fmt.Sprintf("%x", sha256.Sum256(q.Body))
	return c, q
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestScopeAtStore(t *testing.T) {
	c, q := sample()
	if !q.allowed(c) {
		t.Fatal("valid request rejected")
	}
	deny := roundTrip(func(*http.Request) (*http.Response, error) { t.Fatal("contacted storage"); return nil, nil })
	for _, path := range []string{"/other/quant/item", "/sample/quantitative/x", "/sample/quant//x", "/sample/quant/..", "/sample/quant/%2E%2E", "/sample/quant/key?uploads", "http://example.org/"} {
		v := q
		v.URI = path
		if execute(t.Context(), c, v, deny).Status != 403 {
			t.Fatal(path)
		}
	}
	for _, change := range []func(*request){
		func(v *request) { v.Auth = strings.Replace(v.Auth, "if-none-match;", "", 1) },
		func(v *request) { v.Method = "DELETE" },
		func(v *request) { v.Condition = "" },
		func(v *request) {
			v.Body = make([]byte, MaxObject+1)
			v.Hash = fmt.Sprintf("%x", sha256.Sum256(v.Body))
		},
		func(v *request) { v.Hash = strings.Repeat("0", 64) },
	} {
		v := q
		change(&v)
		if v.allowed(c) {
			t.Fatal("invalid operation accepted")
		}
	}
	q.Method = "GET"
	q.Condition = ""
	q.Body = nil
	q.Hash = fmt.Sprintf("%x", sha256.Sum256(nil))
	q.Auth = strings.Replace(q.Auth, "if-none-match;", "", 1)
	for _, query := range []string{"list-type=2", "list-type=2&max-keys=101&prefix=quant%2F", "list-type=2&max-keys=1&prefix=quant%2F&prefix=other", "list-type=2&max-keys=1&prefix=quant%252F"} {
		q.URI = "/sample/?" + query
		if q.allowed(c) {
			t.Fatal(query)
		}
	}
}

func TestClientRejectsAmbiguousInput(t *testing.T) {
	c, q := sample()
	r := httptest.NewRequest("PUT", q.URI, bytes.NewReader(q.Body))
	r.Host = authority
	r.Header.Set("Authorization", q.Auth)
	r.Header.Set("X-Amz-Date", q.Date)
	r.Header.Set("X-Amz-Content-Sha256", q.Hash)
	r.Header.Set("If-None-Match", "*")
	for _, change := range []func(*http.Request){
		func(v *http.Request) { v.Header.Set("X-Amz-Copy-Source", "other") },
		func(v *http.Request) { v.Header.Add("Authorization", q.Auth) },
		func(v *http.Request) { v.Host = "example.org" },
		func(v *http.Request) { v.TransferEncoding = []string{"chunked"} },
		func(v *http.Request) { v.ContentLength++ },
	} {
		v := r.Clone(t.Context())
		v.Body = io.NopCloser(bytes.NewReader(q.Body))
		change(v)
		if _, ok := parse(v, c); ok {
			t.Fatal("ambiguous request accepted")
		}
	}
}

func TestReplayAndUncertainWrite(t *testing.T) {
	c, q := sample()
	pub1, key1, _ := box.GenerateKey(rand.Reader)
	pub2, key2, _ := box.GenerateKey(rand.Reader)
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	client := &App{cfg: c, ctx: ctx, local: *key1, remote: *pub2, incoming: make(chan []byte, 2)}
	client.cfg.Role = "client"
	store := &App{cfg: c, ctx: ctx, local: *key2, remote: *pub1, incoming: make(chan []byte, 2)}
	store.cfg.Role = "store"
	frames := make(chan []byte, 4)
	client.send = func(b []byte) error { frames <- b; store.Receive(b); return nil }
	store.send = func(b []byte) error { client.Receive(b); return nil }
	var writes atomic.Int32
	store.transport = roundTrip(func(*http.Request) (*http.Response, error) { writes.Add(1); return nil, errors.New("response lost") })
	go store.serveStore()
	if r, ok := client.exchange(ctx, q); !ok || r.Status != 502 {
		t.Fatal("lost response reported as success")
	}
	hello, old := <-frames, <-frames
	if bytes.Contains(old, q.Body) || bytes.Contains(old, []byte("Credential=")) {
		t.Fatal("plaintext in envelope")
	}
	corrupt := bytes.Clone(old)
	corrupt[28] ^= 1
	if _, valid := store.decode(corrupt); valid {
		t.Fatal("tampered packet")
	}
	if _, valid := client.decode(old); valid {
		t.Fatal("accepted reflected packet")
	}
	oldHello, _ := store.decode(hello)
	store.Receive(old)
	store.Receive(hello)
	challenge, ok := client.wait(ctx, oldHello.ID, "challenge")
	previous, _ := store.decode(old)
	if !ok || challenge.Challenge == previous.Challenge {
		t.Fatal("challenge reused")
	}
	store.Receive(old)
	// The valid operation following the replay is a synchronization barrier.
	client.transmit(packet{Kind: "request", ID: oldHello.ID, Challenge: challenge.Challenge, Request: &request{Method: "DELETE"}})
	out, ok := client.wait(ctx, oldHello.ID, "result")
	if !ok || out.Result == nil || out.Result.Status != 403 || writes.Load() != 1 {
		t.Fatal("write replayed or invalid request forwarded")
	}
}

func TestKeysAndPermissions(t *testing.T) {
	dir, _ := filepath.EvalSymlinks(t.TempDir())
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	c, _ := sample()
	c.Role = "store"
	c.PrivateKey = filepath.Join(dir, "store")
	pub, e := GenerateKey(c.PrivateKey)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = GenerateKey(c.PrivateKey); e == nil {
		t.Fatal("key overwritten")
	}
	c.PeerKey = pub
	if _, _, e = c.keys(c.Store); e == nil {
		t.Fatal("local key accepted as remote")
	}
	c.PeerKey, e = GenerateKey(filepath.Join(dir, "peer"))
	if e != nil {
		t.Fatal(e)
	}
	if _, _, e = c.keys(c.Store); e != nil {
		t.Fatal(e)
	}
	if _, _, e = c.keys(c.Client); e == nil {
		t.Fatal("wrong role")
	}
	if e = os.Chmod(c.PrivateKey, 0644); e != nil {
		t.Fatal(e)
	}
	if _, _, e = c.keys(c.Store); e == nil {
		t.Fatal("insecure key")
	}
}

func TestBusyAndDisconnect(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	a := &App{ctx: ctx, cancel: cancel, incoming: make(chan []byte, 2)}
	for range 4 {
		a.Receive(make([]byte, 40))
	}
	if len(a.incoming) != 2 {
		t.Fatal("queue is not bounded")
	}
	a.busy.Store(true)
	w := httptest.NewRecorder()
	a.ServeHTTP(w, httptest.NewRequest("GET", "/", nil))
	if w.Code != 503 {
		t.Fatal("second request accepted")
	}
	a.Close()
	if _, ok := a.wait(t.Context(), "id", "result"); ok {
		t.Fatal("delivered after disconnect")
	}
}

// Exercise transit delays deterministically without making CI depend on
// machine speed or waiting in real time for a challenge to expire.
func TestChallengeLifetimeAndReplacement(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c, q := sample()
		pc, kc, _ := box.GenerateKey(rand.Reader)
		ps, ks, _ := box.GenerateKey(rand.Reader)
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		client := &App{cfg: c, ctx: ctx, local: *kc, remote: *ps, incoming: make(chan []byte, 2)}
		client.cfg.Role = "client"
		store := &App{cfg: c, ctx: ctx, local: *ks, remote: *pc, incoming: make(chan []byte, 2)}
		store.cfg.Role = "store"
		client.send = func(b []byte) error { store.Receive(b); return nil }
		store.send = func(b []byte) error { client.Receive(b); return nil }
		writes := 0
		store.transport = roundTrip(func(*http.Request) (*http.Response, error) {
			writes++
			return &http.Response{StatusCode: 200, Body: http.NoBody}, nil
		})
		go store.serveStore()
		hello := func(id string) packet {
			t.Helper()
			client.transmit(packet{Kind: "hello", ID: id})
			deadline, stop := context.WithTimeout(ctx, time.Second)
			defer stop()
			p, ok := client.wait(deadline, id, "challenge")
			if !ok {
				t.Fatal("no fresh challenge")
			}
			return p
		}
		send := func(p packet) {
			t.Helper()
			if !client.transmit(packet{Kind: "request", ID: p.ID, Challenge: p.Challenge, Request: &q}) {
				t.Fatal("send")
			}
			synctest.Wait()
		}
		first := hello(randomID())
		stale := hello(randomID())
		send(first)
		if writes != 0 || len(client.incoming) != 0 {
			t.Fatal("different ID did not supersede pending challenge")
		}
		fresh := hello(stale.ID)
		if stale.Challenge == fresh.Challenge {
			t.Fatal("challenge reused")
		}
		send(stale)
		if writes != 0 || len(client.incoming) != 0 {
			t.Fatal("superseded challenge accepted")
		}
		// A malformed hello must not displace the valid challenge.
		client.transmit(packet{Kind: "hello", ID: randomID(), Request: &q})
		synctest.Wait()
		if len(client.incoming) != 0 {
			t.Fatal("invalid hello got a reply")
		}
		time.Sleep(9600 * time.Millisecond)
		send(fresh)
		if writes != 1 || len(client.incoming) != 1 {
			t.Fatal("delayed upload was dropped")
		}
		// Save an old result and deliver it while waiting for a different ID.
		late := <-client.incoming
		dead := hello(randomID())
		time.Sleep(12 * time.Second)
		send(dead)
		if writes != 1 || len(client.incoming) != 0 {
			t.Fatal("expired challenge accepted")
		}
		client.Receive(late)
		deadline, stop := context.WithTimeout(ctx, time.Second)
		defer stop()
		if _, ok := client.wait(deadline, dead.ID, "result"); ok {
			t.Fatal("late result completed a different request")
		}
	})
}
