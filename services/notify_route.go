package services

import (
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"DomainManager/database"
	"DomainManager/models"
)

// ErrQuietHours means an automatic push was skipped because it is outside the
// daytime window. Callers must not record the run, so the same task still fires
// after 08:00.
var ErrQuietHours = errors.New("quiet hours")

// QuietHoursStart is 22:00 and QuietHoursEnd is 08:00, both in the server's
// local timezone. Pushes resume at 08:00 and stop again at 22:00.
const (
	QuietHoursStart = 22
	QuietHoursEnd   = 8
)

// InQuietHours reports whether t falls in the local overnight window
// [22:00, 08:00).
func InQuietHours(t time.Time) bool {
	hour := t.In(time.Local).Hour()
	return hour < QuietHoursEnd || hour >= QuietHoursStart
}

// SelectAlertChannels picks where an expiry reminder should go.
// Phone channels (Bark, Telegram) win when any are enabled. Otherwise email,
// and webhook only when nothing more direct is configured.
func SelectAlertChannels(channels []models.NotificationChannel) []models.NotificationChannel {
	var push, email, webhook []models.NotificationChannel
	for _, ch := range channels {
		if !ch.Enabled {
			continue
		}
		switch ch.Type {
		case "bark", "telegram":
			push = append(push, ch)
		case "email":
			email = append(email, ch)
		case "webhook":
			webhook = append(webhook, ch)
		}
	}
	if len(push) > 0 {
		return push
	}
	if len(email) > 0 {
		return email
	}
	return webhook
}

// SelectDigestChannels picks where a system-info digest should go.
// Email is preferred so a daily summary does not buzz a phone. When the user
// has no mailbox configured, every enabled channel is used.
func SelectDigestChannels(channels []models.NotificationChannel) []models.NotificationChannel {
	var email, enabled []models.NotificationChannel
	for _, ch := range channels {
		if !ch.Enabled {
			continue
		}
		enabled = append(enabled, ch)
		if ch.Type == "email" {
			email = append(email, ch)
		}
	}
	if len(email) > 0 {
		return email
	}
	return enabled
}

// ExpiryNotice is the text and the row ids behind one reminder.
type ExpiryNotice struct {
	Title     string
	Content   string
	DomainIDs []uint
	CertIDs   []uint
}

// BuildExpiryNotice formats domains and certificates that expire within a week.
func BuildExpiryNotice(domains []models.Domain, certs []models.Certificate) ExpiryNotice {
	var b strings.Builder
	domainIDs := make([]uint, 0, len(domains))
	certIDs := make([]uint, 0, len(certs))
	if len(domains) > 0 {
		b.WriteString("以下域名将在7天内到期：\n")
		for _, d := range domains {
			expiry := ""
			if d.ExpiryDate != nil {
				expiry = d.ExpiryDate.In(time.Local).Format("2006-01-02")
			}
			fmt.Fprintf(&b, "- %s (到期: %s)\n", d.Name, expiry)
			domainIDs = append(domainIDs, d.ID)
		}
	}
	if len(certs) > 0 {
		if b.Len() > 0 {
			b.WriteString("\n")
		}
		b.WriteString("以下证书将在7天内到期：\n")
		for _, cert := range certs {
			expiry := ""
			if cert.NotAfter != nil {
				expiry = cert.NotAfter.In(time.Local).Format("2006-01-02")
			}
			fmt.Fprintf(&b, "- %s (到期: %s)\n", cert.Domain, expiry)
			certIDs = append(certIDs, cert.ID)
		}
	}
	title := "到期提醒"
	switch {
	case len(domains) > 0 && len(certs) == 0:
		title = "域名到期提醒"
	case len(certs) > 0 && len(domains) == 0:
		title = "证书到期提醒"
	}
	return ExpiryNotice{Title: title, Content: b.String(), DomainIDs: domainIDs, CertIDs: certIDs}
}

// DeliverChannels sends one message through the given channels and writes a log
// row for each attempt. The returned count is how many channels accepted it.
func DeliverChannels(channels []models.NotificationChannel, title, content string) int {
	svc := NewNotificationService()
	sent := 0
	userCache := map[uint]*models.User{}
	for _, ch := range channels {
		var userEmail string
		restrictGlobal := true
		if ch.Type == "email" && ch.UserID != 0 {
			u, ok := userCache[ch.UserID]
			if !ok {
				var loaded models.User
				if err := database.DB.First(&loaded, ch.UserID).Error; err == nil {
					u = &loaded
				}
				userCache[ch.UserID] = u
			}
			if u != nil {
				userEmail = u.Email
				restrictGlobal = u.RoleGroup != "admin"
			}
		}
		entry := models.NotificationLog{
			ChannelID: ch.ID,
			Title:     title,
			Content:   content,
			Status:    "success",
		}
		if err := svc.SendChannelWithPolicy(ch.Type, ch.Config, title, content, userEmail, restrictGlobal); err != nil {
			entry.Status = "failed"
			entry.Error = SanitizeNotificationError(err)
			log.Printf("[notify] channel %d (%s): %v", ch.ID, ch.Type, err)
		} else {
			sent++
		}
		if err := database.DB.Create(&entry).Error; err != nil {
			log.Printf("[notify] save log: %v", err)
		}
	}
	return sent
}

// SanitizeNotificationError avoids exposing raw network dial/TLS/banner errors
// to users (which could act as an internal port-scanning oracle) while keeping
// clear configuration/API errors readable.
func SanitizeNotificationError(err error) string {
	if err == nil {
		return ""
	}
	msg := err.Error()
	for _, prefix := range []string{
		"notification delivery failed",
		"failed to connect to SMTP server",
		"failed to start SMTP session",
		"failed to start TLS",
	} {
		if strings.HasPrefix(msg, prefix) {
			return "通知发送失败，请检查渠道配置或网络连通性"
		}
	}
	return truncate(msg, 300)
}
