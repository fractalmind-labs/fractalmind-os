// Package sponsor implements the built-in gas sponsorship service.
// In v3, this runs inside envd (no separate HTTP service).
// Worker nodes send SponsorRequest via WireGuard P2P;
// the sponsor node validates, builds a sponsored TX, co-signs, and returns.
package sponsor

import (
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"log"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/block-vision/sui-go-sdk/models"
	internalSui "github.com/fractalmind-labs/fractalmind-os/runtime/fractalmind-envd/internal/sui"
)

// chain is the part of the Sui client that the service uses.
type chain interface {
	SuiXGetCoins(context.Context, models.SuiXGetCoinsRequest) (models.PaginatedCoinsResponse, error)
	MoveCall(context.Context, models.MoveCallRequest) (models.TxnMetaData, error)
	TransferSui(context.Context, models.TransferSuiRequest) (models.TxnMetaData, error)
	SuiExecuteTransactionBlock(context.Context, models.SuiExecuteTransactionBlockRequest) (models.SuiTransactionBlockResponse, error)
	Close() error
}

// Service is the built-in sponsor service running inside envd. It also backs
// the standalone cmd/sponsor-service.
type Service struct {
	mu              sync.Mutex
	rpc             chain
	keypair         *internalSui.Keypair
	allowedPackages map[string]bool
	maxGasPerTx     uint64
	dailyGasLimit   uint64
	dailyGasUsed    uint64
	quotaDay        string // UTC day that dailyGasUsed belongs to
	usagePath       string
	now             func() time.Time

	statusMu sync.Mutex
	status   Status // the last answer, reused for statusTTL
}

// Config holds sponsor service configuration.
type Config struct {
	SUI_RPC         string
	OrgWalletPath   string
	AllowedPackages []string
	MaxGasPerTx     uint64
	DailyGasLimit   uint64
	// UsagePath keeps the used quota across restarts. Empty keeps it in memory.
	UsagePath string
}

// NewService creates a built-in sponsor service.
func NewService(cfg Config) (*Service, error) {
	kp, err := internalSui.LoadOrGenerateKeypair(cfg.OrgWalletPath)
	if err != nil {
		return nil, fmt.Errorf("load org wallet keypair: %w", err)
	}

	rpc, err := internalSui.NewGRPCClient(cfg.SUI_RPC, "")
	if err != nil {
		return nil, err
	}

	allowed := make(map[string]bool)
	for _, pkg := range cfg.AllowedPackages {
		allowed[strings.ToLower(pkg)] = true
	}

	maxGas := cfg.MaxGasPerTx
	if maxGas == 0 {
		maxGas = 10_000_000 // 0.01 SUI
	}
	dailyLimit := cfg.DailyGasLimit
	if dailyLimit == 0 {
		dailyLimit = 100_000_000 // 0.1 SUI
	}

	log.Printf("[sponsor] service initialized (address=%s, packages=%d, max_gas=%d, daily_limit=%d)",
		kp.Address(), len(allowed), maxGas, dailyLimit)

	s := &Service{
		rpc:             rpc,
		keypair:         kp,
		allowedPackages: allowed,
		maxGasPerTx:     maxGas,
		dailyGasLimit:   dailyLimit,
		usagePath:       cfg.UsagePath,
	}
	if err := s.loadUsage(); err != nil {
		rpc.Close()
		return nil, err
	}
	return s, nil
}

// HandleRequest processes a sponsorship request from a worker node.
// This is the core logic migrated from cmd/sponsor-service.
func (s *Service) HandleRequest(ctx context.Context, req internalSui.SponsorRequest) (*internalSui.SponsorResponse, error) {
	// Validate required fields
	if req.Sender == "" || req.Module == "" || req.Function == "" {
		return nil, refuse(CodeInvalidRequest, "sender, module, function are required")
	}

	// Validate package whitelist
	if !s.isPackageAllowed(req.PackageID) {
		return nil, refuse(CodeNotAllowed, "package %s not whitelisted", req.PackageID)
	}

	day, err := s.reserve()
	if err != nil {
		return nil, err
	}
	resp, err := s.sponsor(ctx, req)
	if err != nil {
		// Nothing was signed, so nothing can be spent.
		s.release(day)
		return nil, err
	}
	return resp, nil
}

