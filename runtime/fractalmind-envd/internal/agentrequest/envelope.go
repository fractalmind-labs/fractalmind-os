// Package agentrequest carries one Agent's request to another Agent's Host and
// the answer back.
//
// The Host of the asking Agent proves itself to the Coordinator with its
// admitted key. That proof only opens the relay. What may be done is decided by
// the chain request, which the Host of the asked Agent checks for itself.
package agentrequest

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalmind-envd/internal/agentdirectory"
	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalmind-envd/internal/nodecommand"
	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalmind-envd/internal/wsauth"
)

const (
	KindList    = "list"
	KindSelect  = "select"
	KindDeliver = "deliver"

	MaxBody    = 64 << 10
	proofLife  = time.Minute
	maxPending = 4096
)

// Proof is a Host speaking for one of its own Agents to one Coordinator.
type Proof struct {
	Version         string `json:"version"`
	ChainIdentifier string `json:"chain_identifier"`
	OrganizationID  string `json:"organization_id"`
	BindingID       string `json:"binding_id"`
	HostAddress     string `json:"host_address"`
	AgentID         string `json:"agent_id"`
	Kind            string `json:"kind"`
	BodyHash        string `json:"body_hash"`
	Nonce           string `json:"nonce"`
	IssuedAtMS      int64  `json:"issued_at_ms"`
	Signature       string `json:"signature"`
}

// Packet keeps the body as text, so that the hashed bytes are the sent bytes.
type Packet struct {
	Proof Proof  `json:"proof"`
	Body  string `json:"body"`
}

// SelectBody asks for one Agent, by role or by name, never both.
type SelectBody struct {
	Role    string                   `json:"role,omitempty"`
	AgentID string                   `json:"agent_id,omitempty"`
	Action  string                   `json:"action"`
	Calls   nodecommand.Uint64String `json:"max_calls"`
}
type SelectReply struct {
	LinkID    string                   `json:"link_id"`
	Selection agentdirectory.Selection `json:"selection"`
}

// DeliverBody hands over the text of a request that is already on the chain.
type DeliverBody struct {
	RequestID string                       `json:"request_id"`
	Body      nodecommand.AgentRequestBody `json:"body"`
}

var canonicalID = regexp.MustCompile(`^0x[0-9a-f]{64}$`)
var nonceText = regexp.MustCompile(`^[0-9a-f]{32}$`)

func (p Proof) signingBytes() []byte {
	return []byte(strings.Join([]string{"FM-HOST-AGENT-REQUEST", "1", p.ChainIdentifier, p.OrganizationID, p.BindingID, p.HostAddress, p.AgentID, p.Kind, p.BodyHash, p.Nonce, strconv.FormatInt(p.IssuedAtMS, 10)}, ":"))
}

// Scope pins the Coordinator a proof is meant for.
type Scope struct{ ChainIdentifier, OrganizationID, BindingID string }

func bodyHash(body string) string {
	hash := sha256.Sum256([]byte(body))
	return hex.EncodeToString(hash[:])
}

// Seal signs one packet with the Host key.
func Seal(signer wsauth.Signer, scope Scope, agentID, kind string, body any, now time.Time) (Packet, error) {
	raw, err := json.Marshal(body)
	if err != nil {
		return Packet{}, err
	}
	nonce := make([]byte, 16)
	if _, err = rand.Read(nonce); err != nil {
		return Packet{}, err
	}
	p := Proof{Version: "1", ChainIdentifier: scope.ChainIdentifier, OrganizationID: scope.OrganizationID, BindingID: scope.BindingID, HostAddress: signer.Address(), AgentID: agentID, Kind: kind, BodyHash: bodyHash(string(raw)), Nonce: hex.EncodeToString(nonce), IssuedAtMS: now.UnixMilli()}
	p.Signature = "ed25519:" + hex.EncodeToString(signer.PublicKeyBytes()) + ":" + hex.EncodeToString(signer.Sign(p.signingBytes()))
	return Packet{Proof: p, Body: string(raw)}, nil
}

// Gate accepts each proof once.
type Gate struct {
	scope Scope
	now   func() time.Time
	mu    sync.Mutex
	seen  map[string]time.Time
}

func NewGate(scope Scope) (*Gate, error) {
	if scope.ChainIdentifier == "" || strings.Contains(scope.ChainIdentifier, ":") || !canonicalID.MatchString(scope.OrganizationID) || !canonicalID.MatchString(scope.BindingID) {
		return nil, fmt.Errorf("a pinned chain, organization and Coordinator binding are required")
	}
	return &Gate{scope: scope, now: time.Now, seen: map[string]time.Time{}}, nil
}

// Open verifies the packet and returns the signing key, so that the caller can
// prove on the chain that this key still belongs to an admitted Host.
func (g *Gate) Open(ctx context.Context, packet Packet, kind string) ([]byte, error) {
	p := packet.Proof
	now := g.now()
	if p.Version != "1" || p.ChainIdentifier != g.scope.ChainIdentifier || p.OrganizationID != g.scope.OrganizationID || p.BindingID != g.scope.BindingID || p.Kind != kind || !canonicalID.MatchString(p.HostAddress) || !canonicalID.MatchString(p.AgentID) || !nonceText.MatchString(p.Nonce) || len(packet.Body) > MaxBody || p.BodyHash != bodyHash(packet.Body) {
		return nil, fmt.Errorf("the proof is not for this request")
	}
	issued := time.UnixMilli(p.IssuedAtMS)
	if issued.After(now.Add(5*time.Second)) || now.Sub(issued) > proofLife {
		return nil, fmt.Errorf("the proof expired")
	}
	if err := (nodecommand.Ed25519Verifier{}).Verify(ctx, p.HostAddress, p.signingBytes(), p.Signature); err != nil {
		return nil, err
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	for nonce, until := range g.seen {
		if !until.After(now) {
			delete(g.seen, nonce)
		}
	}
	key := p.HostAddress + p.Nonce
	if _, used := g.seen[key]; used {
		return nil, fmt.Errorf("the proof was already used")
	}
	if len(g.seen) >= maxPending {
		return nil, fmt.Errorf("too many requests now")
	}
	g.seen[key] = issued.Add(proofLife + time.Second)
	public, err := hex.DecodeString(strings.Split(p.Signature, ":")[1])
	if err != nil || len(public) != 32 {
		return nil, fmt.Errorf("invalid Host key")
	}
	return public, nil
}

// Decode reads exactly one JSON value without unknown fields.
func Decode(data []byte, out any) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(out); err != nil {
		return err
	}
	if decoder.Decode(new(any)) != io.EOF {
		return fmt.Errorf("trailing data")
	}
	return nil
}
