// Command envd-desktop serves a WebRTC remote-desktop session: it captures the
// host screen, streams H.264 to a browser, and injects pointer/keyboard input
// received over a data channel. It is the companion binary for envd's remote
// desktop capability.
//
// Signaling requires a bearer token (ENVD_DESKTOP_TOKEN) unless -token "" is
// passed explicitly; input injection is powerful so the endpoint must not be
// anonymous. Deploy behind TLS (or reachable only via the authenticated envd
// tunnel).
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"runtime"
	"strconv"
	"strings"
	"time"

	desktop "github.com/fractalmind-labs/fractalmind-os/runtime/fractalmind-envd/desktop"
	"github.com/pion/webrtc/v4"
)

func main() {
	var (
		bind      = flag.String("bind", ":8090", "HTTP listen address")
		display   = flag.String("display", "", "capture source (Linux X display e.g. :0 ; macOS: screen:0 is the main display, screen:1 the next; empty = :0 or the main display)")
		width     = flag.Int("width", 0, "real screen width for pointer mapping (0 = auto-detect)")
		height    = flag.Int("height", 0, "real screen height for pointer mapping (0 = auto-detect)")
		pixFmt    = flag.String("pixel-format", "", "capture input pixel format (macOS avfoundation is usually uyvy422)")
		fps       = flag.Int("fps", 25, "capture frame rate")
		bitrate   = flag.String("bitrate", "4M", "VP8 target bitrate")
		encH      = flag.Int("encode-height", 720, "encoded video height (720/1080/1440; capped to screen height)")
		token     = flag.String("token", os.Getenv("ENVD_DESKTOP_TOKEN"), "signaling bearer token (empty disables auth)")
		stunURLs  = flag.String("stun", "stun:stun.l.google.com:19302", "comma-separated STUN/TURN urls")
		turnURL   = flag.String("turn", "", "optional TURN url (e.g. turn:host:3478)")
		turnUser  = flag.String("turn-user", "", "TURN username")
		turnPass  = flag.String("turn-pass", "", "TURN credential")
		certFile  = flag.String("cert", "", "TLS certificate file (enables HTTPS)")
		keyFile   = flag.String("key", "", "TLS key file")
		keepAwake = flag.Bool("keep-awake", runtime.GOOS == "darwin", "keep the desktop display/system awake while running (macOS uses caffeinate)")
		parentPID = flag.Int("parent-pid", envInt("FRACTALMIND_SUPERVISOR_PID"), "exit when the supervising parent process disappears")
		diag      = flag.Bool("diagnostics", false, "add timing, drop and connection-route details to /status (no addresses, input or screen content)")
		screens   = flag.Bool("list-screens", false, "macOS: print the screens that -display can select, then exit")
	)
	flag.Parse()
	if *screens {
		if err := listScreens(); err != nil {
			log.Fatalf("[desktop] %v", err)
		}
		return
	}
	if *parentPID > 0 {
		if err := desktop.EnsureOwnProcessGroup(); err != nil {
			log.Printf("[desktop] process-group isolation unavailable: %v", err)
		}
		go func() {
			<-desktop.ParentExited(context.Background(), *parentPID, time.Second)
			log.Printf("[desktop] supervising parent pid=%d exited; stopping", *parentPID)
			desktop.ExitProcessGroup()
		}()
	}

	var ice []webrtc.ICEServer
	for _, u := range strings.Split(*stunURLs, ",") {
		if u = strings.TrimSpace(u); u != "" {
			ice = append(ice, webrtc.ICEServer{URLs: []string{u}})
		}
	}
	if *turnURL != "" {
		ice = append(ice, webrtc.ICEServer{
			URLs:       []string{*turnURL},
			Username:   *turnUser,
			Credential: *turnPass,
		})
	}

	if *token == "" {
		log.Printf("[desktop] WARNING: signaling auth DISABLED (-token empty); anyone who can reach %s can control this host", *bind)
	}

	if *keepAwake {
		guard, err := desktop.NewAwakeGuard(context.Background(), runtime.GOOS)
		if err != nil {
			log.Printf("[desktop] keep-awake unavailable: %v", err)
		} else {
			defer guard.Stop()
			if runtime.GOOS == "darwin" {
				log.Printf("[desktop] macOS keep-awake enabled (caffeinate -dims -w)")
			}
		}
	}

	// Resolve the pointer-mapping screen size. Explicit flags win; otherwise
	// auto-detect the host's logical display so clicks land correctly (incl.
	// Retina) without an operator passing -width/-height.
	sw, sh := *width, *height
	if sw <= 0 || sh <= 0 {
		if dw, dh, ok := desktop.DetectDisplaySize(); ok {
			sw, sh = dw, dh
			log.Printf("[desktop] auto-detected display %dx%d for pointer mapping", sw, sh)
		} else {
			sw, sh = 1280, 720
			log.Printf("[desktop] display auto-detect failed; falling back to %dx%d (pass -width/-height to override)", sw, sh)
		}
	}

	h := desktop.Handler(desktop.HTTPConfig{
		Token: *token,
		Server: desktop.ServerConfig{
			ICEServers:  ice,
			Diagnostics: *diag,
			Capture: desktop.CaptureConfig{
				Display:      *display,
				Width:        sw,
				Height:       sh,
				FPS:          *fps,
				Bitrate:      *bitrate,
				EncodeHeight: *encH,
				PixelFormat:  *pixFmt,
				WakeDisplay:  *keepAwake,
			},
		},
	})

	srv := &http.Server{
		Addr:              *bind,
		Handler:           h,
		ReadHeaderTimeout: 10 * time.Second,
	}

	if *certFile != "" && *keyFile != "" {
		log.Printf("[desktop] listening on %s (HTTPS), capture %dx%d@%dfps encode_height=%d bitrate=%s display=%q", *bind, sw, sh, *fps, *encH, *bitrate, *display)
		log.Fatal(srv.ListenAndServeTLS(*certFile, *keyFile))
	}
	log.Printf("[desktop] listening on %s (HTTP), capture %dx%d@%dfps encode_height=%d bitrate=%s display=%q", *bind, sw, sh, *fps, *encH, *bitrate, *display)
	log.Fatal(srv.ListenAndServe())
}

func listScreens() error {
	if runtime.GOOS != "darwin" {
		return errors.New("-list-screens works on macOS only; on Linux -display takes an X display such as :0")
	}
	devices, err := desktop.ListScreens(context.Background(), "")
	if err != nil {
		return err
	}
	n := 0
	for _, d := range devices {
		if d.Screen {
			fmt.Printf("-display screen:%s\t%s\n", strings.TrimPrefix(d.Name, "Capture screen "), d.Name)
			n++
		}
	}
	if n == 0 {
		return desktop.ErrNoScreen
	}
	return nil
}

func envInt(name string) int {
	value, err := strconv.Atoi(os.Getenv(name))
	if err != nil || value <= 0 {
		return 0
	}
	return value
}
