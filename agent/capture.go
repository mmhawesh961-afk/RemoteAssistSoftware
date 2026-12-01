//go:build windows

package main

import (
	"bytes"
	"errors"
	"image"
	"image/jpeg"
	"sync"
	"syscall"
	"unsafe"

	"remoteassist/proto"
)

const tileSize = 64
const maxRunTiles = 16 // merge up to 16 horizontally adjacent tiles into one JPEG

// capturer grabs one monitor with GDI into a reused DIB, finds the 64x64
// tiles that changed since the previous frame and JPEG-encodes only those.
type capturer struct {
	monitors []proto.Monitor
	cur      int
	mon      proto.Monitor

	scale   int // 1 or 2 (half resolution)
	quality int

	hdcScreen uintptr
	hdcMem    uintptr
	hbmp      uintptr
	oldBmp    uintptr
	dib       []byte // BGRA, full monitor resolution
	src       []byte // what we diff/encode: dib (scale 1) or a downscaled copy
	prev      []byte
	w, h      int

	frameID uint32
	rgba    []byte
	jbuf    bytes.Buffer
	scratch []byte
	out     []byte
	tiles   []proto.Tile
	lastCur POINT
}

// EnumDisplayMonitors calls back synchronously; the list is collected in a
// package variable guarded by enumMu instead of smuggling a Go pointer
// through LPARAM.
var (
	enumMu   sync.Mutex
	enumList []proto.Monitor
)

var cbEnumMonitors = syscall.NewCallback(func(hMon, hdc uintptr, rc *RECT, lp uintptr) uintptr {
	var mi MONITORINFOEXW
	mi.Size = uint32(unsafe.Sizeof(mi))
	pGetMonitorInfoW.Call(hMon, uintptr(unsafe.Pointer(&mi)))
	m := proto.Monitor{
		Index:   len(enumList),
		X:       mi.Monitor.Left,
		Y:       mi.Monitor.Top,
		W:       mi.Monitor.Right - mi.Monitor.Left,
		H:       mi.Monitor.Bottom - mi.Monitor.Top,
		Primary: mi.Flags&MONITORINFOF_PRIMARY != 0,
		Name:    syscall.UTF16ToString(mi.Device[:]),
	}
	enumList = append(enumList, m)
	return 1
})

func enumMonitors() []proto.Monitor {
	enumMu.Lock()
	defer enumMu.Unlock()
	enumList = nil
	pEnumDisplayMonitors.Call(0, 0, cbEnumMonitors, 0)
	list := enumList
	enumList = nil
	// primary first
	for i, m := range list {
		if m.Primary && i != 0 {
			list[0], list[i] = list[i], list[0]
			break
		}
	}
	for i := range list {
		list[i].Index = i
	}
	return list
}

func newCapturer() *capturer {
	return &capturer{scale: 1, quality: 55}
}

func (c *capturer) refreshMonitors() {
	c.monitors = enumMonitors()
}

func (c *capturer) selectMonitor(i int) error {
	if len(c.monitors) == 0 {
		c.refreshMonitors()
	}
	if len(c.monitors) == 0 {
		return errors.New("no monitors")
	}
	if i < 0 || i >= len(c.monitors) {
		i = 0
	}
	c.free()
	c.cur = i
	c.mon = c.monitors[i]
	W, H := int(c.mon.W), int(c.mon.H)
	if W <= 0 || H <= 0 {
		return errors.New("empty monitor")
	}
	c.hdcScreen = GetDC(0)
	c.hdcMem = CreateCompatibleDC(c.hdcScreen)
	bmi := BITMAPINFO{Header: BITMAPINFOHEADER{Width: int32(W), Height: -int32(H), Planes: 1, BitCount: 32, Compression: BI_RGB}}
	bmi.Header.Size = uint32(unsafe.Sizeof(bmi.Header))
	var bits unsafe.Pointer
	c.hbmp = CreateDIBSection(c.hdcScreen, &bmi, &bits)
	if c.hbmp == 0 || bits == nil {
		c.free()
		return errors.New("CreateDIBSection failed")
	}
	c.oldBmp = SelectObject(c.hdcMem, c.hbmp)
	c.dib = unsafe.Slice((*byte)(bits), W*H*4)
	if c.scale == 2 {
		c.w, c.h = W/2, H/2
		c.src = make([]byte, c.w*c.h*4)
	} else {
		c.w, c.h = W, H
		c.src = c.dib
	}
	c.prev = make([]byte, c.w*c.h*4)
	c.rgba = make([]byte, maxRunTiles*tileSize*tileSize*4)
	c.lastCur = POINT{-1, -1}
	return nil
}

func (c *capturer) free() {
	if c.hdcMem != 0 {
		if c.oldBmp != 0 {
			SelectObject(c.hdcMem, c.oldBmp)
		}
		DeleteDC(c.hdcMem)
		c.hdcMem = 0
	}
	if c.hbmp != 0 {
		DeleteObject(c.hbmp)
		c.hbmp = 0
	}
	if c.hdcScreen != 0 {
		ReleaseDC(0, c.hdcScreen)
		c.hdcScreen = 0
	}
	c.dib, c.src, c.prev = nil, nil, nil
}

// setQuality maps the viewer's level to a scale and JPEG quality. Returns true
// when the monitor buffers were rebuilt (a keyframe is then needed).
func (c *capturer) setQuality(level string) bool {
	scale, q := 1, 55
	switch level {
	case "low":
		scale, q = 2, 40
	case "high":
		scale, q = 1, 80
	}
	c.quality = q
	if scale != c.scale {
		c.scale = scale
		_ = c.selectMonitor(c.cur)
		return true
	}
	return false
}

