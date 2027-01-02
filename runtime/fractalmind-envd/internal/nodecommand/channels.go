package nodecommand

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// ChannelActions is everything a chat account can be allowed. Approving,
// executing and managing have no entry, in the contract either.
var ChannelActions = []string{"read", "ask", "supplement", "pause", "converse"}

var channelKinds = []string{"telegram", "feishu", "slack", "discord", "imessage"}

type moveChannelDirectory struct {
	ID            moveAddress
	Organizations moveTable
}
type moveChannels struct {
	All      []moveAddress
	Accounts moveTable
}
type moveChannelBinding struct {
	ID, Org                       moveAddress
	Kind                          string
	ChannelHash                   []byte
	Membership                    moveAddress
	MembershipVersion             uint64
	Host                          moveAddress
	Enabled                       bool
	Version                       uint64
	CredentialHash                []byte
	ApprovedHuman, ApprovedDevice moveAddress
	ApprovedGrant                 moveAddress
	Updated                       uint64
	Accounts                      moveTable
	Links                         []moveAddress
	UsedCodes                     moveTable
}
type moveChannelGrant struct {
	ID, Org, Binding moveAddress
	AccountTag       []byte
	Human            moveAddress
	Generation       uint64
	Actions          []string
	Version          uint64
	Revoked          bool
	Device, Grant    moveAddress
	Created          uint64
}

// HostChannel is a channel the chain names this Host for, right now.
type HostChannel struct {
	BindingID, OrganizationID, MembershipID string
	Kind, ChannelHash, CredentialHash       string
	MembershipVersion, Version              uint64
	Enabled                                 bool
	// Accounts holds only links that are usable now, by account tag.
	Accounts map[string]ChannelAccount
}

// ChannelAccount is the person a chat account speaks for.
type ChannelAccount struct {
	GrantID, HumanID string
	Actions          []string
}

// WithChannels names the package and the directory that hold chat channels.
// Without it every channel read fails: there is no default.
func (s *ChainAuthorityResolver) WithChannels(originalPackageID, directoryID string) error {
	pkg, err := chainAddress(originalPackageID)
	if err != nil {
		return fmt.Errorf("collaboration package ID is required")
	}
	directory, err := chainAddress(directoryID)
	if err != nil {
		return fmt.Errorf("channel directory ID is required")
	}
	if pkg.String() == s.packageID || s.collabPackageID != "" && s.collabPackageID != pkg.String() {
		return fmt.Errorf("the collaboration package is separate from the core protocol")
	}
	s.collabPackageID, s.channelDirectoryID = pkg.String(), directory.String()
	return nil
}

// ReadHostChannels lists the channels bound to this Host's current membership.
// A channel bound to another Host, or to an earlier membership of this one, is
// left out. A failed read is an error and never an empty list.
func (s *ChainAuthorityResolver) ReadHostChannels(ctx context.Context, orgID string, hostPublic []byte) ([]HostChannel, error) {
	if s.channelDirectoryID == "" {
		return nil, fmt.Errorf("chat channels are not configured")
	}
	// Proves organization, membership, expiry and Coordinator first.
	connection, err := s.ReadHostConnection(ctx, orgID, hostPublic, nil)
	if err != nil {
		return nil, err
	}
	r := &chainRead{resolver: s, versions: map[string]uint64{}}
	org, err := chainAddress(orgID)
	if err != nil {
		return nil, err
	}
	var directory moveChannelDirectory
	if err = r.object(ctx, s.channelDirectoryID, "channel::Directory", &directory); err != nil {
		return nil, err
	}
	var all moveChannels
	err = r.field(ctx, directory.Organizations.ID.String(), structKeyTag("0x2", "object", "ID"), org[:], "0x2::object::ID", s.collabPackageID+"::channel::Channels", &all)
	if errors.Is(err, ErrChainObjectNotFound) {
		return []HostChannel{}, nil
	}
	if err != nil {
		return nil, err
	}
	out := []HostChannel{}
	for _, id := range all.All {
		var binding moveChannelBinding
		if err = r.object(ctx, id.String(), "channel::ChannelBinding", &binding); err != nil {
			return nil, err
		}
		if binding.Org != org || !slices.Contains(channelKinds, binding.Kind) || len(binding.ChannelHash) != 32 || len(binding.CredentialHash) != 32 || binding.Version == 0 {
			return nil, fmt.Errorf("invalid channel binding layout")
		}
		if binding.Host.String() != connection.HostAddress || binding.Membership.String() != connection.MembershipID || binding.MembershipVersion != connection.MembershipVersion {
			continue
		}
		channel := HostChannel{
			BindingID: binding.ID.String(), OrganizationID: orgID, MembershipID: connection.MembershipID, MembershipVersion: binding.MembershipVersion,
			Kind: binding.Kind, ChannelHash: hex.EncodeToString(binding.ChannelHash), CredentialHash: hex.EncodeToString(binding.CredentialHash),
			Version: binding.Version, Enabled: binding.Enabled, Accounts: map[string]ChannelAccount{},
		}
		for _, link := range binding.Links {
			var grant moveChannelGrant
			if err = r.object(ctx, link.String(), "channel::ChannelGrant", &grant); err != nil {
				return nil, err
			}
			if grant.Org != org || grant.Binding != binding.ID || len(grant.AccountTag) != 32 || grant.Version == 0 || len(grant.Actions) == 0 {
				return nil, fmt.Errorf("invalid channel grant layout")
			}
			for _, action := range grant.Actions {
				if !slices.Contains(ChannelActions, action) {
					return nil, fmt.Errorf("a chat account was given an unknown action")
				}
			}
			var human moveHuman
			if err = r.object(ctx, grant.Human.String(), "identity::HumanIdentity", &human); err != nil {
				return nil, err
			}
			// A recovered identity has to link its accounts again.
			if grant.Revoked || human.Generation != grant.Generation || !containsAddress(human.Organizations, org) {
				continue
			}
			channel.Accounts[hex.EncodeToString(grant.AccountTag)] = ChannelAccount{GrantID: grant.ID.String(), HumanID: grant.Human.String(), Actions: append([]string(nil), grant.Actions...)}
		}
		out = append(out, channel)
	}
	if _, err = r.versionPin(ctx, ErrChainSnapshotChanged); err != nil {
		return nil, err
	}
	return out, nil
}

