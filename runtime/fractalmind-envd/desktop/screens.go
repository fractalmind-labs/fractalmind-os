package desktop

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// On macOS avfoundation numbers cameras first and screens after them, so a
// fixed index can be a camera, and plugging one in moves every screen. ffmpeg
// also accepts a screen by name ("Capture screen 0"), counted among screens
// only. Selection therefore always ends in a screen name that the current
// device list confirms, never in an index and never in a camera.

// mainScreen is the macOS main display, the one pointer mapping refers to.
const mainScreen = "Capture screen 0"

// listTimeout bounds device listing, which runs when a viewer connects.
const listTimeout = 5 * time.Second

var (
	// ErrNoScreen means the host currently has no screen to capture.
	ErrNoScreen = errors.New("no_screen")
	// ErrScreenNotFound means the configured screen is missing or not a screen.
	ErrScreenNotFound = errors.New("screen_not_found")
	// ErrScreenList means the device list could not be read.
	ErrScreenList = errors.New("screen_list_unavailable")
)

// VideoDevice is one entry of ffmpeg's avfoundation video device list.
type VideoDevice struct {
	Index  int
	Name   string
	Screen bool
}

var (
	avPrefixRe = regexp.MustCompile(`^\[[^\]]*@[^\]]*\]\s*`)
	avDeviceRe = regexp.MustCompile(`^\[(\d+)\]\s+(.+?)\s*$`)
	avScreenRe = regexp.MustCompile(`^Capture screen \d+$`)
)

// parseAVFoundationDevices reads the video part of
// `ffmpeg -f avfoundation -list_devices true -i ""`. ok is false when the
// output holds no device list at all, which is not the same as an empty one.
func parseAVFoundationDevices(out string) (devices []VideoDevice, ok bool) {
	video := false
	for _, line := range strings.Split(out, "\n") {
		line = avPrefixRe.ReplaceAllString(strings.TrimSpace(line), "")
		switch {
		case strings.HasPrefix(line, "AVFoundation video devices:"):
			video, ok = true, true
		case strings.HasPrefix(line, "AVFoundation audio devices:"):
			video = false
		case video:
			m := avDeviceRe.FindStringSubmatch(line)
			if m == nil {
				continue
			}
			index, err := strconv.Atoi(m[1])
			if err != nil {
				continue
			}
			devices = append(devices, VideoDevice{Index: index, Name: m[2], Screen: avScreenRe.MatchString(m[2])})
		}
	}
	return devices, ok
}

// selectMacScreen turns the configured display into a screen name that exists
// now. Accepted: "" (main display), "screen:N" or "Capture screen N" (Nth
// screen), and a bare avfoundation index, kept for existing setups, as long as
// that index is a screen.
func selectMacScreen(display string, devices []VideoDevice) (string, error) {
	var screens []string
	for _, d := range devices {
		if d.Screen {
			screens = append(screens, d.Name)
		}
	}
	if len(screens) == 0 {
		return "", fmt.Errorf("%w: macOS reports no screen to capture; connect or wake a display and log in to the desktop", ErrNoScreen)
	}
	choices := strings.Join(screens, ", ")
	display = strings.TrimSpace(display)
	name := display
	if display == "" {
		name = mainScreen
	} else if n, found := strings.CutPrefix(display, "screen:"); found {
		name = "Capture screen " + n
	} else if index, err := strconv.Atoi(display); err == nil {
		name = ""
		for _, d := range devices {
			if d.Index != index {
				continue
			}
			if !d.Screen {
				return "", fmt.Errorf("%w: -display %d is %q, which is not a screen; use -display screen:0 (available: %s)", ErrScreenNotFound, index, d.Name, choices)
			}
			name = d.Name
		}
	}
	matches := 0
	for _, d := range devices {
		if name == "" {
			break
		}
		if d.Name == name {
			matches++
		} else if !d.Screen && strings.HasPrefix(d.Name, name) {
			// ffmpeg matches camera names by prefix before it looks at screens.
			matches += 2
		}
	}
	if !avScreenRe.MatchString(name) || matches == 0 {
		return "", fmt.Errorf("%w: -display %q is not available now; use -display screen:0 (available: %s)", ErrScreenNotFound, display, choices)
	}
	if matches > 1 {
		return "", fmt.Errorf("%w: another video device uses the name %q, so the screen cannot be picked safely", ErrScreenNotFound, name)
	}
	return name, nil
}

// listMacDevices is replaced in tests.
var listMacDevices = func(ctx context.Context, ffmpeg string) ([]VideoDevice, error) {
	ctx, cancel := context.WithTimeout(ctx, listTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, ffmpeg, "-hide_banner", "-f", "avfoundation", "-list_devices", "true", "-i", "")
	var out bytes.Buffer
	cmd.Stderr = &out
	runErr := cmd.Run() // ffmpeg always exits non-zero after listing
	devices, ok := parseAVFoundationDevices(out.String())
	if !ok {
		if ctx.Err() != nil {
			runErr = ctx.Err()
		}
		return nil, fmt.Errorf("%w: ffmpeg did not list avfoundation devices: %v", ErrScreenList, runErr)
	}
	return devices, nil
}

// ListScreens returns the video devices of a macOS host.
func ListScreens(ctx context.Context, ffmpeg string) ([]VideoDevice, error) {
	if ffmpeg == "" {
		ffmpeg = "ffmpeg"
	}
	return listMacDevices(ctx, ffmpeg)
}

// resolveDisplay returns the source to hand to ffmpeg. It runs for every
// capture start because displays and cameras come and go between sessions.
func resolveDisplay(ctx context.Context, cfg CaptureConfig, goos string) (string, error) {
	if goos != "darwin" {
		if cfg.Display == "" {
			return defaultDisplay(goos), nil
		}
		return cfg.Display, nil
	}
	devices, err := listMacDevices(ctx, cfg.FFmpegPath)
	if err != nil {
		return "", err
	}
	return selectMacScreen(cfg.Display, devices)
}

// screenRecording asks macOS whether this process may record the screen. It
// never prompts. The result is a hint for the operator, not a gate: capture
// still starts, because a wrong answer must not take a working host offline.
func screenRecording(goos string) string {
	if goos != "darwin" {
		return ""
	}
	out, ok := runOut("osascript", "-l", "JavaScript", "-e",
		`ObjC.import("CoreGraphics"); ObjC.bindFunction("CGPreflightScreenCaptureAccess", ["bool", []]); $.CGPreflightScreenCaptureAccess()`)
	return parseScreenRecording(out, ok)
}

func parseScreenRecording(out string, ok bool) string {
	switch answer := strings.TrimSpace(out); {
	case ok && (answer == "true" || answer == "1"):
		return "granted"
	case ok && (answer == "false" || answer == "0"):
		return "denied"
	default:
		return "unknown"
	}
}
