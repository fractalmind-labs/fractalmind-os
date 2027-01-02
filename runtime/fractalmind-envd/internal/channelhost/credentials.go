// Package channelhost runs a Host's side of chat channels: it keeps the sealed
// credentials, answers link codes and decides for each chat message whether the
// account behind it may say that.
//
// The chain says which channels this Host has and who speaks for whom. Nothing
// here adds to that, and nothing here can approve, execute or manage.
package channelhost

import (
	"bytes"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"

	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalmind-envd/internal/nodecommand"
	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalmind-envd/internal/productcrypto"
)

// Credentials are what one channel needs to run. They exist in memory only.
type Credentials struct {
	Kind       string
	Values     map[string]string
	AccountKey []byte
}

// String keeps the values out of logs, whoever prints them.
func (c Credentials) String() string   { return "credentials of a " + c.Kind + " channel" }
func (c Credentials) GoString() string { return c.String() }

type credentialField struct {
	name    string
	pattern *regexp.Regexp
}

// The same forms as the SDK's.
var credentialFields = map[string][]credentialField{
	"telegram": {{"bot_token", regexp.MustCompile(`^[0-9]{5,20}:[A-Za-z0-9_-]{30,64}$`)}},
	"feishu":   {{"app_id", regexp.MustCompile(`^cli_[A-Za-z0-9]{8,64}$`)}, {"app_secret", regexp.MustCompile(`^[A-Za-z0-9]{16,128}$`)}, {"domain", regexp.MustCompile(`^(feishu|lark)$`)}},
	"slack":    {{"bot_token", regexp.MustCompile(`^xoxb-[A-Za-z0-9-]{10,256}$`)}, {"app_token", regexp.MustCompile(`^xapp-[0-9]+-A[A-Z0-9]{6,20}-[0-9]+-[a-f0-9]{16,128}$`)}},
	"discord":  {{"bot_token", regexp.MustCompile(`^[A-Za-z0-9_-]{18,40}\.[A-Za-z0-9_-]{4,16}\.[A-Za-z0-9_-]{20,80}$`)}},
	"imessage": {{"recipient", regexp.MustCompile(`^(\+[0-9]{6,20}|[^\s@:]{1,64}@[^\s@:]{1,190})$`)}},
}
var discordID = regexp.MustCompile(`^[0-9]{15,22}$`)

func channelID(kind string, values map[string]string, hostAddress string) (string, error) {
	switch kind {
	case "telegram":
		id, _, _ := strings.Cut(values["bot_token"], ":")
		return id, nil
	case "feishu":
		return values["domain"] + ":" + values["app_id"], nil
	case "slack":
		return strings.Split(values["app_token"], "-")[2], nil
	case "discord":
		head, _, _ := strings.Cut(values["bot_token"], ".")
		id, err := base64.RawURLEncoding.DecodeString(head)
		if err != nil || !discordID.Match(id) {
			return "", fmt.Errorf("the credentials do not have the form this chat uses")
		}
		return string(id), nil
	case "imessage":
		return hostAddress, nil
	}
	return "", fmt.Errorf("unknown kind of chat")
}

// openCredentials accepts an envelope only for the channel the chain names.
func openCredentials(envelope, secret []byte, channel nodecommand.HostChannel, hostAddress string) (Credentials, error) {
	plain, err := productcrypto.OpenSealed(envelope, secret, channel.ChannelCredentialContext())
	if err != nil {
		return Credentials{}, fmt.Errorf("the credentials were not sealed for this Host and channel")
	}
	defer clear(plain)
	var body struct {
		Version     int               `json:"version"`
		Kind        string            `json:"kind"`
		Credentials map[string]string `json:"credentials"`
		AccountKey  string            `json:"account_key"`
	}
	decoder := json.NewDecoder(bytes.NewReader(plain))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&body) != nil || decoder.Decode(new(any)) != io.EOF || body.Version != 1 || body.Kind != channel.Kind {
		return Credentials{}, fmt.Errorf("the credentials are not readable")
	}
	fields := credentialFields[body.Kind]
	key, err := hex.DecodeString(body.AccountKey)
	if err != nil || len(key) != 32 || len(fields) == 0 || len(body.Credentials) != len(fields) {
		return Credentials{}, fmt.Errorf("the credentials do not have the form this chat uses")
	}
	for _, field := range fields {
		if !field.pattern.MatchString(body.Credentials[field.name]) {
			return Credentials{}, fmt.Errorf("the credentials do not have the form this chat uses")
		}
	}
	id, err := channelID(body.Kind, body.Credentials, hostAddress)
	if err != nil {
		return Credentials{}, err
	}
	if nodecommand.ChannelHash(channel.OrganizationID, channel.Kind, id) != channel.ChannelHash {
		return Credentials{}, fmt.Errorf("the credentials open another channel than the one that was approved")
	}
	return Credentials{Kind: body.Kind, Values: body.Credentials, AccountKey: key}, nil
}

// store keeps the envelopes as they came. The disk never sees a token.
type store struct{ dir string }

func openStore(dir string) (store, error) {
	if !filepath.IsAbs(dir) {
		return store{}, fmt.Errorf("channels.state_dir must be an absolute path")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return store{}, err
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return store{}, err
	}
	if !info.IsDir() || runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0 {
		return store{}, fmt.Errorf("the channel directory %s must be accessible only by its owner", dir)
	}
	return store{dir: dir}, nil
}
func (s store) path(bindingID string) string {
	return filepath.Join(s.dir, strings.TrimPrefix(bindingID, "0x")+".sealed")
}
func (s store) read(bindingID string) ([]byte, error) {
	data, err := os.ReadFile(s.path(bindingID))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	return data, err
}
func (s store) write(bindingID string, envelope []byte) error {
	f, err := os.CreateTemp(s.dir, ".sealed-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(envelope); err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), s.path(bindingID))
}

// forget drops envelopes of channels this Host no longer has.
func (s store) forget(keep map[string]bool) error {
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		id, sealed := strings.CutSuffix(entry.Name(), ".sealed")
		if sealed && !keep["0x"+id] {
			if err := os.Remove(filepath.Join(s.dir, entry.Name())); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return err
			}
		}
	}
	return nil
}
