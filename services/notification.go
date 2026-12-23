package services

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"mime"
	"net"
	"net/http"
	"net/smtp"
	"net/url"
	"strconv"
	"strings"
	"time"

	"DomainManager/config"
)

type NotificationService struct{}

type BarkPayload struct {
	Title     string `json:"title"`
	Body      string `json:"body"`
	Group     string `json:"group"`
	Sound     string `json:"sound"`
	IsArchive int    `json:"isArchive"`
}

type TelegramMessage struct {
	ChatID    string `json:"chat_id"`
	Text      string `json:"text"`
	ParseMode string `json:"parse_mode"`
}

type TelegramConfig struct {
	BotToken string `json:"bot_token"`
	ChatID   string `json:"chat_id"`
}

type BarkConfig struct {
	Server string `json:"server"`
	Key    string `json:"key"`
	Group  string `json:"group"`
}

type EmailConfig struct {
	SMTPHost string `json:"smtp_host"`
	SMTPPort string `json:"smtp_port"`
	Username string `json:"username"`
	Password string `json:"password"`
	From     string `json:"from"`
	FromName string `json:"from_name"`
	To       string `json:"to"`
	UseTLS   bool   `json:"use_tls"`
}

type WebhookConfig struct {
	URL    string `json:"url"`
	Method string `json:"method"`
}

func NewNotificationService() *NotificationService {
	return &NotificationService{}
}

// notificationHTTPClient bounds every outbound notification request so a hung
// remote endpoint cannot block the HTTP handler or the scheduler tick.
var notificationHTTPClient = &http.Client{Timeout: 10 * time.Second}

func (s *NotificationService) SendBark(config BarkConfig, title, body string) error {
	key := strings.TrimSpace(config.Key)
	if key == "" {
		return fmt.Errorf("bark key is required")
	}
	server := strings.TrimSpace(config.Server)
	if server == "" {
		server = "https://api.day.app"
	}

	payload := BarkPayload{
		Title:     title,
		Body:      body,
		Group:     config.Group,
		Sound:     "bell",
		IsArchive: 1,
	}

	jsonData, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("failed to marshal bark payload: %w", err)
	}

	if _, err := ValidatePublicURL(server); err != nil {
		return fmt.Errorf("notification delivery failed")
	}
	apiURL := fmt.Sprintf("%s/%s", strings.TrimRight(server, "/"), url.PathEscape(key))
	resp, err := NewPublicHTTPClient(10 * time.Second).Post(apiURL, "application/json", bytes.NewBuffer(jsonData))
	if err != nil {
		return fmt.Errorf("notification delivery failed")
	}
	defer resp.Body.Close()
	io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode != 200 {
		return fmt.Errorf("notification delivery failed")
	}

	return nil
}

func (s *NotificationService) SendTelegram(config TelegramConfig, title, body string) error {
	token := strings.TrimSpace(config.BotToken)
	chatID := strings.TrimSpace(config.ChatID)
	if token == "" || chatID == "" {
		return fmt.Errorf("telegram bot token and chat_id are required")
	}
	if strings.ContainsAny(token, " \t\r\n/?#@\\") {
		return fmt.Errorf("invalid telegram bot token")
	}

	text := fmt.Sprintf("<b>%s</b>\n\n%s", html.EscapeString(title), html.EscapeString(body))
	msg := TelegramMessage{
		ChatID:    chatID,
		Text:      text,
		ParseMode: "HTML",
	}

	jsonData, err := json.Marshal(msg)
	if err != nil {
		return fmt.Errorf("failed to marshal telegram message: %w", err)
	}

	apiURL := fmt.Sprintf("https://api.telegram.org/bot%s/sendMessage", url.PathEscape(token))
	resp, err := notificationHTTPClient.Post(apiURL, "application/json", bytes.NewBuffer(jsonData))
	if err != nil {
		return fmt.Errorf("failed to send telegram message: %w", sanitizeURLError(err))
	}
	defer resp.Body.Close()

	bodyResp, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode != 200 {
		return fmt.Errorf("telegram API returned status %d: %s", resp.StatusCode, truncate(string(bodyResp), 200))
	}

	return nil
}