func (c *capturer) monitorsMsg() proto.Monitors {
	return proto.Monitors{Type: "monitors", List: c.monitors, Current: c.cur}
}

// grab captures the monitor and returns an encoded frame, or nil when nothing
// changed (including the cursor position).
func (c *capturer) grab(keyframe bool) ([]byte, error) {
	if c.dib == nil {
		return nil, errors.New("no monitor selected")
	}
	W, H := int(c.mon.W), int(c.mon.H)
	if !BitBlt(c.hdcMem, 0, 0, int32(W), int32(H), c.hdcScreen, c.mon.X, c.mon.Y, SRCCOPY|CAPTUREBLT) {
		return nil, errors.New("BitBlt failed (locked screen or secure desktop?)")
	}
	if c.scale == 2 {
		downscale2(c.src, c.dib, W, H)
	}
	w, h := c.w, c.h
	stride := w * 4
	c.tiles = c.tiles[:0]
	c.scratch = c.scratch[:0]

	tilesX := (w + tileSize - 1) / tileSize
	tilesY := (h + tileSize - 1) / tileSize
	for ty := 0; ty < tilesY; ty++ {
		y0 := ty * tileSize
		th := min(tileSize, h-y0)
		runStart := -1
		flush := func(end int) {
			if runStart < 0 {
				return
			}
			x0 := runStart * tileSize
			rw := min(end*tileSize, w) - x0
			c.encodeRect(x0, y0, rw, th, stride)
			runStart = -1
		}
		for tx := 0; tx < tilesX; tx++ {
			x0 := tx * tileSize
			tw := min(tileSize, w-x0)
			changed := keyframe || !c.tileEqual(x0, y0, tw, th, stride)
			if changed {
				// remember it for next time
				for r := 0; r < th; r++ {
					off := (y0+r)*stride + x0*4
					copy(c.prev[off:off+tw*4], c.src[off:off+tw*4])
				}
				if runStart < 0 {
					runStart = tx
				} else if tx-runStart >= maxRunTiles {
					flush(tx)
					runStart = tx
				}
			} else {
				flush(tx)
			}
		}
		flush(tilesX)
	}

	// cursor, relative to this monitor and scaled
	cx, cy := int32(-1), int32(-1)
	var ci CURSORINFO
	if GetCursorInfo(&ci) && ci.Flags&CURSOR_SHOWING != 0 {
		px, py := ci.Pt.X-c.mon.X, ci.Pt.Y-c.mon.Y
		if px >= 0 && py >= 0 && px < c.mon.W && py < c.mon.H {
			cx, cy = px/int32(c.scale), py/int32(c.scale)
		}
	}
	curMoved := cx != c.lastCur.X || cy != c.lastCur.Y
	c.lastCur = POINT{cx, cy}
	if len(c.tiles) == 0 && !curMoved && !keyframe {
		return nil, nil
	}
	c.frameID++
	hdr := proto.FrameHeader{Monitor: uint8(c.cur), FrameID: c.frameID, Width: uint16(w), Height: uint16(h), CursorX: cx, CursorY: cy, Keyframe: keyframe}
	c.out = proto.EncodeFrame(c.out[:0], hdr, c.tiles)
	return c.out, nil
}

func (c *capturer) tileEqual(x0, y0, tw, th, stride int) bool {
	for r := 0; r < th; r++ {
		off := (y0+r)*stride + x0*4
		if !bytes.Equal(c.src[off:off+tw*4], c.prev[off:off+tw*4]) {
			return false
		}
	}
	return true
}

// encodeRect JPEG-encodes a rectangle of src and appends it to c.tiles.
func (c *capturer) encodeRect(x0, y0, rw, rh, stride int) {
	pix := c.rgba[:rw*rh*4]
	for r := 0; r < rh; r++ {
		so := (y0+r)*stride + x0*4
		do := r * rw * 4
		s := c.src[so : so+rw*4]
		d := pix[do : do+rw*4]
		for i := 0; i+3 < len(s); i += 4 {
			d[i] = s[i+2]
			d[i+1] = s[i+1]
			d[i+2] = s[i]
			d[i+3] = 255
		}
	}
	img := &image.RGBA{Pix: pix, Stride: rw * 4, Rect: image.Rect(0, 0, rw, rh)}
	c.jbuf.Reset()
	if err := jpeg.Encode(&c.jbuf, img, &jpeg.Options{Quality: c.quality}); err != nil {
		return
	}
	start := len(c.scratch)
	c.scratch = append(c.scratch, c.jbuf.Bytes()...)
	c.tiles = append(c.tiles, proto.Tile{X: uint16(x0), Y: uint16(y0), W: uint16(rw), H: uint16(rh), JPEG: c.scratch[start:len(c.scratch):len(c.scratch)]})
}

// downscale2 box-filters a BGRA image to half size.
func downscale2(dst, src []byte, w, h int) {
	w2, h2 := w/2, h/2
	for y := 0; y < h2; y++ {
		r0 := src[(2*y)*w*4 : (2*y+1)*w*4]
		r1 := src[(2*y+1)*w*4 : (2*y+2)*w*4]
		d := dst[y*w2*4 : (y+1)*w2*4]
		for x := 0; x < w2; x++ {
			i := x * 8
			o := x * 4
			d[o] = byte((uint16(r0[i]) + uint16(r0[i+4]) + uint16(r1[i]) + uint16(r1[i+4])) >> 2)
			d[o+1] = byte((uint16(r0[i+1]) + uint16(r0[i+5]) + uint16(r1[i+1]) + uint16(r1[i+5])) >> 2)
			d[o+2] = byte((uint16(r0[i+2]) + uint16(r0[i+6]) + uint16(r1[i+2]) + uint16(r1[i+6])) >> 2)
			d[o+3] = 255
		}
	}
}
