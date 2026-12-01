//go:build windows

package main

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"remoteassist/proto"
)

const (
	idAllow    = 1 // IDOK
	idDeny     = 2 // IDCANCEL
	idCombo    = 10
	idEdit     = 11
	idEndBtn   = 12
	timerTick  = 1
)

func durationLabel(m int) string {
	switch {
	case m < 60:
		return fmt.Sprintf("%d minutes", m)
	case m == 60:
		return "1 hour"
	case m%60 == 0:
		return fmt.Sprintf("%d hours", m/60)
	default:
		return fmt.Sprintf("%dh %02dm", m/60, m%60)
	}
}

// showConsent shows the consent dialog. done runs on the UI thread exactly
// once: when the client clicks Allow/Deny, closes the window, or when the
// window is destroyed by cancelConsent.
func showConsent(info proto.SessionInfo, done func(granted bool, minutes int)) *window {
	dpi := GetDpiForSystem()
	s := func(v int) int { return v * dpi / 96 }
	cw, ch := s(480), s(392)
	title := fmt.Sprintf("%s — %s", info.Product, info.Company)
	w := newWindow(title, WS_OVERLAPPED|WS_CAPTION|WS_SYSMENU, WS_EX_TOPMOST|WS_EX_DLGMODALFRAME, cw, ch, true)
	fN := w.font(dpi, 10, FW_NORMAL)
	fB := w.font(dpi, 13, FW_SEMIBOLD)
	fS := w.font(dpi, 9, FW_NORMAL)

	m := s(20)
	y := s(16)
	w.control("STATIC", "Remote support request", SS_LEFT|SS_NOPREFIX, m, y, cw-2*m, s(28), 0, fB)
	y += s(34)
	who := fmt.Sprintf("%s from %s would like to view and control this computer.", info.Technician, info.Company)
	w.control("STATIC", who, SS_LEFT|SS_NOPREFIX, m, y, cw-2*m, s(42), 0, fN)
	y += s(46)
	if info.ClientName != "" {
		w.control("STATIC", "Session for: "+info.ClientName, SS_LEFT|SS_NOPREFIX, m, y, cw-2*m, s(20), 0, fN)
		y += s(24)
	}
	bullets := "•  A banner stays on screen for the whole session. Close it or click End session at any time.\n" +
		"•  You keep full control of your own mouse and keyboard.\n" +
		"•  Nothing is installed and nothing stays on this computer afterwards.\n" +
		"•  The session ends automatically after the time you choose below."
	w.control("STATIC", bullets, SS_LEFT|SS_NOPREFIX, m, y, cw-2*m, s(112), 0, fS)
	y += s(118)
	w.control("STATIC", "Allow access for:", SS_LEFT|SS_NOPREFIX, m, y+s(4), s(130), s(22), 0, fN)
	combo := w.control("COMBOBOX", "", CBS_DROPDOWNLIST|WS_TABSTOP|WS_VSCROLL, m+s(130), y, s(160), s(200), idCombo, fN)
	sel := 0
	for i, o := range info.Options {
		SendMessageStr(combo, CB_ADDSTRING, 0, durationLabel(o))
		if o == info.DefaultMinutes {
			sel = i
		}
	}
	SendMessage(combo, CB_SETCURSEL, uintptr(sel), 0)
	y += s(40)
	w.control("STATIC", "Only click Allow if you asked for this support and recognise the technician.", SS_LEFT|SS_NOPREFIX, m, y, cw-2*m, s(20), 0, fS)

	bw, bh := s(110), s(32)
	by := ch - bh - s(18)
	w.control("BUTTON", "Deny", BS_PUSHBUTTON|WS_TABSTOP|WS_GROUP, cw-m-2*bw-s(10), by, bw, bh, idDeny, fN)
	allow := w.control("BUTTON", "Allow", BS_DEFPUSHBUTTON|WS_TABSTOP, cw-m-bw, by, bw, bh, idAllow, fN)
	w.defID = idAllow

	finished := false
	finish := func(granted bool, minutes int) {
		if finished {
			return
		}
		finished = true
		w.destroy()
		done(granted, minutes)
	}
	w.onCommand = func(id, code int) {
		switch id {
		case idAllow:
			i := int(SendMessage(combo, CB_GETCURSEL, 0, 0))
			if i < 0 || i >= len(info.Options) {
				i = sel
			}
			finish(true, info.Options[i])
		case idDeny:
			finish(false, 0)
		}
	}
	w.onClose = func() { finish(false, 0) }
	w.show()
	SetFocus(allow)
	return w
}

