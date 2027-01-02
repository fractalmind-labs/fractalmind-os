package desktop

import (
	"context"
	"errors"
	"strings"
	"testing"
)

const avListing = `[AVFoundation indev @ 0x7f8] AVFoundation video devices:
[AVFoundation indev @ 0x7f8] [0] FaceTime HD Camera
[AVFoundation indev @ 0x7f8] [1] Desk View Camera
[AVFoundation indev @ 0x7f8] [2] Capture screen 0
[AVFoundation indev @ 0x7f8] [3] Capture screen 1
[AVFoundation indev @ 0x7f8] AVFoundation audio devices:
[AVFoundation indev @ 0x7f8] [0] MacBook Pro Microphone
[AVFoundation indev @ 0x7f8] [1] Capture screen 7
: Input/output error
`

func devices(names ...string) []VideoDevice {
	var out []VideoDevice
	for i, n := range names {
		out = append(out, VideoDevice{Index: i, Name: n, Screen: avScreenRe.MatchString(n)})
	}
	return out
}

func TestParseAVFoundationDevices(t *testing.T) {
	got, ok := parseAVFoundationDevices(avListing)
	if !ok || len(got) != 4 {
		t.Fatalf("devices = %+v ok=%v, want 4 video devices", got, ok)
	}
	if got[0].Screen || got[1].Screen || !got[2].Screen || !got[3].Screen || got[2].Index != 2 {
		t.Fatalf("screens misread: %+v", got)
	}
	if got, ok := parseAVFoundationDevices("AVFoundation video devices:\nAVFoundation audio devices:\n"); !ok || len(got) != 0 {
		t.Fatalf("an empty list is still a list: %+v %v", got, ok)
	}
	if _, ok := parseAVFoundationDevices("Unknown input format: 'avfoundation'"); ok {
		t.Fatal("an error message is not a device list")
	}
}

func TestSelectMacScreen(t *testing.T) {
	camera := devices("FaceTime HD Camera", "Capture screen 0", "Capture screen 1")
	for _, tc := range []struct {
		name, display string
		devices       []VideoDevice
		want          string
		err           error
		says          string
	}{
		{"default skips the camera at index 0", "", camera, "Capture screen 0", nil, ""},
		{"index of a screen still works", "2", camera, "Capture screen 1", nil, ""},
		{"old default without a camera", "0", devices("Capture screen 0"), "Capture screen 0", nil, ""},
		{"screen by number", "screen:1", camera, "Capture screen 1", nil, ""},
		{"screen by name", "Capture screen 1", camera, "Capture screen 1", nil, ""},
		{"index of a camera is refused", "0", camera, "", ErrScreenNotFound, `"FaceTime HD Camera", which is not a screen`},
		{"camera by name is refused", "FaceTime HD Camera", camera, "", ErrScreenNotFound, "screen:0"},
		{"second camera moved the index", "1", devices("FaceTime HD Camera", "iPhone Camera", "Capture screen 0"), "", ErrScreenNotFound, "iPhone Camera"},
		{"name survives the same move", "screen:0", devices("FaceTime HD Camera", "iPhone Camera", "Capture screen 0"), "Capture screen 0", nil, ""},
		{"second display unplugged", "screen:1", devices("FaceTime HD Camera", "Capture screen 0"), "", ErrScreenNotFound, "available: Capture screen 0"},
		{"index past the end", "9", camera, "", ErrScreenNotFound, "not available"},
		{"negative index", "-1", camera, "", ErrScreenNotFound, "not available"},
		{"no screen, only a camera", "", devices("FaceTime HD Camera"), "", ErrNoScreen, "connect or wake"},
		{"nothing at all", "", nil, "", ErrNoScreen, "connect or wake"},
		{"ambiguous name", "", append(devices("Capture screen 0"), devices("Capture screen 0")...), "", ErrScreenNotFound, "safely"},
		{"camera that ffmpeg would match first", "", devices("Capture screen 0 Virtual Camera", "Capture screen 0"), "", ErrScreenNotFound, "safely"},
		{"ffmpeg options cannot be smuggled in", "screen:0:0", camera, "", ErrScreenNotFound, "not available"},
	} {
		got, err := selectMacScreen(tc.display, tc.devices)
		if got != tc.want || !errors.Is(err, tc.err) || (tc.says != "" && !strings.Contains(err.Error(), tc.says)) {
			t.Errorf("%s: got %q, %v", tc.name, got, err)
		}
	}
}

func TestResolveDisplay(t *testing.T) {
	old := listMacDevices
	defer func() { listMacDevices = old }()
	calls := 0
	current := devices("Capture screen 0")
	var listErr error
	listMacDevices = func(context.Context, string) ([]VideoDevice, error) { calls++; return current, listErr }

	// Linux and its X display syntax are untouched, and nothing is listed.
	for display, want := range map[string]string{"": ":0", ":1.0+10,20": ":1.0+10,20"} {
		if got, err := resolveDisplay(context.Background(), CaptureConfig{Display: display}, "linux"); got != want || err != nil || calls != 0 {
			t.Fatalf("linux %q = %q, %v (listed %d times)", display, got, err, calls)
		}
	}
	// A camera plugged in between two sessions does not change the source.
	for i := 0; i < 2; i++ {
		if got, err := resolveDisplay(context.Background(), CaptureConfig{}, "darwin"); got != mainScreen || err != nil {
			t.Fatalf("session %d: %q, %v", i, got, err)
		}
		current = devices("iPhone Camera", "Capture screen 0")
	}
	if calls != 2 {
		t.Fatalf("devices must be listed for every session, listed %d times", calls)
	}
	listErr = ErrScreenList
	if got, err := resolveDisplay(context.Background(), CaptureConfig{}, "darwin"); got != "" || !errors.Is(err, ErrScreenList) {
		t.Fatalf("an unreadable list must not fall back to a guess: %q, %v", got, err)
	}
}

func TestListMacDevicesReportsFFmpegWithoutAVFoundation(t *testing.T) {
	if _, err := listMacDevices(context.Background(), "ffmpeg-that-does-not-exist"); !errors.Is(err, ErrScreenList) {
		t.Fatalf("err = %v", err)
	}
}

func TestParseScreenRecording(t *testing.T) {
	for out, want := range map[string]string{"true\n": "granted", "false\n": "denied", "": "unknown", "execution error": "unknown"} {
		if got := parseScreenRecording(out, true); got != want {
			t.Errorf("%q = %q, want %q", out, got, want)
		}
	}
	if got := parseScreenRecording("false", false); got != "unknown" {
		t.Errorf("a failed probe says nothing: %q", got)
	}
	if got := screenRecording("linux"); got != "" {
		t.Errorf("linux has no such permission: %q", got)
	}
}
