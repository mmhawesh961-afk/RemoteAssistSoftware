// Package proto defines the messages exchanged between the agent, the relay
// server and the technician console. Text frames carry JSON with a "type"
// field; binary frames carry screen tiles encoded with EncodeFrame.
package proto

import (
	"encoding/binary"
	"errors"
)

// Protocol version sent by the agent in its hello message.
const Version = 1

// ---- JSON messages: agent -> server ----

// Hello is the first message the agent sends after connecting to /ws/agent.
// Exactly one of Token or Code is set.
type Hello struct {
	Type     string `json:"type"` // "hello"
	Token    string `json:"token,omitempty"`
	Code     string `json:"code,omitempty"`
	Hostname string `json:"hostname"`
	User     string `json:"user"`
	OS       string `json:"os"`
	Version  string `json:"version"`
	Proto    int    `json:"proto"`
}

// Consent is the client's answer to the consent dialog.
type Consent struct {
	Type    string `json:"type"` // "consent"
	Granted bool   `json:"granted"`
	Minutes int    `json:"minutes"`
}

// ---- JSON messages: server -> agent ----

// SessionInfo tells the agent who is asking, so the consent dialog can show it.
type SessionInfo struct {
	Type           string `json:"type"` // "session_info"
	Technician     string `json:"technician"`
	Company        string `json:"company"`
	Product        string `json:"product"`
	ClientName     string `json:"client_name"`
	MaxMinutes     int    `json:"max_minutes"`
	DefaultMinutes int    `json:"default_minutes"`
	Options        []int  `json:"options"`
	Color          string `json:"color"` // brand colour for the session banner, #rrggbb
}

// SessionStart confirms the session and carries the server-side deadline.
type SessionStart struct {
	Type       string `json:"type"` // "session_start"
	EndsAt     int64  `json:"ends_at"` // unix seconds
	Technician string `json:"technician"`
	Company    string `json:"company"`
}

// Generic control message. The relay only forwards messages whose Type is on
// its allow-list; everything else is dropped.
type Control struct {
	Type string `json:"type"`
	// mouse / wheel: position normalised to the current monitor, 0..1
	X float64 `json:"x,omitempty"`
	Y float64 `json:"y,omitempty"`
	// mouse: "move" | "down" | "up"; key: "down" | "up"
	Action string `json:"action,omitempty"`
	Button int    `json:"button,omitempty"` // 0 left, 1 middle, 2 right, 3 back, 4 forward
	// wheel: notches, positive = down / right
	DX int `json:"dx,omitempty"`
	DY int `json:"dy,omitempty"`
	// key
	Code string `json:"code,omitempty"` // KeyboardEvent.code
	Key  string `json:"key,omitempty"`  // KeyboardEvent.key
	// monitor
	Index int `json:"index,omitempty"`
	// quality: "low" | "medium" | "high"
	Level string `json:"level,omitempty"`
	// ack
	Frame uint32 `json:"frame,omitempty"`
	// viewer (server -> agent): whether a technician is watching
	Connected bool `json:"connected,omitempty"`
	// bye / error / ended
	Reason  string `json:"reason,omitempty"`
	Message string `json:"message,omitempty"`
}

// Monitor describes one display, in virtual-desktop pixel coordinates.
type Monitor struct {
	Index   int    `json:"index"`
	X       int32  `json:"x"`
	Y       int32  `json:"y"`
	W       int32  `json:"w"`
	H       int32  `json:"h"`
	Primary bool   `json:"primary"`
	Name    string `json:"name"`
}

// Monitors is sent by the agent when a viewer connects and whenever the
// display layout changes.
type Monitors struct {
	Type    string    `json:"type"` // "monitors"
	List    []Monitor `json:"list"`
	Current int       `json:"current"`
}

// ---- Binary frames: agent -> technician ----

const (
	FrameMagic    = 0xF1
	frameHeader   = 21
	tileHeader    = 12
	MaxTilesFrame = 4096
)

// Tile is one JPEG-encoded rectangle of the monitor.
type Tile struct {
	X, Y, W, H uint16
	JPEG       []byte
}

// FrameHeader describes a frame; cursor coordinates are relative to the
// monitor, or -1 when the cursor is hidden or on another monitor.
type FrameHeader struct {
	Monitor  uint8
	FrameID  uint32
	Width    uint16
	Height   uint16
	CursorX  int32
	CursorY  int32
	Keyframe bool
}

// EncodeFrame appends a frame to buf and returns it.
func EncodeFrame(buf []byte, h FrameHeader, tiles []Tile) []byte {
	var hdr [frameHeader]byte
	hdr[0] = FrameMagic
	hdr[1] = h.Monitor
	binary.LittleEndian.PutUint32(hdr[2:], h.FrameID)
	binary.LittleEndian.PutUint16(hdr[6:], h.Width)
	binary.LittleEndian.PutUint16(hdr[8:], h.Height)
	binary.LittleEndian.PutUint32(hdr[10:], uint32(h.CursorX))
	binary.LittleEndian.PutUint32(hdr[14:], uint32(h.CursorY))
	if h.Keyframe {
		hdr[18] = 1
	}
	binary.LittleEndian.PutUint16(hdr[19:], uint16(len(tiles)))
	buf = append(buf, hdr[:]...)
	var th [tileHeader]byte
	for _, t := range tiles {
		binary.LittleEndian.PutUint16(th[0:], t.X)
		binary.LittleEndian.PutUint16(th[2:], t.Y)
		binary.LittleEndian.PutUint16(th[4:], t.W)
		binary.LittleEndian.PutUint16(th[6:], t.H)
		binary.LittleEndian.PutUint32(th[8:], uint32(len(t.JPEG)))
		buf = append(buf, th[:]...)
		buf = append(buf, t.JPEG...)
	}
	return buf
}

// DecodeFrame parses a frame produced by EncodeFrame. Tile JPEG slices alias b.
func DecodeFrame(b []byte) (FrameHeader, []Tile, error) {
	var h FrameHeader
	if len(b) < frameHeader || b[0] != FrameMagic {
		return h, nil, errors.New("bad frame header")
	}
	h.Monitor = b[1]
	h.FrameID = binary.LittleEndian.Uint32(b[2:])
	h.Width = binary.LittleEndian.Uint16(b[6:])
	h.Height = binary.LittleEndian.Uint16(b[8:])
	h.CursorX = int32(binary.LittleEndian.Uint32(b[10:]))
	h.CursorY = int32(binary.LittleEndian.Uint32(b[14:]))
	h.Keyframe = b[18] == 1
	n := int(binary.LittleEndian.Uint16(b[19:]))
	if n > MaxTilesFrame {
		return h, nil, errors.New("too many tiles")
	}
	tiles := make([]Tile, 0, n)
	off := frameHeader
	for i := 0; i < n; i++ {
		if len(b)-off < tileHeader {
			return h, nil, errors.New("truncated tile header")
		}
		t := Tile{
			X: binary.LittleEndian.Uint16(b[off:]),
			Y: binary.LittleEndian.Uint16(b[off+2:]),
			W: binary.LittleEndian.Uint16(b[off+4:]),
			H: binary.LittleEndian.Uint16(b[off+6:]),
		}
		l := int(binary.LittleEndian.Uint32(b[off+8:]))
		off += tileHeader
		if l < 0 || len(b)-off < l {
			return h, nil, errors.New("truncated tile data")
		}
		t.JPEG = b[off : off+l]
		off += l
		tiles = append(tiles, t)
	}
	return h, tiles, nil
}