// ChannelHash names a bot or app by its public id, the way the SDK does.
func ChannelHash(organizationID, kind, channelID string) string {
	hash := sha256.Sum256([]byte("fractalmind.channel.v1:" + organizationID + ":" + kind + ":" + channelID))
	return hex.EncodeToString(hash[:])
}

// ChannelAccountTag names a chat account without saying which one it is.
func ChannelAccountTag(key []byte, kind, account string) (string, error) {
	if len(key) != 32 || account == "" || len(account) > 256 || strings.ContainsFunc(account, func(r rune) bool { return r < 0x20 }) {
		return "", fmt.Errorf("invalid chat account")
	}
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte("fractalmind.channel-account.v1:" + kind + ":" + account))
	return hex.EncodeToString(mac.Sum(nil)), nil
}

// ChannelCredentialContext is what sealed credentials are tied to.
func (c HostChannel) ChannelCredentialContext() string {
	return "fractalmind.channel-credentials.v1:" + c.OrganizationID + ":" + c.MembershipID + ":" + c.Kind + ":" + c.ChannelHash
}

var channelCode = regexp.MustCompile(`^FML1-([0-9a-f]{32})$`)

// ParseChannelCode says whether a chat message is a link code and nothing else.
func ParseChannelCode(text string) ([]byte, bool) {
	found := channelCode.FindStringSubmatch(strings.TrimSpace(text))
	if found == nil {
		return nil, false
	}
	code, err := hex.DecodeString(found[1])
	return code, err == nil
}

// ChannelCodeHash ties a code to the channel and the person it was made for.
func ChannelCodeHash(bindingID, humanID string, code []byte) (string, error) {
	binding, err := chainAddress(bindingID)
	if err != nil {
		return "", err
	}
	human, err := chainAddress(humanID)
	if err != nil || len(code) != 16 {
		return "", fmt.Errorf("invalid link code")
	}
	out := appendBCSBytes(nil, []byte("fractalmind.channel-code.v1"))
	out = append(append(out, binding[:]...), human[:]...)
	hash := sha256.Sum256(appendBCSBytes(out, code))
	return hex.EncodeToString(hash[:]), nil
}

// ChannelLinkProofBytes is what this Host signs once a code arrived.
func (c HostChannel) ChannelLinkProofBytes(codeHash, accountTag string, expiresAtMS uint64) ([]byte, error) {
	var ids [3]moveAddress
	for i, id := range []string{c.OrganizationID, c.BindingID, c.MembershipID} {
		address, err := chainAddress(id)
		if err != nil {
			return nil, err
		}
		ids[i] = address
	}
	hash, err := hex.DecodeString(codeHash)
	if err != nil || len(hash) != 32 {
		return nil, fmt.Errorf("invalid code hash")
	}
	tag, err := hex.DecodeString(accountTag)
	if err != nil || len(tag) != 32 {
		return nil, fmt.Errorf("invalid account tag")
	}
	out := appendBCSBytes(nil, []byte("fractalmind.channel-link.v1"))
	out = append(append(out, ids[0][:]...), ids[1][:]...)
	out = binary.LittleEndian.AppendUint64(out, c.Version)
	out = binary.LittleEndian.AppendUint64(append(out, ids[2][:]...), c.MembershipVersion)
	out = appendBCSBytes(appendBCSBytes(out, hash), tag)
	return binary.LittleEndian.AppendUint64(out, expiresAtMS), nil
}
