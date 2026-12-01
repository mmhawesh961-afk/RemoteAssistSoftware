//go:build windows

// RemoteAssist agent: a portable, attended remote support client.
//
// It runs as the signed-in user, shows a consent dialog naming the technician
// and company, keeps an always-on-top banner for the whole session, enforces
// the session deadline locally, and exits. It installs nothing, writes
// nothing to disk or the registry, and cannot be used without a fresh
// one-time link from the server.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/user"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"golang.org/x/sys/windows"

	"remoteassist/proto"
)

// Set at build time: -ldflags "-X main.serverURL=https://support.example.com"
var serverURL = ""

// Set at build time from the git tag: -ldflags "-X main.buildVersion=v1.0.0".
var buildVersion = "dev"

const agentVersion = "1.0.0"

var reTokenName = regexp.MustCompile(`(?i)remoteassist-([a-z2-7]{32})`)

func init() { runtime.LockOSThread() }

func main() {
	setDPIAware()
	if err := uiInit(); err != nil {
		return
	}
	if serverURL == "" {
		msgBox("Remote Assist", "This program was built without a server address and cannot be used.", MB_ICONERROR)
		return
	}
	token := tokenFromExe()
	if token != "" {
		go runSession(token, "")
	} else {
		showCodeDialog("Remote Assist", hostFromURL(serverURL), func(code string, ok bool) {
			if !ok {
				uiQuit()
				return
			}
			go runSession("", code)
		})
	}
	uiRun()
}

func tokenFromExe() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	m := reTokenName.FindStringSubmatch(filepath.Base(exe))
	if m == nil {
		return ""
	}
	return strings.ToLower(m[1])
}

func hostFromURL(s string) string {
	u, err := url.Parse(s)
	if err != nil {
		return s
	}
	return u.Host
}

func wsURL(path string) string {
	u, _ := url.Parse(serverURL)
	switch u.Scheme {
	case "https":
		u.Scheme = "wss"
	case "http":
		u.Scheme = "ws"
	}
	u.Path = path
	return u.String()
}

func osVersion() string {
	v := windows.RtlGetVersion()
	return fmt.Sprintf("Windows %d.%d.%d", v.MajorVersion, v.MinorVersion, v.BuildNumber)
}

func currentUser() string {
	if u, err := user.Current(); err == nil {
		return u.Username
	}
	return os.Getenv("USERNAME")
}

type inMsg struct {
	ctl proto.Control
	raw []byte
}

// session owns one connection to the relay.
type session struct {
	ctx     context.Context
	cancel  context.CancelFunc
	conn    *websocket.Conn
	in      chan inMsg
	ctrl    chan proto.Control
	curMon  proto.Monitor
	monMu   sync.Mutex
	endOnce sync.Once
	ind     *indicator
	info    proto.SessionInfo
}

func (s *session) send(v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(s.ctx, 10*time.Second)
	defer cancel()
	return s.conn.Write(ctx, websocket.MessageText, b)
}

func (s *session) sendBinary(b []byte) error {
	ctx, cancel := context.WithTimeout(s.ctx, 15*time.Second)
	defer cancel()
	return s.conn.Write(ctx, websocket.MessageBinary, b)
}

func (s *session) reader() {
	defer close(s.in)
	for {
		typ, data, err := s.conn.Read(s.ctx)
		if err != nil {
			return
		}
		if typ != websocket.MessageText {
			continue
		}
		var m proto.Control
		if json.Unmarshal(data, &m) != nil {
			continue
		}
		select {
		case s.in <- inMsg{m, data}:
		case <-s.ctx.Done():
			return
		}
	}
}

// wait returns the next message of one of the given types, or an error/bye.
func (s *session) wait(timeout time.Duration, types ...string) (inMsg, bool) {
	t := time.NewTimer(timeout)
	defer t.Stop()
	for {
		select {
		case <-t.C:
			return inMsg{}, false
		case m, ok := <-s.in:
			if !ok {
				return inMsg{}, false
			}
			if m.ctl.Type == "error" || m.ctl.Type == "bye" {
				return m, true
			}
			for _, ty := range types {
				if m.ctl.Type == ty {
					return m, true
				}
			}
		}
	}
}

func fail(title, text string) {
	uiDo(func() {
		msgBox(title, text, MB_ICONERROR)
		uiQuit()
	})
}

