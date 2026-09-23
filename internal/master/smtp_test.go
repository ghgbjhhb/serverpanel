package master

import (
	"bufio"
	"net"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// fakeSMTP 最简明文服务：EHLO/MAIL/RCPT/DATA/QUIT，收下正文供断言。
func fakeSMTP(t *testing.T) (addr string, got *string, close func()) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var body string
	got = &body
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		r := bufio.NewReader(conn)
		w := bufio.NewWriter(conn)
		line := func(s string) {
			w.WriteString(s + "\r\n")
			w.Flush()
		}
		read := func() string {
			l, _ := r.ReadString('\n')
			return l
		}
		line("220 fake ready")
		inData := false
		var data strings.Builder
		for {
			l := read()
			if l == "" {
				return
			}
			up := strings.ToUpper(strings.TrimSpace(l))
			switch {
			case inData:
				if strings.TrimSpace(l) == "." {
					inData = false
					body = data.String()
					line("250 ok")
				} else {
					data.WriteString(l)
				}
			case strings.HasPrefix(up, "EHLO") || strings.HasPrefix(up, "HELO"):
				line("250-hi")
				line("250 OK")
			case strings.HasPrefix(up, "MAIL FROM"):
				line("250 ok")
			case strings.HasPrefix(up, "RCPT TO"):
				line("250 ok")
			case strings.HasPrefix(up, "DATA"):
				inData = true
				line("354 go")
			case strings.HasPrefix(up, "QUIT"):
				line("221 bye")
				return
			case strings.HasPrefix(up, "RSET"):
				line("250 ok")
			default:
				line("502 unimplemented")
			}
		}
	}()
	return ln.Addr().String(), got, func() { ln.Close() }
}

func smtpTestSettings(addr string) Settings {
	host, port, _ := strings.Cut(addr, ":")
	var p int
	for _, c := range port {
		p = p*10 + int(c-'0')
	}
	return Settings{
		SmtpHost: host, SmtpPort: p,
		SmtpFrom: "panel@example.com", NotifyMail: "me@example.com",
		LoginNotify: true, Timezone: "Asia/Shanghai",
	}
}

func TestSendMailFlow(t *testing.T) {
	addr, got, close := fakeSMTP(t)
	defer close()
	s := smtpTestSettings(addr)
	msg := buildLoginMail(s, "admin", "1.2.3.4", time.Date(2026, 9, 24, 10, 0, 0, 0, time.UTC), s.Timezone)
	if err := sendMail(s, s.NotifyMail, msg); err != nil {
		t.Fatalf("send: %v", err)
	}
	if !strings.Contains(*got, "admin") || !strings.Contains(*got, "1.2.3.4") || !strings.Contains(*got, "18:00:00") {
		t.Fatalf("bad body:\n%s", *got)
	}
}

func TestValidateSMTP(t *testing.T) {
	off := Settings{}
	if err := validateSMTP(&off); err != nil {
		t.Fatal("disabled should pass")
	}
	bad := Settings{LoginNotify: true}
	if err := validateSMTP(&bad); err == nil {
		t.Fatal("empty host accepted")
	}
	bad = Settings{LoginNotify: true, SmtpHost: "smtp.example.com", SmtpFrom: "nope", NotifyMail: "me@example.com"}
	if err := validateSMTP(&bad); err == nil {
		t.Fatal("bad from accepted")
	}
	ok := Settings{LoginNotify: true, SmtpHost: "smtp.example.com", SmtpPort: 465, SmtpFrom: "a@example.com", NotifyMail: "b@example.com"}
	if err := validateSMTP(&ok); err != nil {
		t.Fatalf("valid rejected: %v", err)
	}
}

func TestSmtpPassMasked(t *testing.T) {
	app := testApp(t)
	tk := login(t, app)
	app.DB.Model(&Settings{}).Where("id = ?", 1).Update("smtp_pass", "secret123")
	app.settingsCache.Store((*Settings)(nil))
	w := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/api/v1/settings", nil)
	req.Header.Set("Authorization", "Bearer "+tk)
	app.Router().ServeHTTP(w, req)
	if w.Code != 200 || strings.Contains(w.Body.String(), "secret123") {
		t.Fatalf("pass leaked: %d %s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "smtp_pass") {
		t.Fatal("smtp_pass missing")
	}
}