// showCodeDialog asks for the 8-character fallback code.
func showCodeDialog(product, company string, done func(code string, ok bool)) {
	dpi := GetDpiForSystem()
	s := func(v int) int { return v * dpi / 96 }
	cw, ch := s(420), s(190)
	w := newWindow(product+" — "+company, WS_OVERLAPPED|WS_CAPTION|WS_SYSMENU, WS_EX_TOPMOST|WS_EX_DLGMODALFRAME, cw, ch, true)
	fN := w.font(dpi, 10, FW_NORMAL)
	fB := w.font(dpi, 12, FW_SEMIBOLD)
	fC := w.font(dpi, 14, FW_NORMAL)
	m := s(20)
	w.control("STATIC", "Enter your support code", SS_LEFT|SS_NOPREFIX, m, s(14), cw-2*m, s(26), 0, fB)
	w.control("STATIC", "Type the 8-character code shown on the support page or given to you by your technician.", SS_LEFT|SS_NOPREFIX, m, s(44), cw-2*m, s(40), 0, fN)
	edit := w.control("EDIT", "", WS_BORDER|WS_TABSTOP|ES_AUTOHSCROLL|ES_UPPERCASE, m, s(90), s(200), s(32), idEdit, fC)
	SendMessage(edit, EM_SETLIMITTEXT, 12, 0)
	bw, bh := s(100), s(30)
	by := ch - bh - s(16)
	w.control("BUTTON", "Cancel", BS_PUSHBUTTON|WS_TABSTOP|WS_GROUP, cw-m-2*bw-s(10), by, bw, bh, idDeny, fN)
	w.control("BUTTON", "Continue", BS_DEFPUSHBUTTON|WS_TABSTOP, cw-m-bw, by, bw, bh, idAllow, fN)
	w.defID = idAllow
	finished := false
	w.onCommand = func(id, code int) {
		switch id {
		case idAllow:
			c := normalizeCode(GetWindowText(edit))
			if len(c) != 8 {
				msgBox(product, "The code is 8 letters and digits, for example K7PM-3XQD.", MB_ICONWARNING)
				SetFocus(edit)
				return
			}
			if finished {
				return
			}
			finished = true
			w.destroy()
			done(c, true)
		case idDeny:
			if finished {
				return
			}
			finished = true
			w.destroy()
			done("", false)
		}
	}
	w.onClose = func() {
		if finished {
			return
		}
		finished = true
		w.destroy()
		done("", false)
	}
	w.show()
	SetFocus(edit)
}

func normalizeCode(s string) string {
	var sb strings.Builder
	for _, r := range strings.ToUpper(s) {
		if (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			sb.WriteRune(r)
		}
	}
	return sb.String()
}

// indicator is the always-on-top session banner.
type indicator struct {
	w      *window
	tech   string
	co     string
	endsAt time.Time
	brush  uintptr
	fB     uintptr
	fN     uintptr
}

func parseColor(hex string, def uintptr) uintptr {
	hex = strings.TrimPrefix(hex, "#")
	if len(hex) != 6 {
		return def
	}
	v, err := strconv.ParseUint(hex, 16, 32)
	if err != nil {
		return def
	}
	return rgb(byte(v>>16), byte(v>>8), byte(v))
}

