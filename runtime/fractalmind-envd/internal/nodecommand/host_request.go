package nodecommand

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"unicode/utf8"
)

// Joining without an invitation code (#51). The Host shows a signed request;
// a person compares its fingerprint and approves it in the App. Approval is an
// ordinary one-use HostInvite whose proof key is the Host's own signing key, so
// the contract, the membership, the granted observation and the revocation are
// the ones of the invitation path. Nobody but this Host can redeem it, and no
// secret has to travel.
const (
	hostRequestPrefix  = "FHQ1:"
	hostRequestDomain  = "fractalmind.host-join-request.v1\n"
	reviewedCodePrefix = "FHR1:"
)

// HostRequest is what a Host says about itself. Only the key is proven; the
// name is whatever its operator typed.
type HostRequest struct {
	Version          int    `json:"v"`
	Name             string `json:"name"`
	SigningPublicKey string `json:"signing_public_key"`
	RequestedAtMS    int64  `json:"requested_at_ms"`
}

func (r HostRequest) valid() bool {
	key, err := hex.DecodeString(r.SigningPublicKey)
	return r.Version == 1 && err == nil && len(key) == ed25519.PublicKeySize && hex.EncodeToString(key) == r.SigningPublicKey &&
		r.Name != "" && len(r.Name) <= 128 && utf8.ValidString(r.Name) && !strings.ContainsFunc(r.Name, func(c rune) bool { return c < 32 || c == 127 }) && r.RequestedAtMS > 0
}

// SignHostRequest returns the text a person copies into the App.
func SignHostRequest(private ed25519.PrivateKey, name string, requestedAtMS int64) (string, error) {
	if len(private) != ed25519.PrivateKeySize {
		return "", fmt.Errorf("invalid Host signing key")
	}
	request := HostRequest{Version: 1, Name: name, SigningPublicKey: hex.EncodeToString(private[32:]), RequestedAtMS: requestedAtMS}
	if !request.valid() {
		return "", fmt.Errorf("Host name must have 1 to 128 bytes without control characters")
	}
	body, err := json.Marshal(request)
	if err != nil {
		return "", err
	}
	signature := ed25519.Sign(private, append([]byte(hostRequestDomain), body...))
	return hostRequestPrefix + base64.RawURLEncoding.EncodeToString(body) + "." + base64.RawURLEncoding.EncodeToString(signature), nil
}

// VerifyHostRequest checks that the key in a request signed it.
func VerifyHostRequest(text string) (HostRequest, error) {
	var request HostRequest
	invalid := fmt.Errorf("invalid Host join request")
	payload, ok := strings.CutPrefix(strings.TrimSpace(text), hostRequestPrefix)
	if !ok || len(payload) > 2048 {
		return request, invalid
	}
	encoded, proof, ok := strings.Cut(payload, ".")
	body, err := base64.RawURLEncoding.DecodeString(encoded)
	signature, proofErr := base64.RawURLEncoding.DecodeString(proof)
	if !ok || err != nil || proofErr != nil {
		return request, invalid
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&request) != nil || decoder.Decode(new(any)) != io.EOF || !request.valid() {
		return HostRequest{}, invalid
	}
	key, _ := hex.DecodeString(request.SigningPublicKey)
	if !ed25519.Verify(key, append([]byte(hostRequestDomain), body...), signature) {
		return HostRequest{}, invalid
	}
	return request, nil
}

// HostKeyFingerprint is what a person compares between the Host's screen and
// the App. Its 80 bits are out of reach of someone looking for another key with
// the same fingerprint.
func HostKeyFingerprint(signingPublicKey []byte) string {
	sum := sha256.Sum256(append([]byte("fractalmind.host-key-fingerprint.v1\n"), signingPublicKey...))
	const alphabet = "0123456789ABCDEFGHJKMNPQRSTVWXYZ" // Crockford base32
	var out strings.Builder
	var bits uint64
	var held int
	for _, b := range sum[:10] {
		bits, held = bits<<8|uint64(b), held+8
		for held >= 5 {
			held -= 5
			if n := out.Len(); n == 4 || n == 9 || n == 14 {
				out.WriteByte('-')
			}
			out.WriteByte(alphabet[bits>>held&31])
		}
	}
	return out.String()
}

// IsReviewedInvitation tells an approval apart from a secret invitation code.
func IsReviewedInvitation(code []byte) bool {
	return bytes.HasPrefix(bytes.TrimSpace(code), []byte(reviewedCodePrefix))
}

// ReviewedInvitationID checks an approval, which names an invitation and holds
// no secret.
func ReviewedInvitationID(code []byte, network string) (string, error) {
	parts := strings.Split(strings.TrimSpace(string(code)), ":")
	invalid := fmt.Errorf("invalid Host approval or network")
	if len(parts) != 4 || parts[0]+":" != reviewedCodePrefix || parts[1] != network || len(parts[2]) != 66 || len(parts[3]) != 8 {
		return "", invalid
	}
	address, err := chainAddress(parts[2])
	if err != nil || address.String() != parts[2] {
		return "", invalid
	}
	sum := sha256.Sum256([]byte(strings.Join(parts[:3], ":")))
	if subtle.ConstantTimeCompare([]byte(hex.EncodeToString(sum[:4])), []byte(parts[3])) != 1 {
		return "", invalid
	}
	return parts[2], nil
}

// ReviewedInvitation is redeemed with the Host's own key. The chain refuses it
// unless that key is the one a person approved.
func ReviewedInvitation(code []byte, network string, hostPrivate ed25519.PrivateKey) (*HostInvitation, error) {
	id, err := ReviewedInvitationID(code, network)
	if err != nil {
		return nil, err
	}
	if len(hostPrivate) != ed25519.PrivateKeySize {
		return nil, fmt.Errorf("invalid Host signing key")
	}
	return &HostInvitation{Network: network, ID: id, private: append(ed25519.PrivateKey(nil), hostPrivate...)}, nil
}
