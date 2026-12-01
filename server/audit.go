package main

import (
	"encoding/json"
	"log"
	"os"
	"sort"
	"strings"
	"sync"
	"time"
)

// F is a set of extra fields for an audit record.
type F = map[string]any

// Audit writes one JSON object per line to the audit log and mirrors a short
// summary to the journal. The file is append-only from the server's point of
// view; rotate it with logrotate (copytruncate) if it grows large.
type Audit struct {
	mu sync.Mutex
	f  *os.File
}

func openAudit(path string) (*Audit, error) {
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, err
	}
	return &Audit{f: f}, nil
}

func (a *Audit) Log(event string, fields F) {
	rec := make(map[string]any, len(fields)+2)
	rec["ts"] = time.Now().UTC().Format(time.RFC3339Nano)
	rec["event"] = event
	for k, v := range fields {
		if v == nil || v == "" {
			continue
		}
		rec[k] = v
	}
	b, err := json.Marshal(rec)
	if err != nil {
		log.Printf("audit: marshal %s: %v", event, err)
		return
	}
	a.mu.Lock()
	_, werr := a.f.Write(append(b, '\n'))
	a.mu.Unlock()
	if werr != nil {
		log.Printf("audit: write: %v", werr)
	}
	keys := make([]string, 0, len(fields))
	for k := range fields {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var sb strings.Builder
	for _, k := range keys {
		if fields[k] == nil || fields[k] == "" {
			continue
		}
		sb.WriteString(" ")
		sb.WriteString(k)
		sb.WriteString("=")
		switch v := fields[k].(type) {
		case string:
			if strings.ContainsAny(v, " \t\"") {
				sb.WriteString(strconvQuote(v))
			} else {
				sb.WriteString(v)
			}
		default:
			bb, _ := json.Marshal(v)
			sb.Write(bb)
		}
	}
	log.Printf("audit %s%s", event, sb.String())
}

func strconvQuote(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

func (a *Audit) Close() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.f.Close()
}
