//go:build windows

package main

import (
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Raw Win32 bindings. No cgo: every call goes through syscall.

var (
	user32   = windows.NewLazySystemDLL("user32.dll")
	gdi32    = windows.NewLazySystemDLL("gdi32.dll")
	kernel32 = windows.NewLazySystemDLL("kernel32.dll")

	pRegisterClassExW              = user32.NewProc("RegisterClassExW")
	pCreateWindowExW               = user32.NewProc("CreateWindowExW")
	pDefWindowProcW                = user32.NewProc("DefWindowProcW")
	pGetMessageW                   = user32.NewProc("GetMessageW")
	pTranslateMessage              = user32.NewProc("TranslateMessage")
	pDispatchMessageW              = user32.NewProc("DispatchMessageW")
	pIsDialogMessageW              = user32.NewProc("IsDialogMessageW")
	pPostQuitMessage               = user32.NewProc("PostQuitMessage")
	pPostMessageW                  = user32.NewProc("PostMessageW")
	pSendMessageW                  = user32.NewProc("SendMessageW")
	pShowWindow                    = user32.NewProc("ShowWindow")
	pDestroyWindow                 = user32.NewProc("DestroyWindow")
	pSetWindowPos                  = user32.NewProc("SetWindowPos")
	pSetForegroundWindow           = user32.NewProc("SetForegroundWindow")
	pSetFocus                      = user32.NewProc("SetFocus")
	pGetClientRect                 = user32.NewProc("GetClientRect")
	pAdjustWindowRectEx            = user32.NewProc("AdjustWindowRectEx")
	pBeginPaint                    = user32.NewProc("BeginPaint")
	pEndPaint                      = user32.NewProc("EndPaint")
	pFillRect                      = user32.NewProc("FillRect")
	pDrawTextW                     = user32.NewProc("DrawTextW")
	pGetWindowTextW                = user32.NewProc("GetWindowTextW")
	pInvalidateRect                = user32.NewProc("InvalidateRect")
	pSetTimer                      = user32.NewProc("SetTimer")
	pKillTimer                     = user32.NewProc("KillTimer")
	pMessageBoxW                   = user32.NewProc("MessageBoxW")
	pLoadCursorW                   = user32.NewProc("LoadCursorW")
	pLoadIconW                     = user32.NewProc("LoadIconW")
	pGetSystemMetrics              = user32.NewProc("GetSystemMetrics")
	pGetDC                         = user32.NewProc("GetDC")
	pReleaseDC                     = user32.NewProc("ReleaseDC")
	pEnumDisplayMonitors           = user32.NewProc("EnumDisplayMonitors")
	pGetMonitorInfoW               = user32.NewProc("GetMonitorInfoW")
	pGetCursorInfo                 = user32.NewProc("GetCursorInfo")
	pSendInput                     = user32.NewProc("SendInput")
	pSetProcessDpiAwarenessContext = user32.NewProc("SetProcessDpiAwarenessContext")
	pGetDpiForSystem               = user32.NewProc("GetDpiForSystem")
	pMapVirtualKeyW                = user32.NewProc("MapVirtualKeyW")
	pGetStockObjectU               = gdi32.NewProc("GetStockObject")

	pCreateCompatibleDC = gdi32.NewProc("CreateCompatibleDC")
	pCreateDIBSection   = gdi32.NewProc("CreateDIBSection")
	pSelectObject       = gdi32.NewProc("SelectObject")
	pBitBlt             = gdi32.NewProc("BitBlt")
	pDeleteObject       = gdi32.NewProc("DeleteObject")
	pDeleteDC           = gdi32.NewProc("DeleteDC")
	pCreateSolidBrush   = gdi32.NewProc("CreateSolidBrush")
	pCreateFontW        = gdi32.NewProc("CreateFontW")
	pSetBkMode          = gdi32.NewProc("SetBkMode")
	pSetBkColor         = gdi32.NewProc("SetBkColor")
	pSetTextColor       = gdi32.NewProc("SetTextColor")

	pGetModuleHandleW = kernel32.NewProc("GetModuleHandleW")
)

const (
	WS_OVERLAPPED = 0x00000000
	WS_POPUP      = 0x80000000
	WS_CHILD      = 0x40000000
	WS_VISIBLE    = 0x10000000
	WS_CAPTION    = 0x00C00000
	WS_SYSMENU    = 0x00080000
	WS_BORDER     = 0x00800000
	WS_TABSTOP    = 0x00010000
	WS_VSCROLL    = 0x00200000
	WS_GROUP      = 0x00020000

	WS_EX_TOPMOST       = 0x00000008
	WS_EX_TOOLWINDOW    = 0x00000080
	WS_EX_DLGMODALFRAME = 0x00000001
	WS_EX_NOACTIVATE    = 0x08000000
	WS_EX_CLIENTEDGE    = 0x00000200

	WM_DESTROY        = 0x0002
	WM_SIZE           = 0x0005
	WM_SETFOCUS       = 0x0007
	WM_PAINT          = 0x000F
	WM_CLOSE          = 0x0010
	WM_ERASEBKGND     = 0x0014
	WM_SETFONT        = 0x0030
	WM_NCHITTEST      = 0x0084
	WM_TIMER          = 0x0113
	WM_COMMAND        = 0x0111
	WM_CTLCOLORSTATIC = 0x0138
	WM_CTLCOLORBTN    = 0x0135
	WM_USER           = 0x0400
	WM_APP            = 0x8000
	DM_GETDEFID       = WM_USER + 0
	DM_SETDEFID       = WM_USER + 1
	DC_HASDEFID       = 0x534B

	HTCLIENT  = 1
	HTCAPTION = 2

	SW_SHOW         = 5
	SW_SHOWNA       = 8
	HWND_MESSAGE    = ^uintptr(2) // (HWND)-3
	HWND_TOPMOST    = ^uintptr(0) // (HWND)-1
	SWP_NOSIZE      = 0x0001
	SWP_NOMOVE      = 0x0002
	SWP_NOACTIVATE  = 0x0010
	SWP_SHOWWINDOW  = 0x0040
	COLOR_WINDOW    = 5
	IDC_ARROW       = 32512
	IDI_APPLICATION = 32512
	WHITE_BRUSH     = 0
	TRANSPARENT     = 1
	OPAQUE          = 2

	MB_OK           = 0x0
	MB_ICONERROR    = 0x10
	MB_ICONWARNING  = 0x30
	MB_ICONINFO     = 0x40
	MB_TOPMOST      = 0x40000
	MB_SETFOREGROUND = 0x10000

	BS_PUSHBUTTON    = 0x0
	BS_DEFPUSHBUTTON = 0x1
	SS_LEFT          = 0x0
	SS_NOPREFIX      = 0x80
	CBS_DROPDOWNLIST = 0x3
	CB_ADDSTRING     = 0x143
	CB_SETCURSEL     = 0x14E
	CB_GETCURSEL     = 0x147
	ES_AUTOHSCROLL   = 0x80
	ES_UPPERCASE     = 0x8
	EM_SETLIMITTEXT  = 0xC5
	BM_CLICK         = 0xF5

	DT_LEFT          = 0x0
	DT_VCENTER       = 0x4
	DT_SINGLELINE    = 0x20
	DT_WORDBREAK     = 0x10
	DT_NOPREFIX      = 0x800
	DT_END_ELLIPSIS  = 0x8000

	FW_NORMAL        = 400
	FW_SEMIBOLD      = 600
	FW_BOLD          = 700
	DEFAULT_CHARSET  = 1
	CLEARTYPE_QUALITY = 5

	SM_CXSCREEN        = 0
	SM_CYSCREEN        = 1
	SM_XVIRTUALSCREEN  = 76
	SM_YVIRTUALSCREEN  = 77
	SM_CXVIRTUALSCREEN = 78
	SM_CYVIRTUALSCREEN = 79

	SRCCOPY     = 0x00CC0020
	CAPTUREBLT  = 0x40000000
	BI_RGB      = 0
	DIB_RGB_COLORS = 0

	MONITORINFOF_PRIMARY = 1
	CURSOR_SHOWING       = 1

	INPUT_MOUSE    = 0
	INPUT_KEYBOARD = 1

	MOUSEEVENTF_MOVE        = 0x0001
	MOUSEEVENTF_LEFTDOWN    = 0x0002
	MOUSEEVENTF_LEFTUP      = 0x0004
	MOUSEEVENTF_RIGHTDOWN   = 0x0008
	MOUSEEVENTF_RIGHTUP     = 0x0010
	MOUSEEVENTF_MIDDLEDOWN  = 0x0020
	MOUSEEVENTF_MIDDLEUP    = 0x0040
	MOUSEEVENTF_XDOWN       = 0x0080
	MOUSEEVENTF_XUP         = 0x0100
	MOUSEEVENTF_WHEEL       = 0x0800
	MOUSEEVENTF_HWHEEL      = 0x1000
	MOUSEEVENTF_VIRTUALDESK = 0x4000
	MOUSEEVENTF_ABSOLUTE    = 0x8000
	XBUTTON1                = 1
	XBUTTON2                = 2
	WHEEL_DELTA             = 120

	KEYEVENTF_EXTENDEDKEY = 0x0001
	KEYEVENTF_KEYUP       = 0x0002
	KEYEVENTF_UNICODE     = 0x0004
	MAPVK_VK_TO_VSC       = 0

	DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2 = ^uintptr(3) // -4
)

type POINT struct{ X, Y int32 }
type RECT struct{ Left, Top, Right, Bottom int32 }

type MSG struct {
	HWnd     uintptr
	Message  uint32
	WParam   uintptr
	LParam   uintptr
	Time     uint32
	Pt       POINT
	LPrivate uint32
}

type WNDCLASSEXW struct {
	Size       uint32
	Style      uint32
	WndProc    uintptr
	ClsExtra   int32
	WndExtra   int32
	Instance   uintptr
	Icon       uintptr
	Cursor     uintptr
	Background uintptr
	MenuName   *uint16
	ClassName  *uint16
	IconSm     uintptr
}

type PAINTSTRUCT struct {
	HDC       uintptr
	Erase     int32
	RcPaint   RECT
	Restore   int32
	IncUpdate int32
	Reserved  [32]byte
}

type MONITORINFOEXW struct {
	Size    uint32
	Monitor RECT
	Work    RECT
	Flags   uint32
	Device  [32]uint16
}

type BITMAPINFOHEADER struct {
	Size          uint32
	Width         int32
	Height        int32
	Planes        uint16
	BitCount      uint16
	Compression   uint32
	SizeImage     uint32
	XPelsPerMeter int32
	YPelsPerMeter int32
	ClrUsed       uint32
	ClrImportant  uint32
}

type BITMAPINFO struct {
	Header BITMAPINFOHEADER
	Colors [1]uint32
}

type CURSORINFO struct {
	Size   uint32
	Flags  uint32
	Cursor uintptr
	Pt     POINT
}

type MOUSEINPUT struct {
	Dx        int32
	Dy        int32
	MouseData uint32
	Flags     uint32
	Time      uint32
	ExtraInfo uintptr
}

type KEYBDINPUT struct {
	Vk        uint16
	Scan      uint16
	Flags     uint32
	Time      uint32
	ExtraInfo uintptr
}

// INPUT is 40 bytes on x64: DWORD type, 4 bytes padding, 32-byte union.
type INPUT struct {
	Type uint32
	_    uint32
	U    [4]uint64
}

func (in *INPUT) mouse() *MOUSEINPUT { return (*MOUSEINPUT)(unsafe.Pointer(&in.U[0])) }
func (in *INPUT) kbd() *KEYBDINPUT   { return (*KEYBDINPUT)(unsafe.Pointer(&in.U[0])) }

func wstr(s string) *uint16 {
	p, err := syscall.UTF16PtrFromString(s)
	if err != nil {
		p, _ = syscall.UTF16PtrFromString("?")
	}
	return p
}

func lo16(v uintptr) int { return int(v & 0xffff) }
func hi16(v uintptr) int { return int((v >> 16) & 0xffff) }

func rgb(r, g, b byte) uintptr { return uintptr(r) | uintptr(g)<<8 | uintptr(b)<<16 }

// ---- thin wrappers ----

func GetModuleHandle() uintptr {
	h, _, _ := pGetModuleHandleW.Call(0)
	return h
}

func RegisterClassEx(wc *WNDCLASSEXW) uintptr {
	r, _, _ := pRegisterClassExW.Call(uintptr(unsafe.Pointer(wc)))
	return r
}

func CreateWindowEx(exStyle uint32, class, title string, style uint32, x, y, w, h int, parent, menu uintptr) uintptr {
	r, _, _ := pCreateWindowExW.Call(uintptr(exStyle), uintptr(unsafe.Pointer(wstr(class))), uintptr(unsafe.Pointer(wstr(title))),
		uintptr(style), uintptr(x), uintptr(y), uintptr(w), uintptr(h), parent, menu, GetModuleHandle(), 0)
	return r
}

func DefWindowProc(hwnd uintptr, msg uint32, wp, lp uintptr) uintptr {
	r, _, _ := pDefWindowProcW.Call(hwnd, uintptr(msg), wp, lp)
	return r
}

func GetMessage(m *MSG) int32 {
	r, _, _ := pGetMessageW.Call(uintptr(unsafe.Pointer(m)), 0, 0, 0)
	return int32(r)
}

func TranslateMessage(m *MSG) { pTranslateMessage.Call(uintptr(unsafe.Pointer(m))) }
func DispatchMessage(m *MSG) { pDispatchMessageW.Call(uintptr(unsafe.Pointer(m))) }

func IsDialogMessage(hwnd uintptr, m *MSG) bool {
	r, _, _ := pIsDialogMessageW.Call(hwnd, uintptr(unsafe.Pointer(m)))
	return r != 0
}

func PostQuitMessage(code int) { pPostQuitMessage.Call(uintptr(code)) }

func PostMessage(hwnd uintptr, msg uint32, wp, lp uintptr) {
	pPostMessageW.Call(hwnd, uintptr(msg), wp, lp)
}

func SendMessage(hwnd uintptr, msg uint32, wp, lp uintptr) uintptr {
	r, _, _ := pSendMessageW.Call(hwnd, uintptr(msg), wp, lp)
	return r
}

// SendMessageStr passes a string as LPARAM (e.g. CB_ADDSTRING).
func SendMessageStr(hwnd uintptr, msg uint32, wp uintptr, s string) uintptr {
	r, _, _ := pSendMessageW.Call(hwnd, uintptr(msg), wp, uintptr(unsafe.Pointer(wstr(s))))
	return r
}

func ShowWindow(hwnd uintptr, cmd int) { pShowWindow.Call(hwnd, uintptr(cmd)) }
func DestroyWindow(hwnd uintptr)       { pDestroyWindow.Call(hwnd) }

func SetWindowPos(hwnd, after uintptr, x, y, w, h int, flags uint32) {
	pSetWindowPos.Call(hwnd, after, uintptr(x), uintptr(y), uintptr(w), uintptr(h), uintptr(flags))
}

func SetForegroundWindow(hwnd uintptr) { pSetForegroundWindow.Call(hwnd) }
func SetFocus(hwnd uintptr)            { pSetFocus.Call(hwnd) }

func GetClientRect(hwnd uintptr) RECT {
	var rc RECT
	pGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&rc)))
	return rc
}