func (s *NotificationService) SendWebhook(config WebhookConfig, title, body string) error {
	rawURL := strings.TrimSpace(config.URL)
	if rawURL == "" {
		return fmt.Errorf("webhook URL is required")
	}

	method := strings.ToUpper(strings.TrimSpace(config.Method))
	if method == "" {
		method = "POST"
	}
	if method != "POST" && method != "GET" {
		return fmt.Errorf("notification delivery failed")
	}
	parsedURL, err := ValidatePublicURL(rawURL)
	if err != nil {
		return fmt.Errorf("notification delivery failed")
	}

	nowStr := time.Now().Format(time.RFC3339)
	var req *http.Request
	if method == "GET" {
		q := parsedURL.Query()
		q.Set("title", title)
		q.Set("body", body)
		q.Set("time", nowStr)
		parsedURL.RawQuery = q.Encode()
		req, err = http.NewRequest("GET", parsedURL.String(), nil)
		if err != nil {
			return fmt.Errorf("failed to create webhook request: %w", err)
		}
	} else {
		payload := map[string]string{
			"title": title,
			"body":  body,
			"time":  nowStr,
		}
		jsonData, err := json.Marshal(payload)
		if err != nil {
			return fmt.Errorf("failed to marshal webhook payload: %w", err)
		}
		req, err = http.NewRequest(method, parsedURL.String(), bytes.NewBuffer(jsonData))
		if err != nil {
			return fmt.Errorf("failed to create webhook request: %w", err)
		}
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := NewPublicHTTPClient(10 * time.Second).Do(req)
	if err != nil {
		return fmt.Errorf("notification delivery failed")
	}
	defer resp.Body.Close()
	io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode >= 400 {
		return fmt.Errorf("notification delivery failed")
	}

	return nil
}

func (s *NotificationService) SendEmail(config EmailConfig, subject, body string) error {
	return s.sendEmail(config, subject, body, false)
}

func (s *NotificationService) sendEmail(config EmailConfig, subject, body string, publicOnly bool) error {
	host := strings.TrimSpace(config.SMTPHost)
	port := strings.TrimSpace(config.SMTPPort)
	if host == "" || port == "" {
		return fmt.Errorf("SMTP host and port are required")
	}
	if p, err := strconv.Atoi(port); err != nil || p < 1 || p > 65535 {
		return fmt.Errorf("invalid SMTP port")
	}
	if config.From == "" {
		config.From = config.Username
	}
	from := config.From
	if config.FromName != "" {
		from = fmt.Sprintf("%s <%s>", mime.QEncoding.Encode("UTF-8", config.FromName), config.From)
	}

	toAddrs := splitAndTrim(config.To, ",")
	if len(toAddrs) == 0 {
		return fmt.Errorf("at least one recipient email is required")
	}

	addr := net.JoinHostPort(host, port)
	tlsConfig := &tls.Config{ServerName: host}
	dialer := &net.Dialer{Timeout: 15 * time.Second}

	// Port 465 is implicit TLS. Other ports follow UseTLS: on means STARTTLS, off stays plain.
	var conn net.Conn
	var err error
	if publicOnly {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		rawConn, dialErr := DialPublicTCP(ctx, host, port, 15*time.Second)
		cancel()
		if dialErr != nil {
			return fmt.Errorf("notification delivery failed")
		}
		if port == "465" {
			tlsConn := tls.Client(rawConn, tlsConfig)
			_ = tlsConn.SetDeadline(time.Now().Add(15 * time.Second))
			if err = tlsConn.Handshake(); err != nil {
				rawConn.Close()
				return fmt.Errorf("notification delivery failed")
			}
			_ = tlsConn.SetDeadline(time.Time{})
			conn = tlsConn
		} else {
			conn = rawConn
		}
	} else if port == "465" {
		conn, err = tls.DialWithDialer(dialer, "tcp", addr, tlsConfig)
	} else {
		conn, err = dialer.Dial("tcp", addr)
	}
	if err != nil {
		return fmt.Errorf("failed to connect to SMTP server: %w", err)
	}
	defer conn.Close()

	client, err := smtp.NewClient(conn, host)
	if err != nil {
		return fmt.Errorf("failed to start SMTP session: %w", err)
	}
	defer client.Close()

	if port != "465" && config.UseTLS {
		if err := client.StartTLS(tlsConfig); err != nil {
			return fmt.Errorf("failed to start TLS: %w", err)
		}
	}

	if config.Username != "" {
		auth := smtp.PlainAuth("", config.Username, config.Password, host)
		if err := client.Auth(auth); err != nil {
			return fmt.Errorf("SMTP authentication failed: %w", err)
		}
	}

	if err := client.Mail(config.From); err != nil {
		return fmt.Errorf("SMTP MAIL FROM failed: %w", err)
	}
	for _, to := range toAddrs {
		if err := client.Rcpt(to); err != nil {
			return fmt.Errorf("SMTP RCPT TO %s failed: %w", to, err)
		}
	}

	w, err := client.Data()
	if err != nil {
		return fmt.Errorf("failed to open SMTP data connection: %w", err)
	}

	encodedSubject := mime.QEncoding.Encode("UTF-8", subject)
	msg := fmt.Sprintf("From: %s\r\nTo: %s\r\nSubject: %s\r\nMIME-Version: 1.0\r\nContent-Type: text/plain; charset=UTF-8\r\nContent-Transfer-Encoding: 8bit\r\n\r\n%s",
		from, strings.Join(toAddrs, ","), encodedSubject, body)
	if _, err := w.Write([]byte(msg)); err != nil {
		w.Close()
		return fmt.Errorf("failed to write email body: %w", err)
	}
	if err := w.Close(); err != nil {
		return fmt.Errorf("failed to finish email: %w", err)
	}
	client.Quit()

	return nil
}

func (s *NotificationService) SendByType(notificationType, configStr, title, body string) error {
	return s.sendByType(notificationType, configStr, title, body, false)
}

func (s *NotificationService) sendByType(notificationType, configStr, title, body string, publicEmailOnly bool) error {
	switch notificationType {
	case "bark":
		var config BarkConfig
		if err := json.Unmarshal([]byte(configStr), &config); err != nil {
			return fmt.Errorf("invalid bark config: %w", err)
		}
		return s.SendBark(config, title, body)

	case "telegram":
		var config TelegramConfig
		if err := json.Unmarshal([]byte(configStr), &config); err != nil {
			return fmt.Errorf("invalid telegram config: %w", err)
		}
		return s.SendTelegram(config, title, body)

	case "email":
		var config EmailConfig
		if err := json.Unmarshal([]byte(configStr), &config); err != nil {
			return fmt.Errorf("invalid email config: %w", err)
		}
		return s.sendEmail(config, title, body, publicEmailOnly)

	case "webhook":
		var config WebhookConfig
		if err := json.Unmarshal([]byte(configStr), &config); err != nil {
			return fmt.Errorf("invalid webhook config: %w", err)
		}
		return s.SendWebhook(config, title, body)

	default:
		return fmt.Errorf("unsupported notification type: %s", notificationType)
	}
}

// SendChannelWithPolicy sends a notification for a stored channel while
// enforcing SSRF protection on user-supplied SMTP hosts and recipient
// restrictions when falling back to global SMTP.
func (s *NotificationService) SendChannelWithPolicy(channelType, rawConfig, title, body, userEmail string, restrictGlobalRecipient bool) error {
	if channelType != "email" {
		return s.sendByType(channelType, rawConfig, title, body, false)
	}
	var raw EmailConfig
	if err := json.Unmarshal([]byte(rawConfig), &raw); err != nil {
		return fmt.Errorf("invalid email config: %w", err)
	}
	hasCustomHost := strings.TrimSpace(raw.SMTPHost) != ""
	cfgStr := rawConfig
	if !hasCustomHost {
		if restrictGlobalRecipient {
			restricted, err := RestrictGlobalSMTPTest(cfgStr, userEmail)
			if err != nil {
				return err
			}
			cfgStr = restricted
		}
		cfgStr = ApplyGlobalSMTPDefaults("email", cfgStr)
	}
	return s.sendByType("email", cfgStr, title, body, hasCustomHost)
}

// ApplyGlobalSMTPDefaults merges the system-wide SMTP settings (configured in
// 系统设置 -> SMTP) into an email channel config when the channel does not
// specify its own SMTP server. Unset SMTP_ENABLED counts as enabled for
// backward compatibility; an explicit "false" disables the merge.
func ApplyGlobalSMTPDefaults(channelType, configStr string) string {
	if channelType != "email" {
		return configStr
	}
	if config.GetSetting(config.SettingSMTPEnabled) == "false" {
		return configStr
	}
	var cfg EmailConfig
	if err := json.Unmarshal([]byte(configStr), &cfg); err != nil {
		return configStr
	}
	// Never merge system-wide SMTP credentials or defaults onto a channel that
	// specifies its own SMTP server (doing so would exfiltrate global SMTP
	// credentials to a user-controlled host).
	if strings.TrimSpace(cfg.SMTPHost) != "" {
		return configStr
	}
	cfg.SMTPHost = config.GetSetting(config.SettingSMTPHost)
	if cfg.SMTPPort == "" {
		cfg.SMTPPort = config.GetSetting(config.SettingSMTPPort)
	}
	if cfg.Username == "" {
		cfg.Username = config.GetSetting(config.SettingSMTPUsername)
	}
	if cfg.Password == "" {
		cfg.Password = config.GetSetting(config.SettingSMTPPassword)
	}
	if cfg.From == "" {
		cfg.From = config.GetSetting(config.SettingSMTPFrom)
	}
	if cfg.FromName == "" {
		cfg.FromName = config.GetSetting(config.SettingSMTPFromName)
	}
	if !cfg.UseTLS {
		enc := strings.ToLower(strings.TrimSpace(config.GetSetting(config.SettingSMTPEncryption)))
		cfg.UseTLS = enc == "ssl" || enc == "tls" || enc == "starttls"
	}
	out, err := json.Marshal(cfg)
	if err != nil {
		return configStr
	}
	return string(out)
}

// RestrictGlobalSMTPTest forces a test that falls back to the system SMTP
// account to the signed-in user's own address.
func RestrictGlobalSMTPTest(configStr, userEmail string) (string, error) {
	var cfg EmailConfig
	if err := json.Unmarshal([]byte(configStr), &cfg); err != nil {
		return configStr, nil
	}
	if strings.TrimSpace(cfg.SMTPHost) != "" {
		return configStr, nil
	}
	if strings.TrimSpace(userEmail) == "" {
		return "", fmt.Errorf("使用系统 SMTP 时，测试邮件只能发给当前账号邮箱")
	}
	cfg.To = strings.TrimSpace(userEmail)
	out, err := json.Marshal(cfg)
	if err != nil {
		return "", err
	}
	return string(out), nil
}