func runSession(token, code string) {
	ctx, cancel := context.WithCancel(context.Background())
	s := &session{ctx: ctx, cancel: cancel, in: make(chan inMsg, 256), ctrl: make(chan proto.Control, 256)}
	title := "Remote Assist"

	dctx, dcancel := context.WithTimeout(ctx, 20*time.Second)
	conn, _, err := websocket.Dial(dctx, wsURL("/ws/agent"), &websocket.DialOptions{
		HTTPClient:      &http.Client{},
		CompressionMode: websocket.CompressionDisabled,
	})
	dcancel()
	if err != nil {
		fail(title, "Could not reach the support server at "+hostFromURL(serverURL)+".\n\nPlease check your internet connection and try again, or contact your technician.")
		return
	}
	s.conn = conn
	conn.SetReadLimit(1 << 20)
	defer conn.CloseNow()
	go s.reader()

	host, _ := os.Hostname()
	version := agentVersion
	if buildVersion != "dev" && buildVersion != "" {
		version = buildVersion
	}
	hello := proto.Hello{Type: "hello", Token: token, Code: code, Hostname: host, User: currentUser(), OS: osVersion(), Version: version, Proto: proto.Version}
	if err := s.send(hello); err != nil {
		fail(title, "Lost the connection to the support server.")
		return
	}
	m, ok := s.wait(30*time.Second, "session_info")
	if !ok {
		fail(title, "The support server did not answer in time.")
		return
	}
	if m.ctl.Type != "session_info" {
		fail(title, serverMessage(m.ctl))
		return
	}
	if err := json.Unmarshal(m.raw, &s.info); err != nil {
		fail(title, "Unexpected answer from the support server.")
		return
	}
	title = s.info.Product
	if title == "" {
		title = "Remote Assist"
	}

	// consent dialog on the UI thread; the answer comes back on a channel
	type answer struct {
		granted bool
		minutes int
	}
	ans := make(chan answer, 1)
	var dlg *window
	uiDo(func() {
		dlg = showConsent(s.info, func(granted bool, minutes int) { ans <- answer{granted, minutes} })
	})

	var a answer
	select {
	case a = <-ans:
	case m, ok := <-s.in:
		// server gave up (consent timeout) or died while the dialog was open
		uiDo(func() {
			if dlg != nil {
				dlg.destroy()
			}
		})
		if ok && m.ctl.Type == "bye" && m.ctl.Reason == "consent_timeout" {
			fail(title, "No answer was given in time, so the support request was cancelled.\n\nAsk your technician for a new link if you still need help.")
		} else {
			fail(title, "Lost the connection to the support server before the session started.")
		}
		return
	}
	if err := s.send(proto.Consent{Type: "consent", Granted: a.granted, Minutes: a.minutes}); err != nil {
		fail(title, "Lost the connection to the support server.")
		return
	}
	if !a.granted {
		conn.Close(websocket.StatusNormalClosure, "denied")
		uiDo(uiQuit)
		return
	}
	m, ok = s.wait(30*time.Second, "session_start")
	if !ok || m.ctl.Type != "session_start" {
		if ok {
			fail(title, serverMessage(m.ctl))
		} else {
			fail(title, "The support server did not confirm the session.")
		}
		return
	}
	var start proto.SessionStart
	_ = json.Unmarshal(m.raw, &start)

	// Deadline: the earlier of what the client chose and what the server set.
	deadline := time.Now().Add(time.Duration(a.minutes) * time.Minute)
	if srv := time.Unix(start.EndsAt, 0); srv.Before(deadline) {
		deadline = srv
	}
	if max := time.Now().Add(time.Duration(s.info.MaxMinutes) * time.Minute); max.Before(deadline) {
		deadline = max
	}

	uiDo(func() {
		s.ind = showIndicator(s.info.Technician, s.info.Company, s.info.Color, deadline, func() { s.end("client_ended") })
	})
	ttl := time.AfterFunc(time.Until(deadline), func() { s.end("ttl_expired") })
	defer ttl.Stop()

	go s.captureLoop()

	for {
		m, ok := <-s.in
		if !ok {
			s.end("connection_lost")
			return
		}
		c := m.ctl
		switch c.Type {
		case "mouse":
			mon := s.monitor()
			switch c.Action {
			case "move":
				mouseMove(mon, c.X, c.Y)
			case "down", "up":
				mouseMove(mon, c.X, c.Y)
				mouseButton(c.Button, c.Action == "down")
			}
		case "wheel":
			mouseMove(s.monitor(), c.X, c.Y)
			mouseWheel(c.DX, c.DY)
		case "key":
			keyEvent(c.Code, c.Key, c.Action == "down")
		case "viewer", "monitor", "quality", "keyframe", "ack":
			select {
			case s.ctrl <- c:
			default:
			}
		case "bye":
			s.end(c.Reason)
			return
		}
	}
}

