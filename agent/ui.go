//go:build windows

package main

import (
	"sync"
	"syscall"
	"unsafe"
)

// The UI runs on the main goroutine, which is locked to its OS thread. Other
// goroutines hand work to it with uiDo, which posts a message to a hidden
// window; the window procedure drains the queue on the UI thread.

const (
	wndClass = "RemoteAssistWindow"
	wmRun    = WM_APP + 1
)

type window struct {
	hwnd       uintptr
	onCommand  func(id, code int)
	onClose    func()
	onPaint    func(hdc uintptr, rc RECT)
	onTimer    func(id uintptr)
	bg         uintptr // background brush, 0 = system window colour
	textColor  uintptr
	hasText    bool
	dragAnywhere bool
	defID      int
	fonts      []uintptr
}

var (
	uiMu     sync.Mutex
	uiQueue  []func()
	uiMsgWnd uintptr
	uiWins   = map[uintptr]*window{}
	uiDlgs   []*window
	uiProc   uintptr
	uiWhite  uintptr
)

func uiInit() error {
	uiProc = syscall.NewCallback(wndProc)
	uiWhite = GetStockObject(WHITE_BRUSH)
	icon := LoadIcon(GetModuleHandle(), 1) // from the embedded resource, if any
	if icon == 0 {
		icon = LoadIcon(0, IDI_APPLICATION)
	}
	wc := WNDCLASSEXW{
		Style:      0x0002 | 0x0001, // CS_HREDRAW | CS_VREDRAW
		WndProc:    uiProc,
		Instance:   GetModuleHandle(),
		Icon:       icon,
		IconSm:     icon,
		Cursor:     LoadCursor(IDC_ARROW),
		Background: COLOR_WINDOW + 1,
		ClassName:  wstr(wndClass),
	}
	wc.Size = uint32(unsafe.Sizeof(wc))
	if RegisterClassEx(&wc) == 0 {
		return syscall.GetLastError()
	}
	uiMsgWnd = CreateWindowEx(0, wndClass, "", 0, 0, 0, 0, 0, HWND_MESSAGE, 0)
	if uiMsgWnd == 0 {
		return syscall.GetLastError()
	}
	return nil
}

// uiDo runs fn on the UI thread.
func uiDo(fn func()) {
	uiMu.Lock()
	uiQueue = append(uiQueue, fn)
	uiMu.Unlock()
	PostMessage(uiMsgWnd, wmRun, 0, 0)
}

// uiRun pumps messages until PostQuitMessage.
func uiRun() {
	var msg MSG
	for {
		r := GetMessage(&msg)
		if r == 0 || r == -1 {
			return
		}
		handled := false
		for _, d := range uiDlgs {
			if IsDialogMessage(d.hwnd, &msg) {
				handled = true
				break
			}
		}
		if handled {
			continue
		}
		TranslateMessage(&msg)
		DispatchMessage(&msg)
	}
}

func uiQuit() { PostQuitMessage(0) }

func wndProc(hwnd uintptr, msg uint32, wp, lp uintptr) uintptr {
	if msg == wmRun && hwnd == uiMsgWnd {
		for {
			uiMu.Lock()
			if len(uiQueue) == 0 {
				uiMu.Unlock()
				return 0
			}
			fn := uiQueue[0]
			uiQueue = uiQueue[1:]
			uiMu.Unlock()
			fn()
		}
	}
	w := uiWins[hwnd]
	if w == nil {
		return DefWindowProc(hwnd, msg, wp, lp)
	}
	switch msg {
	case WM_COMMAND:
		if w.onCommand != nil {
			w.onCommand(lo16(wp), hi16(wp))
		}
		return 0
	case WM_CLOSE:
		if w.onClose != nil {
			w.onClose()
		} else {
			DestroyWindow(hwnd)
		}
		return 0
	case WM_DESTROY:
		delete(uiWins, hwnd)
		for i, d := range uiDlgs {
			if d == w {
				uiDlgs = append(uiDlgs[:i], uiDlgs[i+1:]...)
				break
			}
		}
		for _, f := range w.fonts {
			DeleteObject(f)
		}
		return 0
	case WM_PAINT:
		if w.onPaint != nil {
			var ps PAINTSTRUCT
			hdc := BeginPaint(hwnd, &ps)
			w.onPaint(hdc, GetClientRect(hwnd))
			EndPaint(hwnd, &ps)
			return 0
		}
	case WM_ERASEBKGND:
		if w.bg != 0 {
			rc := GetClientRect(hwnd)
			FillRect(wp, &rc, w.bg)
			return 1
		}
	case WM_TIMER:
		if w.onTimer != nil {
			w.onTimer(wp)
		}
		return 0
	case WM_CTLCOLORSTATIC:
		SetBkMode(wp, TRANSPARENT)
		if w.hasText {
			SetTextColor(wp, w.textColor)
		}
		if w.bg != 0 {
			return w.bg
		}
		return uiWhite
	case WM_NCHITTEST:
		if w.dragAnywhere {
			r := DefWindowProc(hwnd, msg, wp, lp)
			if r == HTCLIENT {
				return HTCAPTION
			}
			return r
		}
	case DM_GETDEFID:
		if w.defID != 0 {
			return uintptr(DC_HASDEFID)<<16 | uintptr(w.defID)
		}
	case DM_SETDEFID:
		w.defID = int(wp)
		return 1
	}
	return DefWindowProc(hwnd, msg, wp, lp)
}

// newWindow creates a top-level window with the given client size, centred on
// the primary monitor. Must be called on the UI thread.
func newWindow(title string, style, exStyle uint32, cw, ch int, dialog bool) *window {
	rc := RECT{0, 0, int32(cw), int32(ch)}
	AdjustWindowRectEx(&rc, style, exStyle)
	ww, wh := int(rc.Right-rc.Left), int(rc.Bottom-rc.Top)
	sx, sy := int(GetSystemMetrics(SM_CXSCREEN)), int(GetSystemMetrics(SM_CYSCREEN))
	x, y := (sx-ww)/2, (sy-wh)/2
	if y < 0 {
		y = 0
	}
	h := CreateWindowEx(exStyle, wndClass, title, style, x, y, ww, wh, 0, 0)
	w := &window{hwnd: h}
	uiWins[h] = w
	if dialog {
		uiDlgs = append(uiDlgs, w)
	}
	return w
}

func (w *window) control(class, text string, style uint32, x, y, cx, cy, id int, font uintptr) uintptr {
	h := CreateWindowEx(0, class, text, WS_CHILD|WS_VISIBLE|style, x, y, cx, cy, w.hwnd, uintptr(id))
	if font != 0 {
		SendMessage(h, WM_SETFONT, font, 1)
	}
	return h
}

func (w *window) font(dpi, pt int, weight int) uintptr {
	f := CreateFont(-(pt*dpi + 36)/72, weight, "Segoe UI")
	w.fonts = append(w.fonts, f)
	return f
}

func (w *window) show() {
	ShowWindow(w.hwnd, SW_SHOW)
	SetWindowPos(w.hwnd, HWND_TOPMOST, 0, 0, 0, 0, SWP_NOMOVE|SWP_NOSIZE|SWP_SHOWWINDOW)
	SetForegroundWindow(w.hwnd)
}

func (w *window) destroy() {
	if w.hwnd != 0 {
		DestroyWindow(w.hwnd)
		w.hwnd = 0
	}
}

// msgBox shows a modal, topmost message box. Call on the UI thread.
func msgBox(title, text string, flags uint32) {
	MessageBox(0, text, title, flags|MB_OK|MB_TOPMOST|MB_SETFOREGROUND)
}
