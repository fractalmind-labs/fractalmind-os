package gateway

import (
	"context"
	"errors"
	"io/fs"
	"maps"
	"net"
	"os"
	"path/filepath"
	"time"
)

// listen opens the local API. A hosted gateway has no TCP port: its socket
// belongs to this user alone.
func (s *Server) listen() (net.Listener, error) {
	if s.config.Hosted == nil {
		return net.Listen("tcp", s.httpServer.Addr)
	}
	path := s.config.Paths().HostedSocket()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	if info, err := os.Lstat(path); err == nil {
		if info.Mode()&fs.ModeSocket == 0 {
			return nil, errors.New("something else is at " + path)
		}
		if conn, err := net.DialTimeout("unix", path, time.Second); err == nil {
			_ = conn.Close()
			return nil, errors.New("another hosted gateway is already running")
		}
		// Left behind by one that was killed.
		if err := os.Remove(path); err != nil {
			return nil, err
		}
	}
	listener, err := net.Listen("unix", path)
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(path, 0o600); err != nil {
		_ = listener.Close()
		return nil, err
	}
	return listener, nil
}

// reportRunning says which channels run until ctx ends. Channels start, fail
// and recover on their own, so it looks rather than being told.
func (s *Server) reportRunning(ctx context.Context, every time.Duration) {
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	var last map[string]bool
	for {
		now := map[string]bool{}
		for _, c := range s.channels.List() {
			now[c.Name()] = c.IsRunning()
		}
		if last == nil || !maps.Equal(last, now) {
			s.running(now)
			last = now
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
