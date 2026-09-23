package master

import (
	"crypto/tls"
	"fmt"
	"net"
	"net/smtp"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
)

// 邮件通知（标准库 net/smtp，无新依赖）：登录成功 / 测试邮件。
// 465 端口隐式 TLS，其余先明文连、服务端支持则 STARTTLS；无认证信息则匿名发送。

func smtpAddr(s Settings) string {
	port := s.SmtpPort
	if port <= 0 {
		port = 25
	}
	return fmt.Sprintf("%s:%d", strings.TrimSpace(s.SmtpHost), port)
}

func validMailAddr(a string) bool {
	a = strings.TrimSpace(a)
	if a == "" || len(a) > 255 || strings.ContainsAny(a, " \t\r\n<>") {
		return false
	}
	parts := strings.Split(a, "@")
	return len(parts) == 2 && parts[0] != "" && strings.Contains(parts[1], ".")
}

// validateSMTP 校验邮件配置：开通知必须填全；收件人/发件人格式校验。
func validateSMTP(s *Settings) error {
	if !s.LoginNotify {
		return nil
	}
	if strings.TrimSpace(s.SmtpHost) == "" {
		return fmt.Errorf("smtp_host required")
	}
	if s.SmtpPort < 0 || s.SmtpPort > 65535 {
		return fmt.Errorf("smtp_port must be 0-65535")
	}
	if !validMailAddr(s.SmtpFrom) {
		return fmt.Errorf("smtp_from invalid")
	}
	if !validMailAddr(s.NotifyMail) {
		return fmt.Errorf("notify_mail invalid")
	}
	return nil
}

func smtpClient(s Settings) (*smtp.Client, error) {
	addr := smtpAddr(s)
	if s.SmtpPort == 465 {
		conn, err := tls.DialWithDialer(&net.Dialer{Timeout: 10 * time.Second}, "tcp", addr, &tls.Config{ServerName: strings.TrimSpace(s.SmtpHost)})
		if err != nil {
			return nil, err
		}
		return smtp.NewClient(conn, strings.TrimSpace(s.SmtpHost))
	}
	c, err := smtp.Dial(addr)
	if err != nil {
		return nil, err
	}
	if ok, _ := c.Extension("STARTTLS"); ok {
		if err := c.StartTLS(&tls.Config{ServerName: strings.TrimSpace(s.SmtpHost)}); err != nil {
			c.Close()
			return nil, err
		}
	}
	return c, nil
}

func buildLoginMail(s Settings, username, ip string, at time.Time, tz string) []byte {
	if tz == "" {
		tz = "Asia/Shanghai"
	}
	loc, err := time.LoadLocation(tz)
	if err != nil {
		loc = time.UTC
	}
	head := "From: " + s.SmtpFrom + "\r\n" +
		"To: " + s.NotifyMail + "\r\n" +
		"Subject: 面板登录提醒：" + username + "\r\n" +
		"Content-Type: text/plain; charset=utf-8\r\n\r\n"
	body := fmt.Sprintf("你的服务器管理面板刚刚登录成功。\n\n账号：%s\n时间：%s\n来源 IP：%s\n\n如果不是你本人操作，请立即改密并检查审计日志。\n",
		username, at.In(loc).Format("2006-01-02 15:04:05"), ip)
	return []byte(head + body)
}

// sendMail 发一封纯文本邮件（调用方控制超时与异步）。
func sendMail(s Settings, to string, msg []byte) error {
	c, err := smtpClient(s)
	if err != nil {
		return err
	}
	defer c.Close()
	if s.SmtpUser != "" {
		auth := smtp.PlainAuth("", s.SmtpUser, s.SmtpPass, strings.TrimSpace(s.SmtpHost))
		if err := c.Auth(auth); err != nil {
			return err
		}
	}
	if err := c.Mail(strings.TrimSpace(s.SmtpFrom)); err != nil {
		return err
	}
	if err := c.Rcpt(to); err != nil {
		return err
	}
	w, err := c.Data()
	if err != nil {
		return err
	}
	if _, err := w.Write(msg); err != nil {
		return err
	}
	return w.Close()
}

// notifyLogin 登录成功异步通知：失败只记日志，不挡登录。
func (a *App) notifyLogin(username, ip string) {
	s := a.loadSettings()
	if !s.LoginNotify {
		return
	}
	go func() {
		msg := buildLoginMail(s, username, ip, time.Now(), s.Timezone)
		if err := sendMail(s, s.NotifyMail, msg); err != nil {
			logHub("login notify mail failed: " + err.Error())
		}
	}()
}

// handleSMTPTest 发送测试邮件（走当前库配置 + 本次提交的覆盖值，方便保存前验证）。
func (a *App) handleSMTPTest(c *gin.Context) {
	var in Settings
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(400, gin.H{"error": "bad request"})
		return
	}
	cur := a.loadSettings()
	// 密码框含星号/空视为未修改（与 frps_token 同规则）。
	if in.SmtpPass != "" && !strings.Contains(in.SmtpPass, "*") {
		cur.SmtpPass = in.SmtpPass
	}
	if in.SmtpHost != "" {
		cur.SmtpHost = in.SmtpHost
	}
	if in.SmtpPort >= 0 {
		cur.SmtpPort = in.SmtpPort
	}
	if in.SmtpUser != "" {
		cur.SmtpUser = in.SmtpUser
	}
	if in.SmtpFrom != "" {
		cur.SmtpFrom = in.SmtpFrom
	}
	if in.NotifyMail != "" {
		cur.NotifyMail = in.NotifyMail
	}
	cur.LoginNotify = true
	if err := validateSMTP(&cur); err != nil {
		c.JSON(400, gin.H{"error": err.Error()})
		return
	}
	msg := []byte("From: " + cur.SmtpFrom + "\r\n" +
		"To: " + cur.NotifyMail + "\r\n" +
		"Subject: 面板邮件通道测试\r\n" +
		"Content-Type: text/plain; charset=utf-8\r\n\r\n" +
		"这是一封测试邮件，说明 SMTP 配置可用，登录通知将会发到该邮箱。\n")
	if err := sendMail(cur, cur.NotifyMail, msg); err != nil {
		c.JSON(502, gin.H{"error": "smtp send failed: " + err.Error()})
		return
	}
	c.JSON(200, gin.H{"ok": true})
}