func serverMessage(c proto.Control) string {
	if c.Message != "" {
		return c.Message
	}
	return "The support server refused the connection (" + c.Reason + ")."
}

func (s *session) monitor() proto.Monitor {
	s.monMu.Lock()
	defer s.monMu.Unlock()
	return s.curMon
}

func (s *session) setMonitor(m proto.Monitor) {
	s.monMu.Lock()
	s.curMon = m
	s.monMu.Unlock()
}

// end finishes the session exactly once, from any goroutine.
func (s *session) end(reason string) {
	s.endOnce.Do(func() {
		local := reason == "client_ended" || reason == "ttl_expired" && s.ctx.Err() == nil
		if local {
			_ = s.send(proto.Control{Type: "bye", Reason: reason})
		}
		s.conn.Close(websocket.StatusNormalClosure, reason)
		s.cancel()
		tech, co := s.info.Technician, s.info.Company
		title := s.info.Product
		uiDo(func() {
			s.ind.close()
			switch reason {
			case "client_ended", "denied":
			case "ttl_expired":
				msgBox(title, "The support session has ended because the time you allowed has run out.\n\nNothing was left on this computer.", MB_ICONINFO)
			case "technician_ended":
				msgBox(title, fmt.Sprintf("%s from %s has ended the support session.\n\nNothing was left on this computer.", tech, co), MB_ICONINFO)
			default:
				msgBox(title, "The connection to the support server was lost, so the session has ended.\n\nNothing was left on this computer.", MB_ICONWARNING)
			}
			uiQuit()
		})
	})
}

// captureLoop owns the capturer. It only grabs frames while a technician is
// watching, keeps at most two frames in flight, and pauses when the viewer
// stops acknowledging.
func (s *session) captureLoop() {
	runtime.LockOSThread()
	cap := newCapturer()
	cap.refreshMonitors()
	if err := cap.selectMonitor(0); err != nil {
		return
	}
	s.setMonitor(cap.mon)

	viewer := false
	inflight := 0
	keyframe := true
	lastSend := time.Now()
	const interval = 66 * time.Millisecond
	const maxInflight = 2

	handle := func(c proto.Control) {
		switch c.Type {
		case "viewer":
			viewer = c.Connected
			if viewer {
				cap.refreshMonitors()
				if cap.cur >= len(cap.monitors) {
					_ = cap.selectMonitor(0)
				}
				_ = s.send(cap.monitorsMsg())
				keyframe = true
				inflight = 0
			}
		case "ack":
			if inflight > 0 {
				inflight--
			}
		case "keyframe":
			keyframe = true
		case "monitor":
			cap.refreshMonitors()
			if err := cap.selectMonitor(c.Index); err == nil {
				s.setMonitor(cap.mon)
				_ = s.send(cap.monitorsMsg())
				keyframe = true
				inflight = 0
			}
		case "quality":
			if cap.setQuality(c.Level) {
				inflight = 0
			}
			keyframe = true
		}
	}

	for {
		if !viewer {
			select {
			case <-s.ctx.Done():
				return
			case c := <-s.ctrl:
				handle(c)
			}
			continue
		}
		select {
		case <-s.ctx.Done():
			return
		case c := <-s.ctrl:
			handle(c)
			continue
		case <-time.After(interval):
		}
		if inflight >= maxInflight {
			if time.Since(lastSend) > 3*time.Second {
				inflight = 0 // acks lost; do not stall forever
			} else {
				continue
			}
		}
		frame, err := cap.grab(keyframe)
		if err != nil || frame == nil {
			continue
		}
		keyframe = false
		if err := s.sendBinary(frame); err != nil {
			return
		}
		inflight++
		lastSend = time.Now()
	}
}
