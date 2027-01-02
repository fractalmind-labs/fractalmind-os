package sponsor

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/block-vision/sui-go-sdk/models"
	internalSui "github.com/fractalmind-labs/fractalmind-os/runtime/fractalmind-envd/internal/sui"
)

type fakeChain struct {
	mu       sync.Mutex
	pages    [][]string // balances
	err      error
	buildErr error
	reads    int
	gas      string
}

func (f *fakeChain) SuiXGetCoins(_ context.Context, req models.SuiXGetCoinsRequest) (models.PaginatedCoinsResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reads++
	if f.err != nil {
		return models.PaginatedCoinsResponse{}, f.err
	}
	page := 0
	if cursor, _ := req.Cursor.(string); cursor != "" {
		page = len(cursor)
	}
	var out models.PaginatedCoinsResponse
	if page < len(f.pages) {
		for _, balance := range f.pages[page] {
			out.Data = append(out.Data, models.CoinData{CoinObjectId: "0xc01n" + balance, Balance: balance})
		}
	}
	if page+1 < len(f.pages) {
		out.HasNextPage, out.NextCursor = true, strings.Repeat("x", page+1)
	}
	return out, nil
}

func (f *fakeChain) MoveCall(_ context.Context, req models.MoveCallRequest) (models.TxnMetaData, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.gas = *req.Gas
	return models.TxnMetaData{TxBytes: base64.StdEncoding.EncodeToString([]byte("tx"))}, f.buildErr
}

func (f *fakeChain) TransferSui(context.Context, models.TransferSuiRequest) (models.TxnMetaData, error) {
	return models.TxnMetaData{}, errors.New("unused")
}

func (f *fakeChain) SuiExecuteTransactionBlock(context.Context, models.SuiExecuteTransactionBlockRequest) (models.SuiTransactionBlockResponse, error) {
	return models.SuiTransactionBlockResponse{}, errors.New("unused")
}
func (f *fakeChain) Close() error { return nil }

func testService(t *testing.T, chain chain, clock *time.Time) *Service {
	t.Helper()
	keypair, err := internalSui.LoadOrGenerateKeypair(filepath.Join(t.TempDir(), "sponsor.key"))
	if err != nil {
		t.Fatal(err)
	}
	return &Service{
		rpc: chain, keypair: keypair, allowedPackages: map[string]bool{"0xabc": true},
		maxGasPerTx: 10, dailyGasLimit: 25, now: func() time.Time { return *clock },
	}
}

var call = internalSui.SponsorRequest{Sender: "0x1234567890ab", PackageID: "0xabc", Module: "peer", Function: "register_peer"}

func TestStatusStates(t *testing.T) {
	now := time.Date(2027, 1, 2, 23, 0, 0, 0, time.UTC)
	for name, test := range map[string]struct {
		chain *fakeChain
		used  uint64
		want  State
	}{
		"ready":                   {&fakeChain{pages: [][]string{{"4"}, {"50"}}}, 0, StateReady},
		"quota used":              {&fakeChain{pages: [][]string{{"50"}}}, 20, StateQuotaExhausted},
		"no coins":                {&fakeChain{}, 0, StateNoFunds},
		"only small coins":        {&fakeChain{pages: [][]string{{"9", "9"}}}, 0, StateNoFunds},
		"empty wallet goes first": {&fakeChain{}, 25, StateNoFunds},
		"node unreachable":        {&fakeChain{err: errors.New("down")}, 0, StateUnknown},
	} {
		t.Run(name, func(t *testing.T) {
			s := testService(t, test.chain, &now)
			s.quotaDay, s.dailyGasUsed = "2027-01-02", test.used
			got := s.Status(context.Background())
			if got.State != test.want || got.Schema != StatusSchema || got.Address != s.Address() {
				t.Fatalf("%+v", got)
			}
			if (got.Balance == "") != (test.want == StateUnknown) {
				t.Errorf("balance %q with state %s", got.Balance, got.State)
			}
			if got.ResetsAtMS != time.Date(2027, 1, 3, 0, 0, 0, 0, time.UTC).UnixMilli() {
				t.Errorf("resets at %d", got.ResetsAtMS)
			}
		})
	}
}

func TestStatusReadsTheChainOnceInAWhile(t *testing.T) {
	now := time.Date(2027, 1, 2, 10, 0, 0, 0, time.UTC)
	chain := &fakeChain{pages: [][]string{{"50"}}}
	s := testService(t, chain, &now)
	for range 20 {
		s.Status(context.Background())
	}
	if chain.reads != 1 {
		t.Fatalf("%d reads", chain.reads)
	}
	// The quota does not wait for the next read.
	for range 2 {
		if _, err := s.HandleRequest(context.Background(), call); err != nil {
			t.Fatal(err)
		}
	}
	if got := s.Status(context.Background()); got.State != StateQuotaExhausted || got.DailyUsed != "20" || got.DailyLeft != "5" {
		t.Fatalf("%+v", got)
	}
	now = now.Add(statusTTL)
	before := chain.reads
	s.Status(context.Background())
	if chain.reads != before+1 {
		t.Error("an old answer was not refreshed")
	}
}