func showIndicator(tech, company, color string, endsAt time.Time, onEnd func()) *indicator {
	dpi := GetDpiForSystem()
	s := func(v int) int { return v * dpi / 96 }
	cw, ch := s(600), s(46)
	ind := &indicator{tech: tech, co: company, endsAt: endsAt}
	ind.brush = CreateSolidBrush(parseColor(color, rgb(0x0b, 0x2a, 0x4a)))
	w := newWindow("Remote support session", WS_POPUP|WS_BORDER, WS_EX_TOPMOST|WS_EX_TOOLWINDOW|WS_EX_NOACTIVATE, cw, ch, false)
	ind.w = w
	w.bg = ind.brush
	w.dragAnywhere = true
	ind.fB = w.font(dpi, 10, FW_SEMIBOLD)
	ind.fN = w.font(dpi, 9, FW_NORMAL)
	bw, bh := s(110), s(28)
	w.control("BUTTON", "End session", BS_PUSHBUTTON, cw-bw-s(10), (ch-bh)/2, bw, bh, idEndBtn, ind.fB)
	w.onPaint = func(hdc uintptr, rc RECT) {
		SetBkMode(hdc, TRANSPARENT)
		SetTextColor(hdc, rgb(255, 255, 255))
		left := time.Until(ind.endsAt).Round(time.Minute)
		if left < 0 {
			left = 0
		}
		line1 := fmt.Sprintf("%s from %s is connected to this computer", ind.tech, ind.co)
		line2 := fmt.Sprintf("Session ends at %s  (%s left)  ·  drag to move  ·  close to end", ind.endsAt.Format("15:04"), fmtLeft(left))
		r1 := RECT{rc.Left + int32(s(14)), rc.Top + int32(s(5)), rc.Right - int32(bw+s(24)), rc.Top + int32(s(24))}
		r2 := RECT{rc.Left + int32(s(14)), rc.Top + int32(s(24)), rc.Right - int32(bw+s(24)), rc.Bottom - int32(s(2))}
		SelectObject(hdc, ind.fB)
		DrawText(hdc, line1, &r1, DT_LEFT|DT_SINGLELINE|DT_VCENTER|DT_NOPREFIX|DT_END_ELLIPSIS)
		SelectObject(hdc, ind.fN)
		DrawText(hdc, line2, &r2, DT_LEFT|DT_SINGLELINE|DT_VCENTER|DT_NOPREFIX|DT_END_ELLIPSIS)
	}
	w.onCommand = func(id, code int) {
		if id == idEndBtn {
			onEnd()
		}
	}
	w.onClose = func() { onEnd() }
	w.onTimer = func(id uintptr) { InvalidateRect(w.hwnd) }
	// top centre of the primary monitor
	rc := RECT{0, 0, int32(cw), int32(ch)}
	AdjustWindowRectEx(&rc, WS_POPUP|WS_BORDER, WS_EX_TOPMOST|WS_EX_TOOLWINDOW)
	ww := int(rc.Right - rc.Left)
	x := (int(GetSystemMetrics(SM_CXSCREEN)) - ww) / 2
	SetWindowPos(w.hwnd, HWND_TOPMOST, x, s(6), 0, 0, SWP_NOSIZE|SWP_NOACTIVATE|SWP_SHOWWINDOW)
	SetTimer(w.hwnd, timerTick, 15000)
	return ind
}

func (ind *indicator) close() {
	if ind == nil || ind.w == nil {
		return
	}
	KillTimer(ind.w.hwnd, timerTick)
	ind.w.destroy()
	DeleteObject(ind.brush)
	ind.w = nil
}

func fmtLeft(d time.Duration) string {
	h := int(d.Hours())
	m := int(d.Minutes()) % 60
	if h > 0 {
		return fmt.Sprintf("%dh %02dm", h, m)
	}
	return fmt.Sprintf("%d min", m)
}
