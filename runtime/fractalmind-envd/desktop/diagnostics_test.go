package desktop

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/pion/webrtc/v4"
)

func TestMediaState(t *testing.T) {
	now := time.Now()
	ago := func(d time.Duration) *time.Time { v := now.Add(-d); return &v }
	for _, tc := range []struct {
		name string
		st   SessionStatus
		want string
		hint string
	}{
		{"no network path", SessionStatus{Active: true}, mediaConnecting, ""},
		{"just connected", SessionStatus{Active: true, ConnectedAt: ago(time.Second)}, mediaStarting, ""},
		{"connected without a frame", SessionStatus{Active: true, ConnectedAt: ago(11 * time.Second)}, mediaNoFrames, "has not delivered a frame"},
		{"frames arriving", SessionStatus{Active: true, ConnectedAt: ago(time.Minute), LastFrameAt: ago(time.Second)}, mediaFlowing, ""},
		{"frames stopped", SessionStatus{Active: true, ConnectedAt: ago(time.Minute), LastFrameAt: ago(6 * time.Second)}, mediaStalled, "stopped delivering"},
		{"ended", SessionStatus{LastFrameAt: ago(time.Second)}, mediaEnded, ""},
		{"denied while frames arrive", SessionStatus{Active: true, LastFrameAt: ago(time.Second), ScreenRecording: "denied"}, mediaFlowing, "Screen Recording is not allowed"},
	} {
		tc.st.diagnose(now)
		if tc.st.MediaState != tc.want || (tc.hint == "") != (tc.st.Hint == "") || !strings.Contains(tc.st.Hint, tc.hint) {
			t.Errorf("%s: state=%q hint=%q", tc.name, tc.st.MediaState, tc.st.Hint)
		}
	}
}

// Overload and recovery: frames pile up while the reader is held, arrive in a
// burst, and the lag returns to zero once the queue is drained.
func TestFrameTimerOverloadAndRecovery(t *testing.T) {
	var f frameTimer
	start := time.Now()
	tick := 40 * time.Millisecond
	at := func(ms int) time.Time { return start.Add(time.Duration(ms) * time.Millisecond) }
	lag := func() int64 { d := Diagnostics{}; f.fill(&d); return *d.CaptureLagMs }
	for pts := 0; pts < 25; pts++ {
		f.read(at(pts*40), uint64(pts), tick)
	}
	if got := lag(); got != 0 {
		t.Fatalf("lag on time = %d ms", got)
	}
	f.read(at(25*40+2000), 25, tick) // held for two seconds
	if got := lag(); got != 2000 {
		t.Fatalf("lag after the stall = %d ms, want 2000", got)
	}
	for pts := 26; pts < 76; pts++ { // the backlog drains in a burst
		f.read(at(25*40+2000), uint64(pts), tick)
	}
	if got := lag(); got != 0 {
		t.Fatalf("lag after recovery = %d ms, want 0", got)
	}
	d := Diagnostics{}
	f.sent(7 * time.Millisecond)
	f.fill(&d)
	if *d.MaxCaptureLagMs != 2000 || *d.MaxFrameGapMs != 2040 || *d.MaxSendMs != 7 || len(d.Unavailable) != 0 {
		t.Fatalf("diagnostics = %+v", d)
	}
}

func TestDiagnosticsNameWhatWasNotMeasured(t *testing.T) {
	d := Diagnostics{}
	(&frameTimer{}).fill(&d)
	(&ffmpegLog{}).fill(&d)
	fillRoute(&d, nil)
	out, _ := json.Marshal(d)
	if string(out) != `{"unavailable":["capture_timing","encoder","route"]}` {
		t.Fatalf("unmeasured values must be listed, not reported as zero: %s", out)
	}
}

