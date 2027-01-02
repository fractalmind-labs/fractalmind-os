package coordinator

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalmind-envd/internal/heartbeat"
	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalmind-envd/internal/ws"
	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalmind-envd/internal/wsauth"
	"github.com/gorilla/websocket"
)

func TestHostObservationRequiresCurrentConnectionAndSingleSequence(t *testing.T) {
	for _, mode := range []string{"valid", "replayed", "wrong session", "wrong key", "revoked authority", "unsigned heartbeat", "missing registration", "invalid signature"} {
		t.Run(mode, func(t *testing.T) {
			m := NewManager(time.Second)
			signer := newEdSigner(t)
			conn := &nodeConn{address: signer.Address(), public: signer.PublicKeyBytes(), sessionNonce: strings.Repeat("a", 64)}
			m.SetHostObservationAuthority(func(context.Context, heartbeat.Signed, []byte) error {
				if mode == "revoked authority" {
					return fmt.Errorf("revoked")
				}
				return nil
			})
			m.nodes[conn.address] = &connectedNode{nodeSnapshot: nodeSnapshot{ID: conn.address, HostID: conn.address}, conn: conn}
			full := func(v string) string { return "0x" + strings.Repeat(v, 64) }
			payload := heartbeat.NewPayload(conn.address, "actual-host", nil, time.Now())
			signed, err := heartbeat.Sign(signer, heartbeat.Scope{ChainIdentifier: "TestChain", OrganizationID: full("1"), MembershipID: full("2"), MembershipVersion: "1", BindingID: full("3"), BindingVersion: "1", HostAddress: conn.address}, conn.sessionNonce, 1, payload.Timestamp.UnixMilli()+60_000, payload)
			if err != nil {
				t.Fatal(err)
			}
			typ := "host_observation"
			switch mode {
			case "wrong session":
				conn.sessionNonce = strings.Repeat("b", 64)
			case "wrong key":
				conn.public = newEdSigner(t).pub
			case "unsigned heartbeat":
				typ = "heartbeat"
			case "missing registration":
				delete(m.nodes, conn.address)
			case "invalid signature":
				signed.Signature = strings.Repeat("0", 128)
			}
			raw, _ := json.Marshal(signed)
			if typ == "heartbeat" {
				raw, _ = json.Marshal(payload)
			}
			message := ws.Message{Type: typ, Payload: raw}
			_, err = m.handleMessage(conn.address, conn, message)
			if mode == "valid" || mode == "replayed" {
				if err != nil {
					t.Fatal(err)
				}
				got, ok := m.FindNode(conn.address)
				if !ok || got.HostObservation == nil || got.HostObservation.Signature != signed.Signature || got.LastHeartbeat == nil {
					t.Fatal("original Host evidence not retained")
				}
				got.HostObservation.Signature = "mutated"
				current, _ := m.FindNode(conn.address)
				if current.HostObservation.Signature != signed.Signature {
					t.Fatal("snapshot leaked mutable Host envelope")
				}
				if mode == "replayed" {
					if _, err = m.handleMessage(conn.address, conn, message); err == nil {
						t.Fatal("replay accepted")
					}
				}
			} else if err == nil {
				t.Fatal("invalid Host observation accepted")
			}
		})
	}
}

// A Coordinator closes the connection on a payload field it does not know, so
// a Host may send its resource sample only to one that announced it.
func TestHostSendsItsUsageOnlyToACoordinatorThatAcceptsIt(t *testing.T) {
	for _, old := range []bool{false, true} {
		t.Run(fmt.Sprintf("older coordinator %v", old), func(t *testing.T) {
			coord, host := newEdSigner(t), newEdSigner(t)
			m := NewManager(time.Second)
			m.SetAuth(coord, nil)
			m.SetHostObservationAuthority(func(context.Context, heartbeat.Signed, []byte) error { return nil })
			url := coordTestServer(t, m)
			if old {
				url = withoutFeatures(t, url)
			}
			client := ws.NewClient(url, time.Hour)
			client.SetAuth(host, coord.Address())
			full := func(v string) string { return "0x" + strings.Repeat(v, 64) }
			client.SetHostObservation(func(context.Context) (heartbeat.Scope, uint64, error) {
				return heartbeat.Scope{ChainIdentifier: "TestChain", OrganizationID: full("1"), MembershipID: full("2"), MembershipVersion: "1", BindingID: full("3"), BindingVersion: "1", HostAddress: host.Address()}, uint64(time.Now().Add(time.Hour).UnixMilli()), nil
			})
			ready := make(chan error, 1)
			client.OnConnectErr(func() error {
				err := client.Send("register", map[string]string{"host_id": host.Address(), "hostname": "actual-host"})
				ready <- err
				return err
			})
			go client.Connect()
			defer client.Close()
			if err := <-ready; err != nil {
				t.Fatal(err)
			}
			payload := heartbeat.NewPayload(host.Address(), "actual-host", nil, time.Now())
			payload.Resources = &heartbeat.Resources{SampledAtMS: payload.Timestamp.UnixMilli(), MemoryTotalBytes: 100, MemoryAvailableBytes: 40}
			if err := client.SendHeartbeat(payload); err != nil {
				t.Fatal(err)
			}
			if payload.Resources == nil {
				t.Fatal("the caller's payload was changed")
			}
			var got *heartbeat.Payload
			for deadline := time.Now().Add(5 * time.Second); got == nil; time.Sleep(10 * time.Millisecond) {
				if time.Now().After(deadline) {
					t.Fatal("no observation arrived")
				}
				if node, ok := m.FindNode(host.Address()); ok && node.HostObservation != nil {
					var err error
					if got, err = heartbeat.Verify(*node.HostObservation, host.pub, time.Now().UnixMilli()); err != nil {
						t.Fatal(err)
					}
				}
			}
			if (got.Resources == nil) != old {
				t.Fatalf("resources %+v", got.Resources)
			}
		})
	}
}

// withoutFeatures stands for a Coordinator from before the announcement.
func withoutFeatures(t *testing.T, target string) string {
	t.Helper()
	up := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		near, err := up.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer near.Close()
		far, _, err := websocket.DefaultDialer.Dial(target, nil)
		if err != nil {
			return
		}
		defer far.Close()
		go func() {
			defer far.Close()
			for {
				var message ws.Message
				if near.ReadJSON(&message) != nil || far.WriteJSON(message) != nil {
					return
				}
			}
		}()
		for {
			var message ws.Message
			if far.ReadJSON(&message) != nil {
				return
			}
			if message.Type == wsauth.MsgAuthChallenge {
				var challenge wsauth.ChallengePayload
				if json.Unmarshal(message.Payload, &challenge) != nil || len(challenge.Features) == 0 {
					return
				}
				challenge.Features = nil
				message.Payload, _ = json.Marshal(challenge)
			}
			if near.WriteJSON(message) != nil {
				return
			}
		}
	}))
	t.Cleanup(server.Close)
	return "ws" + strings.TrimPrefix(server.URL, "http")
}
