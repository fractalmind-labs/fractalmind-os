package nodecommand

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"strings"
	"testing"
)

// The App's tests hold the same text and fingerprint.
const sampleRequest = "FHQ1:eyJ2IjoxLCJuYW1lIjoib2ZmaWNlLW1hYyIsInNpZ25pbmdfcHVibGljX2tleSI6IjE5N2Y2YjIzZTE2Yzg1MzJjNmFiYzgzOGZhY2Q1ZWE3ODliZTBjNzZiMjkyMDMzNDAzOWJmYThiM2QzNjhkNjEiLCJyZXF1ZXN0ZWRfYXRfbXMiOjE3OTg4OTEyMDAwMDB9"

func requestKey() ed25519.PrivateKey {
	seed := make([]byte, 32)
	for i := range seed {
		seed[i] = 42
	}
	return ed25519.NewKeyFromSeed(seed)
}

func TestHostRequestProvesItsKeyAndNothingElse(t *testing.T) {
	key := requestKey()
	text, err := SignHostRequest(key, "office-mac", 1798891200000)
	if err != nil || !strings.HasPrefix(text, sampleRequest+".") {
		t.Fatal(text, err)
	}
	got, err := VerifyHostRequest(" " + text + "\n")
	if err != nil || got.Name != "office-mac" || got.RequestedAtMS != 1798891200000 {
		t.Fatal(got, err)
	}
	body, proof, _ := strings.Cut(strings.TrimPrefix(text, "FHQ1:"), ".")
	edited := func(change func(map[string]any)) string {
		raw, _ := base64.RawURLEncoding.DecodeString(body)
		var fields map[string]any
		_ = json.Unmarshal(raw, &fields)
		change(fields)
		raw, _ = json.Marshal(fields)
		return "FHQ1:" + base64.RawURLEncoding.EncodeToString(raw) + "." + proof
	}
	for name, bad := range map[string]string{
		"empty":         "",
		"other prefix":  strings.Replace(text, "FHQ1", "FHI1", 1),
		"no signature":  "FHQ1:" + body,
		"renamed":       edited(func(f map[string]any) { f["name"] = "finance-server" }),
		"other key":     edited(func(f map[string]any) { f["signing_public_key"] = strings.Repeat("ab", 32) }),
		"extra field":   edited(func(f map[string]any) { f["approve"] = true }),
		"other version": edited(func(f map[string]any) { f["v"] = 2 }),
		"too long":      "FHQ1:" + strings.Repeat("A", 4096) + "." + proof,
	} {
		if _, err := VerifyHostRequest(bad); err == nil {
			t.Fatal("accepted:", name)
		}
	}
	for _, name := range []string{"", "line\nbreak", strings.Repeat("x", 129)} {
		if _, err := SignHostRequest(key, name, 1); err == nil {
			t.Fatalf("signed the name %q", name)
		}
	}
}

func TestHostKeyFingerprint(t *testing.T) {
	key := requestKey()
	if got := HostKeyFingerprint(key[32:]); got != "15B1-5EAE-K50N-SGY8" {
		t.Fatal(got)
	}
	if HostKeyFingerprint(make([]byte, 32)) == HostKeyFingerprint(key[32:]) {
		t.Fatal("two keys share a fingerprint")
	}
}

func TestApprovalIsRedeemedWithTheHostsOwnKey(t *testing.T) {
	key := requestKey()
	code := reviewedCode("testnet", "0x"+strings.Repeat("cd", 32))
	if !IsReviewedInvitation([]byte(code)) || IsReviewedInvitation([]byte("FHI1:testnet:x")) {
		t.Fatal("approval and secret code confused")
	}
	invitation, err := ReviewedInvitation([]byte(code+"\n"), "testnet", key)
	if err != nil {
		t.Fatal(err)
	}
	if invitation.ID != "0x"+strings.Repeat("cd", 32) || !equalBytes(invitation.PublicKey(), key[32:]) || invitation.Address() != signingAddress(key[32:]).String() {
		t.Fatal("not this Host's approval")
	}
	// The secret code path never accepts an approval, which would need no secret.
	if _, err := ParseHostInvitation([]byte(code), "testnet"); err == nil {
		t.Fatal("approval parsed as a secret code")
	}
	invitation.Close()
	if invitation.PublicKey() != nil || key[0] != 42 {
		t.Fatal("closing must clear the copy and keep the Host's key")
	}
	for name, bad := range map[string]string{"network": strings.Replace(code, "testnet", "mainnet", 1), "checksum": code[:len(code)-1] + "!", "short ID": "FHR1:testnet:0x1:00000000", "extra part": code + ":x"} {
		if _, err := ReviewedInvitation([]byte(bad), "testnet", key); err == nil {
			t.Fatal("accepted:", name)
		}
	}
}

// reviewedCode writes an approval as the App does.
func reviewedCode(network, id string) string {
	prefix := "FHR1:" + network + ":" + id
	sum := sha256.Sum256([]byte(prefix))
	return prefix + ":" + hex.EncodeToString(sum[:4])
}
