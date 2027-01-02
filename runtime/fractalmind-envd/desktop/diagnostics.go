package desktop

import (
	"bytes"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/pion/webrtc/v4"
)

const (
	// firstFrameTimeout is how long a connected viewer may wait for the first
	// frame before the session is reported as a capture problem.
	firstFrameTimeout = 10 * time.Second
	// staleFrameAfter is how old the last frame may be.
	staleFrameAfter = 5 * time.Second
)

// Media states, worked out when /status is read. "connected" alone never means
// that a picture is arriving.
const (
	mediaConnecting = "connecting" // no network path yet
	mediaStarting   = "starting"   // connected, first frame not due yet
	mediaNoFrames   = "no_frames"  // connected, but capture delivered nothing
	mediaFlowing    = "flowing"
	mediaStalled    = "stalled" // frames stopped
	mediaEnded      = "ended"
)

const permissionHint = "Screen Recording is not allowed for the app that started envd-desktop. Allow it in System Settings > Privacy & Security, then restart envd-desktop."

// diagnose fills in the media state and, when something is wrong, one hint the
// operator can act on.
func (st *SessionStatus) diagnose(now time.Time) {
	switch {
	case !st.Active:
		st.MediaState = mediaEnded
	case st.LastFrameAt != nil && now.Sub(*st.LastFrameAt) <= staleFrameAfter:
		st.MediaState = mediaFlowing
	case st.LastFrameAt != nil:
		st.MediaState = mediaStalled
		st.Hint = "The screen capture stopped delivering frames. Check that the display is awake and still connected, then reconnect."
	case st.ConnectedAt == nil:
		st.MediaState = mediaConnecting
	case now.Sub(*st.ConnectedAt) < firstFrameTimeout:
		st.MediaState = mediaStarting
	default:
		st.MediaState = mediaNoFrames
		st.Hint = "The viewer is connected, but the screen capture has not delivered a frame. Check the display selection and the Screen Recording permission on the host."
	}
	if st.ScreenRecording == "denied" {
		// Without the permission macOS can still deliver frames that show only
		// the wallpaper or nothing, so say it in every state.
		st.Hint = permissionHint
	}
}

// Diagnostics is measured only when ServerConfig.Diagnostics is set. It holds
// timings, counters and candidate types; never addresses, credentials, input
// or screen content. Values that were not measured are listed in Unavailable
// and left out, so a missing value cannot be read as zero.
type Diagnostics struct {
	// CaptureLagMs is how far the newest frame is behind real time compared
	// with the first one: frames waiting in ffmpeg or in the pipe.
	CaptureLagMs    *int64 `json:"capture_lag_ms,omitempty"`
	MaxCaptureLagMs *int64 `json:"max_capture_lag_ms,omitempty"`
	// MaxFrameGapMs is the longest wait between two frames.
	MaxFrameGapMs *int64 `json:"max_frame_gap_ms,omitempty"`
	// MaxSendMs is the longest time one frame took to hand to WebRTC.
	MaxSendMs *int64 `json:"max_send_ms,omitempty"`
	// ffmpeg's own counters for frames it dropped or repeated, and its speed.
	EncoderDropped    *uint64  `json:"encoder_dropped_frames,omitempty"`
	EncoderDuplicated *uint64  `json:"encoder_duplicated_frames,omitempty"`
	EncoderSpeed      *float64 `json:"encoder_speed,omitempty"`
	// Candidate types: host, srflx, prflx or relay (TURN).
	LocalCandidate  string   `json:"local_candidate,omitempty"`
	RemoteCandidate string   `json:"remote_candidate,omitempty"`
	Protocol        string   `json:"protocol,omitempty"`
	RoundTripMs     *float64 `json:"round_trip_ms,omitempty"`
	Unavailable     []string `json:"unavailable"`
}

// frameTimer measures frames as they are read and sent. It keeps totals only,
// so a long session costs no more memory than a short one.
type frameTimer struct {
	mu                            sync.Mutex
	first, last                   time.Time
	firstPTS                      uint64
	lag, maxLag, maxGap, maxWrite time.Duration
	frames                        uint64
}

func (f *frameTimer) read(now time.Time, pts uint64, tick time.Duration) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.frames == 0 {
		f.first, f.firstPTS = now, pts
	} else if gap := now.Sub(f.last); gap > f.maxGap {
		f.maxGap = gap
	}
	f.frames++
	f.last = now
	if pts < f.firstPTS {
		return
	}
	f.lag = now.Sub(f.first) - time.Duration(pts-f.firstPTS)*tick
	if f.lag < 0 {
		// The first frame was itself late; measure from this one instead.
		f.first, f.firstPTS, f.lag = now, pts, 0
	}
	if f.lag > f.maxLag {
		f.maxLag = f.lag
	}
}

