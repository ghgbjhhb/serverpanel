package agent

import (
	"encoding/json"
	"io"
	"regexp"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/example/server-panel/internal/proto"
	"github.com/gorilla/websocket"
)

type terminalProcess interface {
	io.ReadWriteCloser
	Resize(cols, rows int) error
}

type termSess struct {
	terminal terminalProcess
	lastIO   time.Time
}

const maxTermSessions = 8
const termIdleTimeout = 15 * time.Minute

var termSessionAllow = regexp.MustCompile(`^[A-Za-z0-9_.:-]{1,128}$`)
var (
	sessMu   sync.Mutex
	sessions = map[string]*termSess{}
)

func HandleTerminal(w *wsConn, serverID, session, op, data string, cols, rows int) {
	if !termSessionAllow.MatchString(session) {
		return
	}
	switch op {
	case "open":
		go OpenSession(w, serverID, session)
	case "input", "resize":
		sessMu.Lock()
		s := sessions[session]
		var term terminalProcess
		if s != nil {
			s.lastIO = time.Now()
			term = s.terminal
		}
		sessMu.Unlock()
		if term == nil {
			return
		}
		if op == "input" {
			_, _ = term.Write([]byte(data))
		} else if cols > 0 && rows > 0 && cols <= 32767 && rows <= 32767 {
			_ = term.Resize(cols, rows)
		}
	case "close":
		CloseSession(session)
	}
}

func OpenSession(w *wsConn, serverID, session string) {
	sessMu.Lock()
	if _, ok := sessions[session]; ok {
		sessMu.Unlock()
		return
	}
	now := time.Now()
	var stale []terminalProcess
	for id, s := range sessions {
		if now.Sub(s.lastIO) > termIdleTimeout {
			delete(sessions, id)
			if s.terminal != nil {
				stale = append(stale, s.terminal)
			}
		}
	}
	if len(sessions) >= maxTermSessions {
		sessMu.Unlock()
		for _, term := range stale {
			_ = term.Close()
		}
		return
	}
	s := &termSess{lastIO: now}
	sessions[session] = s
	sessMu.Unlock()
	for _, term := range stale {
		_ = term.Close()
	}
	term, err := startTerminal()
	sessMu.Lock()
	if sessions[session] != s {
		sessMu.Unlock()
		if term != nil {
			_ = term.Close()
		}
		return
	}
	if err != nil {
		delete(sessions, session)
		sessMu.Unlock()
		sendTermData(w, serverID, session, "\r\nTerminal start failed: "+err.Error()+"\r\n")
		return
	}
	s.terminal = term
	sessMu.Unlock()
	defer func() {
		sessMu.Lock()
		if sessions[session] == s {
			delete(sessions, session)
		}
		sessMu.Unlock()
		_ = term.Close()
	}()
	buf := make([]byte, 4096+utf8.UTFMax-1)
	carry := 0
	for {
		n, err := term.Read(buf[carry:])
		total := carry + n
		end := 0
		for end < total && utf8.FullRune(buf[end:total]) {
			_, size := utf8.DecodeRune(buf[end:total])
			end += size
		}
		if err != nil {
			end = total
		}
		if end > 0 {
			sessMu.Lock()
			s.lastIO = time.Now()
			sessMu.Unlock()
			if sendTermData(w, serverID, session, string(buf[:end])) != nil {
				return
			}
		}
		if err != nil {
			return
		}
		carry = copy(buf, buf[end:total])
	}
}

func sendTermData(w *wsConn, serverID, session, data string) error {
	b, _ := json.Marshal(proto.Envelope{Version: "1", Type: proto.MsgTerminal, ServerID: serverID, Payload: map[string]any{"session": session, "data": data}})
	return w.write(websocket.TextMessage, b)
}

func closeAllSessions() {
	sessMu.Lock()
	old := sessions
	sessions = map[string]*termSess{}
	var terminals []terminalProcess
	for _, s := range old {
		if s.terminal != nil {
			terminals = append(terminals, s.terminal)
		}
	}
	sessMu.Unlock()
	for _, term := range terminals {
		_ = term.Close()
	}
}

func CloseSession(session string) {
	sessMu.Lock()
	s := sessions[session]
	delete(sessions, session)
	sessMu.Unlock()
	if s != nil && s.terminal != nil {
		_ = s.terminal.Close()
	}
}