func AdjustWindowRectEx(rc *RECT, style uint32, exStyle uint32) {
	pAdjustWindowRectEx.Call(uintptr(unsafe.Pointer(rc)), uintptr(style), 0, uintptr(exStyle))
}

func BeginPaint(hwnd uintptr, ps *PAINTSTRUCT) uintptr {
	r, _, _ := pBeginPaint.Call(hwnd, uintptr(unsafe.Pointer(ps)))
	return r
}

func EndPaint(hwnd uintptr, ps *PAINTSTRUCT) { pEndPaint.Call(hwnd, uintptr(unsafe.Pointer(ps))) }

func FillRect(hdc uintptr, rc *RECT, brush uintptr) {
	pFillRect.Call(hdc, uintptr(unsafe.Pointer(rc)), brush)
}

func DrawText(hdc uintptr, s string, rc *RECT, format uint32) {
	u, _ := syscall.UTF16FromString(s)
	pDrawTextW.Call(hdc, uintptr(unsafe.Pointer(&u[0])), uintptr(len(u)-1), uintptr(unsafe.Pointer(rc)), uintptr(format))
}

func GetWindowText(hwnd uintptr) string {
	buf := make([]uint16, 256)
	n, _, _ := pGetWindowTextW.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	return syscall.UTF16ToString(buf[:n])
}