func (s *Service) sponsor(ctx context.Context, req internalSui.SponsorRequest) (*internalSui.SponsorResponse, error) {
	log.Printf("[sponsor] sponsoring %s::%s for sender %s", req.Module, req.Function, truncate(req.Sender, 10))

	// Find a gas coin owned by the sponsor
	gasCoinID, err := s.findGasCoin(ctx, s.maxGasPerTx)
	if err != nil {
		return nil, err
	}

	// Build TX with sender=worker, gas=sponsor's coin
	gasBudget := fmt.Sprintf("%d", s.maxGasPerTx)
	txn, err := s.rpc.MoveCall(ctx, models.MoveCallRequest{
		Signer:          req.Sender,
		PackageObjectId: req.PackageID,
		Module:          req.Module,
		Function:        req.Function,
		TypeArguments:   req.TypeArgs,
		Arguments:       req.Args,
		Gas:             &gasCoinID,
		GasBudget:       gasBudget,
	})
	if err != nil {
		// A refused call and an unreachable node both end here.
		return nil, refuse(CodeNotBuilt, "build tx: %v", err)
	}

	// Sign with sponsor's keypair
	signed := txn.SignSerializedSigWith(ed25519.PrivateKey(s.keypair.Private))

	log.Printf("[sponsor] sponsored %s::%s for %s (gas_coin=%s)",
		req.Module, req.Function, truncate(req.Sender, 10), truncate(gasCoinID, 10))

	return &internalSui.SponsorResponse{
		TxBytes:          signed.TxBytes,
		SponsorSignature: signed.Signature,
	}, nil
}

// Address returns the sponsor wallet address.
func (s *Service) Address() string {
	return s.keypair.Address()
}

// TransferGas sends SUI from the sponsor wallet to the given recipient.
// Used to fund worker nodes so they can pay their own gas.
func (s *Service) TransferGas(ctx context.Context, recipient string, amount uint64) error {
	gasCoinID, err := s.findGasCoin(ctx, amount+10_000_000)
	if err != nil {
		return fmt.Errorf("find gas coin: %w", err)
	}

	txn, err := s.rpc.TransferSui(ctx, models.TransferSuiRequest{
		Signer:      s.keypair.Address(),
		SuiObjectId: gasCoinID,
		GasBudget:   "10000000",
		Recipient:   recipient,
		Amount:      fmt.Sprintf("%d", amount),
	})
	if err != nil {
		return fmt.Errorf("build transfer: %w", err)
	}

	signed := txn.SignSerializedSigWith(ed25519.PrivateKey(s.keypair.Private))
	_, err = s.rpc.SuiExecuteTransactionBlock(ctx, models.SuiExecuteTransactionBlockRequest{
		TxBytes:     signed.TxBytes,
		Signature:   []string{signed.Signature},
		Options:     models.SuiTransactionBlockOptions{ShowEffects: true},
		RequestType: "WaitForLocalExecution",
	})
	if err != nil {
		return fmt.Errorf("execute transfer: %w", err)
	}

	log.Printf("[sponsor] transferred %d MIST to %s", amount, truncate(recipient, 10))
	return nil
}

// DailyUsage returns the current daily gas usage.
func (s *Service) DailyUsage() (used, limit uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.resetDailyIfNeeded()
	return s.dailyGasUsed, s.dailyGasLimit
}

func (s *Service) isPackageAllowed(packageID string) bool {
	if len(s.allowedPackages) == 0 {
		return true // no whitelist = allow all
	}
	return s.allowedPackages[strings.ToLower(packageID)]
}

// findGasCoin returns a coin that can pay need on its own. Gas is paid with
// one coin, so several small ones do not add up.
func (s *Service) findGasCoin(ctx context.Context, need uint64) (string, error) {
	best, total, err := s.coins(ctx)
	if err != nil {
		return "", refuse(CodeChainUnavailable, "get coins: %v", err)
	}
	if best.balance < need {
		return "", refuse(CodeNoFunds, "no coin of %s covers %d MIST (total %d)", s.keypair.Address(), need, total)
	}
	return best.id, nil
}

type gasCoin struct {
	id      string
	balance uint64
}

// coins reads the sponsor's largest SUI coin and the total over its coins.
func (s *Service) coins(ctx context.Context) (best gasCoin, total uint64, err error) {
	var cursor any
	for page := 0; page < 10; page++ {
		resp, err := s.rpc.SuiXGetCoins(ctx, models.SuiXGetCoinsRequest{
			Owner:    s.keypair.Address(),
			CoinType: "0x2::sui::SUI",
			Cursor:   cursor,
			Limit:    50,
		})
		if err != nil {
			return gasCoin{}, 0, err
		}
		for _, coin := range resp.Data {
			balance, err := strconv.ParseUint(coin.Balance, 10, 64)
			if err != nil {
				return gasCoin{}, 0, errors.New("invalid coin balance")
			}
			total += balance
			if best.id == "" || balance > best.balance {
				best = gasCoin{coin.CoinObjectId, balance}
			}
		}
		if !resp.HasNextPage || resp.NextCursor == "" {
			break
		}
		cursor = resp.NextCursor
	}
	return best, total, nil
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}

// Close releases the gRPC connection.
func (s *Service) Close() error { return s.rpc.Close() }