func (f *frameTimer) sent(d time.Duration) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if d > f.maxWrite {
		f.maxWrite = d
	}
}

func (f *frameTimer) fill(d *Diagnostics) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.frames < 2 {
		d.Unavailable = append(d.Unavailable, "capture_timing")
		return
	}
	ms := func(v time.Duration) *int64 { n := v.Milliseconds(); return &n }
	d.CaptureLagMs, d.MaxCaptureLagMs = ms(f.lag), ms(f.maxLag)
	d.MaxFrameGapMs, d.MaxSendMs = ms(f.maxGap), ms(f.maxWrite)
}

// fillRoute reports how the peers are connected, without addresses.
func fillRoute(d *Diagnostics, pc *webrtc.PeerConnection) {
	missing := func() { d.Unavailable = append(d.Unavailable, "route") }
	if pc == nil || pc.SCTP() == nil || pc.SCTP().Transport() == nil || pc.SCTP().Transport().ICETransport() == nil {
		missing()
		return
	}
	ice := pc.SCTP().Transport().ICETransport()
	pair, err := ice.GetSelectedCandidatePair()
	if err != nil || pair == nil || pair.Local == nil || pair.Remote == nil {
		missing()
		return
	}
	d.LocalCandidate, d.RemoteCandidate = pair.Local.Typ.String(), pair.Remote.Typ.String()
	d.Protocol = pair.Local.Protocol.String()
	if stats, ok := ice.GetSelectedCandidatePairStats(); ok && stats.CurrentRoundTripTime > 0 {
		rtt := stats.CurrentRoundTripTime * 1000
		d.RoundTripMs = &rtt
	} else {
		d.Unavailable = append(d.Unavailable, "round_trip")
	}
}

// ffmpegLog reads ffmpeg's stderr: `key=value` progress lines when diagnostics
// are on, and otherwise only errors. It keeps the last few, because ffmpeg
// prints the cause first and a general failure after it.
type ffmpegLog struct {
	mu       sync.Mutex
	partial  []byte
	errors   []string
	progress map[string]string
}

const (
	maxLogLine  = 200
	maxLogLines = 3
)

func (l *ffmpegLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.partial = append(l.partial, p...)
	for {
		i := bytes.IndexByte(l.partial, '\n')
		if i < 0 {
			break
		}
		l.line(string(l.partial[:i]))
		l.partial = l.partial[i+1:]
	}
	if len(l.partial) > 4096 {
		l.partial = l.partial[:0]
	}
	return len(p), nil
}

func (l *ffmpegLog) line(line string) {
	line = avPrefixRe.ReplaceAllString(strings.TrimSpace(line), "")
	if line == "" {
		return
	}
	if key, value, ok := strings.Cut(line, "="); ok && !strings.ContainsAny(key, " :") {
		switch key {
		case "drop_frames", "dup_frames", "speed":
			if l.progress == nil {
				l.progress = map[string]string{}
			}
			l.progress[key] = strings.TrimSpace(value)
		}
		return
	}
	if len(line) > maxLogLine {
		line = line[:maxLogLine]
	}
	l.errors = append(l.errors, strings.ToValidUTF8(line, ""))
	if len(l.errors) > maxLogLines {
		l.errors = l.errors[1:]
	}
}

func (l *ffmpegLog) lastError() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.partial) > 0 {
		l.line(string(l.partial))
		l.partial = nil
	}
	return strings.Join(l.errors, "; ")
}

func (l *ffmpegLog) fill(d *Diagnostics) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if n, err := strconv.ParseUint(l.progress["drop_frames"], 10, 64); err == nil {
		d.EncoderDropped = &n
	}
	if n, err := strconv.ParseUint(l.progress["dup_frames"], 10, 64); err == nil {
		d.EncoderDuplicated = &n
	}
	if n, err := strconv.ParseFloat(strings.TrimSuffix(l.progress["speed"], "x"), 64); err == nil {
		d.EncoderSpeed = &n
	}
	if d.EncoderDropped == nil || d.EncoderDuplicated == nil || d.EncoderSpeed == nil {
		d.Unavailable = append(d.Unavailable, "encoder")
	}
}