func InvalidateRect(hwnd uintptr) { pInvalidateRect.Call(hwnd, 0, 1) }

func SetTimer(hwnd uintptr, id uintptr, ms uint32) { pSetTimer.Call(hwnd, id, uintptr(ms), 0) }
func KillTimer(hwnd uintptr, id uintptr)           { pKillTimer.Call(hwnd, id) }

func MessageBox(hwnd uintptr, text, title string, flags uint32) int {
	r, _, _ := pMessageBoxW.Call(hwnd, uintptr(unsafe.Pointer(wstr(text))), uintptr(unsafe.Pointer(wstr(title))), uintptr(flags))
	return int(r)
}

func LoadCursor(id uintptr) uintptr {
	r, _, _ := pLoadCursorW.Call(0, id)
	return r
}

func LoadIcon(inst uintptr, id uintptr) uintptr {
	r, _, _ := pLoadIconW.Call(inst, id)
	return r
}

func GetSystemMetrics(i int) int32 {
	r, _, _ := pGetSystemMetrics.Call(uintptr(i))
	return int32(r)
}

func GetDC(hwnd uintptr) uintptr {
	r, _, _ := pGetDC.Call(hwnd)
	return r
}

func ReleaseDC(hwnd, hdc uintptr) { pReleaseDC.Call(hwnd, hdc) }