func TestFFmpegLog(t *testing.T) {
	l := &ffmpegLog{}
	for _, chunk := range []string{"frame=10\nfps=25.0\ndrop_fra", "mes=3\ndup_frames=1\nspeed=0.98x\nprogress=continue\n", "[AVFoundation indev @ 0x1] Video device not found\n", strings.Repeat("x", 9000)} {
		if n, err := l.Write([]byte(chunk)); n != len(chunk) || err != nil {
			t.Fatal("the log must never block ffmpeg")
		}
	}
	d := Diagnostics{}
	l.fill(&d)
	if *d.EncoderDropped != 3 || *d.EncoderDuplicated != 1 || *d.EncoderSpeed != 0.98 {
		t.Fatalf("progress = %+v", d)
	}
	if got := l.lastError(); got != "Video device not found" {
		t.Fatalf("last error = %q", got)
	}
}

// A capture that dies at once must say what ffmpeg said, not only "EOF".
func TestCaptureFailureCarriesFFmpegMessage(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("uses a shell script as ffmpeg and the Linux display path")
	}
	fake := filepath.Join(t.TempDir(), "ffmpeg")
	if err := os.WriteFile(fake, []byte("#!/bin/sh\necho 'Cannot open display :9, error 1.' >&2\necho 'Error opening input files' >&2\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	s, ctx := testSession(t, ServerConfig{Capture: CaptureConfig{FFmpegPath: fake, Display: ":9"}})
	s.startStreaming(ctx)
	select {
	case <-s.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("session did not end")
	}
	st := s.Status()
	if st.MediaState != mediaEnded || !strings.Contains(st.LastError, "Cannot open display :9") || st.CaptureSource != ":9" {
		t.Fatalf("status = %+v", st)
	}
}

func TestSessionReportsDiagnosticsOnlyWhenAsked(t *testing.T) {
	old := startCapture
	defer func() { startCapture = old }()
	for _, on := range []bool{false, true} {
		pr, pw := io.Pipe()
		var progress bool
		startCapture = func(_ context.Context, cfg CaptureConfig) (captureProcess, error) {
			progress = cfg.Progress
			return pipeCapture{reader: pr, closer: pw}, nil
		}
		s, ctx := testSession(t, ServerConfig{Capture: CaptureConfig{FPS: 25}, Diagnostics: on})
		s.startStreaming(ctx)
		header := make([]byte, 32)
		copy(header, "DKIF")
		binary.LittleEndian.PutUint16(header[6:], 32)
		copy(header[8:], "VP80")
		binary.LittleEndian.PutUint32(header[16:], 25)
		binary.LittleEndian.PutUint32(header[20:], 1)
		_, _ = pw.Write(header)
		for pts := 0; pts < 3; pts++ {
			frame := make([]byte, 13)
			binary.LittleEndian.PutUint32(frame, 1)
			binary.LittleEndian.PutUint64(frame[4:], uint64(pts))
			_, _ = pw.Write(frame)
		}
		deadline := time.Now().Add(2 * time.Second)
		for s.Status().FramesSent < 3 && time.Now().Before(deadline) {
			time.Sleep(5 * time.Millisecond)
		}
		st := s.Status()
		if st.FramesSent != 3 || st.MediaState != mediaFlowing || progress != on {
			t.Fatalf("diagnostics=%v: status = %+v progress = %v", on, st, progress)
		}
		if (st.Diagnostics != nil) != on || (on && st.Diagnostics.CaptureLagMs == nil) {
			t.Fatalf("diagnostics=%v: %+v", on, st.Diagnostics)
		}
		s.Close()
		_ = pw.Close()
	}
}

func testSession(t *testing.T, cfg ServerConfig) (*Session, context.Context) {
	t.Helper()
	track, err := webrtc.NewTrackLocalStaticSample(webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeVP8}, "video", "envd-desktop-test")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	s := &Session{cfg: cfg, track: track, cancel: cancel, closed: make(chan struct{}), status: SessionStatus{Active: true}}
	t.Cleanup(s.Close)
	return s, ctx
}