func TestQuota(t *testing.T) {
	now := time.Date(2026, 12, 31, 23, 59, 0, 0, time.UTC)
	chain := &fakeChain{pages: [][]string{{"12", "50"}}}
	s := testService(t, chain, &now)
	s.usagePath = filepath.Join(t.TempDir(), "state", "usage.json")

	// A request that was never signed costs nothing.
	chain.buildErr = errors.New("abort")
	if _, err := s.HandleRequest(context.Background(), call); CodeOf(err) != CodeNotBuilt {
		t.Fatal(err)
	}
	if used, _ := s.DailyUsage(); used != 0 {
		t.Fatalf("used %d", used)
	}
	chain.buildErr = nil

	// Parallel requests cannot pass the limit together.
	var wait sync.WaitGroup
	errs := make([]error, 10)
	for i := range errs {
		wait.Add(1)
		go func() { defer wait.Done(); _, errs[i] = s.HandleRequest(context.Background(), call) }()
	}
	wait.Wait()
	signed := 0
	for _, err := range errs {
		if err == nil {
			signed++
		} else if CodeOf(err) != CodeQuotaExhausted {
			t.Error(err)
		}
	}
	if signed != 2 || chain.gas != "0xc01n50" {
		t.Fatalf("signed %d with %s", signed, chain.gas)
	}

	// A restart keeps the count, the next UTC day clears it, and a clock that
	// steps back does not.
	restarted := testService(t, chain, &now)
	restarted.usagePath = s.usagePath
	if err := restarted.loadUsage(); err != nil {
		t.Fatal(err)
	}
	if used, _ := restarted.DailyUsage(); used != 20 {
		t.Fatalf("after a restart: %d", used)
	}
	now = now.Add(2 * time.Minute)
	if used, _ := restarted.DailyUsage(); used != 0 {
		t.Fatalf("next day: %d", used)
	}
	if _, err := restarted.HandleRequest(context.Background(), call); err != nil {
		t.Fatal(err)
	}
	now = now.Add(-2 * time.Minute)
	if used, _ := restarted.DailyUsage(); used != 10 {
		t.Fatalf("clock back: %d", used)
	}
}

func TestQuotaThatCannotBeSavedSignsNothing(t *testing.T) {
	now := time.Now()
	s := testService(t, &fakeChain{pages: [][]string{{"50"}}}, &now)
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	s.usagePath = filepath.Join(file, "usage.json")
	if _, err := s.HandleRequest(context.Background(), call); err == nil {
		t.Fatal("signed without a saved quota")
	}
	if used, _ := s.DailyUsage(); used != 0 {
		t.Errorf("used %d", used)
	}
	s.usagePath = file
	if err := s.loadUsage(); err == nil {
		t.Error("a damaged quota file must stop the start")
	}
}

func TestHTTP(t *testing.T) {
	now := time.Now()
	chain := &fakeChain{pages: [][]string{{"50"}}}
	s := testService(t, chain, &now)
	server := httptest.NewServer(s.Handler())
	defer server.Close()

	resp, err := http.Get(server.URL + "/status")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var status Status
	if err := json.NewDecoder(resp.Body).Decode(&status); err != nil || status.State != StateReady {
		t.Fatalf("%+v %v", status, err)
	}
	if resp.Header.Get("Access-Control-Allow-Origin") != "*" {
		t.Error("the App cannot read the status")
	}

	client := internalSui.NewSponsorClient(server.URL + "/sponsor")
	if _, err := client.RequestSponsorship(context.Background(), call); err != nil {
		t.Fatal(err)
	}
	for body, want := range map[string]struct {
		status int
		code   string
	}{
		`{`: {400, CodeInvalidRequest},
		`{"sender":"0x1","module":"m","function":"f","package_id":"0x9"}`:                {403, CodeNotAllowed},
		`{"sender":"0x1","module":"m","function":"f","package_id":"0xabc","args":["1"]}`: {503, CodeNoFunds},
	} {
		chain.pages = nil
		resp, err := http.Post(server.URL+"/sponsor", "application/json", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		var got internalSui.SponsorErrorResponse
		_ = json.NewDecoder(resp.Body).Decode(&got)
		resp.Body.Close()
		if resp.StatusCode != want.status || got.Code != want.code {
			t.Errorf("%s: %d %+v", body, resp.StatusCode, got)
		}
		if resp.Header.Get("Access-Control-Allow-Origin") != "" {
			t.Error("another origin can ask for signatures")
		}
	}
}