func GetDpiForSystem() int {
	if pGetDpiForSystem.Find() != nil {
		return 96
	}
	r, _, _ := pGetDpiForSystem.Call()
	if r == 0 {
		return 96
	}
	return int(r)
}

func setDPIAware() {
	if pSetProcessDpiAwarenessContext.Find() == nil {
		pSetProcessDpiAwarenessContext.Call(DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2)
	}
}

func MapVirtualKey(code uint32, mapType uint32) uint32 {
	r, _, _ := pMapVirtualKeyW.Call(uintptr(code), uintptr(mapType))
	return uint32(r)
}

func GetStockObject(i int) uintptr {
	r, _, _ := pGetStockObjectU.Call(uintptr(i))
	return r
}

func CreateCompatibleDC(hdc uintptr) uintptr {
	r, _, _ := pCreateCompatibleDC.Call(hdc)
	return r
}

func CreateDIBSection(hdc uintptr, bmi *BITMAPINFO, bits *unsafe.Pointer) uintptr {
	r, _, _ := pCreateDIBSection.Call(hdc, uintptr(unsafe.Pointer(bmi)), DIB_RGB_COLORS, uintptr(unsafe.Pointer(bits)), 0, 0)
	return r
}

func SelectObject(hdc, obj uintptr) uintptr {
	r, _, _ := pSelectObject.Call(hdc, obj)
	return r
}

