// Package s3app carries bounded, authenticated S3 operations on registered
// Envd sessions. It does not own a network listener or select a remote URL.
package s3app

import (
	"crypto/ecdh"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

const (
	FrameType = "s3_v1"
	MaxFrame  = 400 << 10
	MaxObject = 256 << 10
)

type Config struct {
	Role       string `yaml:"role"`
	Client     string `yaml:"client_id"`
	Store      string `yaml:"store_id"`
	PrivateKey string `yaml:"private_key_file"`
	PeerKey    string `yaml:"peer_public_key"`
	Bucket     string `yaml:"bucket"`
	Prefix     string `yaml:"prefix"`
	Socket     string `yaml:"socket"`
}

var hostID = regexp.MustCompile("^0x[0-9a-f]{64}$")
var bucketName = regexp.MustCompile("^[a-z][a-z0-9-]{1,61}[a-z0-9]$")
var segment = regexp.MustCompile("^[a-zA-Z0-9_-][a-zA-Z0-9._-]*$")

func ValidHost(s string) bool { return hostID.MatchString(s) }
func (c Config) ValidPair() bool {
	return ValidHost(c.Client) && ValidHost(c.Store) && c.Client != c.Store
}
func validKey(key string) bool {
	if len(key) > 512 {
		return false
	}
	for _, part := range strings.Split(key, "/") {
		if !segment.MatchString(part) {
			return false
		}
	}
	return true
}

func privateDir(path string) bool {
	dir := filepath.Dir(path)
	real, err := filepath.EvalSymlinks(dir)
	if err != nil || !filepath.IsAbs(path) || filepath.Clean(path) != path || real != dir {
		return false
	}
	fi, err := os.Stat(dir)
	return err == nil && fi.IsDir() && fi.Mode().Perm() == 0700
}

// GenerateKey creates an application key independently of the Host identity.
// Only the public half is returned to the caller.
func GenerateKey(path string) (string, error) {
	if !privateDir(path) {
		return "", errors.New("use an absolute path in a private 0700 directory")
	}
	k, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return "", err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return "", err
	}
	_, err = f.Write(k.Bytes())
	ce := f.Close()
	if err != nil || ce != nil {
		return "", fmt.Errorf("write S3 key: %w", errors.Join(err, ce))
	}
	return hex.EncodeToString(k.PublicKey().Bytes()), nil
}

func (c Config) keys(self string) (local, remote [32]byte, err error) {
	bad := errors.New("invalid S3 endpoint identity, keys or scope")
	if !c.ValidPair() || !bucketName.MatchString(c.Bucket) || !strings.HasSuffix(c.Prefix, "/") || !validKey(strings.TrimSuffix(c.Prefix, "/")) {
		return local, remote, bad
	}
	switch c.Role {
	case "client":
		if self != c.Client || !privateDir(c.Socket) {
			return local, remote, bad
		}
	case "store":
		if self != c.Store || c.Socket != "" {
			return local, remote, bad
		}
	default:
		return local, remote, bad
	}
	fi, e := os.Lstat(c.PrivateKey)
	if e != nil || !privateDir(c.PrivateKey) || !fi.Mode().IsRegular() || fi.Mode().Perm() != 0600 || fi.Size() != 32 {
		return local, remote, bad
	}
	b, e := os.ReadFile(c.PrivateKey)
	if e != nil {
		return local, remote, bad
	}
	defer clear(b)
	priv, e := ecdh.X25519().NewPrivateKey(b)
	if e != nil {
		return local, remote, bad
	}
	p, e := hex.DecodeString(c.PeerKey)
	if e != nil {
		return local, remote, bad
	}
	pub, e := ecdh.X25519().NewPublicKey(p)
	if e != nil || pub.Equal(priv.PublicKey()) {
		return local, remote, bad
	}
	if _, e = priv.ECDH(pub); e != nil {
		return local, remote, bad
	}
	return [32]byte(b), [32]byte(p), nil
}
