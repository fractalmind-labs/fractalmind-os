package channelhost_test

import (
	"bufio"
	"context"
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalmind-envd/internal/channelhost"
	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalmind-envd/internal/nodecommand"
	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalmind-envd/internal/sui"
)

type liveKeys struct{ seed, secret []byte }

func (k liveKeys) SigningPrivate() (ed25519.PrivateKey, error) {
	return ed25519.NewKeyFromSeed(k.seed), nil
}
func (k liveKeys) EncryptionSecret(context.Context) ([]byte, error) {
	return append([]byte(nil), k.secret...), nil
}

// TestChannelHostLive is one Host of apps/fractalmind-app/scripts/channels-localnet.ts:
// it reads the real chain and answers one JSON line with another. The keys in
// its input were made for that run on a local chain.
func TestChannelHostLive(t *testing.T) {
	raw := os.Getenv("FM_CHANNEL_HOST_LIVE")
	if raw == "" {
		t.Skip("requires isolated localnet acceptance input")
	}
	var input struct{ RPC, PackageID, CollaborationID, DirectoryID, OrganizationID, Address, Seed, Secret, Dir string }
	if err := json.Unmarshal([]byte(raw), &input); err != nil {
		t.Fatal(err)
	}
	client, err := sui.NewGRPCClient(input.RPC, "")
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	reader, err := nodecommand.NewChainAuthorityResolver(client, input.PackageID)
	if err != nil {
		t.Fatal(err)
	}
	if err = reader.WithChannels(input.CollaborationID, input.DirectoryID); err != nil {
		t.Fatal(err)
	}
	seed, _ := hex.DecodeString(input.Seed)
	secret, _ := hex.DecodeString(input.Secret)
	service, err := channelhost.New(input.OrganizationID, input.Address, reader, liveKeys{seed, secret}, input.Dir)
	if err != nil {
		t.Fatal(err)
	}
	lines := bufio.NewScanner(os.Stdin)
	lines.Buffer(nil, 1<<20)
	for lines.Scan() {
		var call struct {
			Handle json.RawMessage      `json:"handle"`
			Decide *channelhost.Message `json:"decide"`
		}
		if err := json.Unmarshal(lines.Bytes(), &call); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		var answer any
		switch {
		case call.Decide != nil:
			answer = service.Decide(ctx, *call.Decide)
		case call.Handle != nil:
			answer = service.Handle(ctx, call.Handle)
		default:
			if err := service.Refresh(ctx); err != nil {
				t.Fatal(err)
			}
			answer = map[string]int{"active": len(service.Active())}
		}
		cancel()
		out, err := json.Marshal(answer)
		if err != nil {
			t.Fatal(err)
		}
		fmt.Printf("@@%s\n", out)
	}
}