func BitBlt(dst uintptr, x, y, w, h int32, src uintptr, sx, sy int32, rop uint32) bool {
	r, _, _ := pBitBlt.Call(dst, uintptr(x), uintptr(y), uintptr(w), uintptr(h), src, uintptr(sx), uintptr(sy), uintptr(rop))
	return r != 0
}

func DeleteObject(obj uintptr) { pDeleteObject.Call(obj) }
func DeleteDC(hdc uintptr)     { pDeleteDC.Call(hdc) }

func CreateSolidBrush(color uintptr) uintptr {
	r, _, _ := pCreateSolidBrush.Call(color)
	return r
}

func CreateFont(height int, weight int, face string) uintptr {
	r, _, _ := pCreateFontW.Call(uintptr(height), 0, 0, 0, uintptr(weight), 0, 0, 0, DEFAULT_CHARSET, 0, 0, CLEARTYPE_QUALITY, 0, uintptr(unsafe.Pointer(wstr(face))))
	return r
}

func SetBkMode(hdc uintptr, mode int)       { pSetBkMode.Call(hdc, uintptr(mode)) }
func SetBkColor(hdc uintptr, c uintptr)     { pSetBkColor.Call(hdc, c) }
func SetTextColor(hdc uintptr, c uintptr)   { pSetTextColor.Call(hdc, c) }

func GetCursorInfo(ci *CURSORINFO) bool {
	ci.Size = uint32(unsafe.Sizeof(*ci))
	r, _, _ := pGetCursorInfo.Call(uintptr(unsafe.Pointer(ci)))
	return r != 0
}

func SendInput(ins []INPUT) {
	if len(ins) == 0 {
		return
	}
	pSendInput.Call(uintptr(len(ins)), uintptr(unsafe.Pointer(&ins[0])), unsafe.Sizeof(ins[0]))
}
