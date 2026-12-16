package services

import (
	"strings"
	"testing"
	"time"

	"DomainManager/models"
)

func TestInQuietHours(t *testing.T) {
	loc := time.Local
	cases := []struct {
		hour int
		want bool
	}{
		{0, true},
		{7, true},
		{8, false},
		{12, false},
		{21, false},
		{22, true},
		{23, true},
	}
	for _, tc := range cases {
		at := time.Date(2026, 12, 16, tc.hour, 30, 0, 0, loc)
		if got := InQuietHours(at); got != tc.want {
			t.Fatalf("hour %d quiet=%v, want %v", tc.hour, got, tc.want)
		}
	}
}

func TestSelectAlertChannels(t *testing.T) {
	channels := []models.NotificationChannel{
		{ID: 1, Type: "email", Enabled: true},
		{ID: 2, Type: "bark", Enabled: true},
		{ID: 3, Type: "telegram", Enabled: false},
		{ID: 4, Type: "webhook", Enabled: true},
	}
	got := SelectAlertChannels(channels)
	if len(got) != 1 || got[0].ID != 2 {
		t.Fatalf("alert channels = %+v, want enabled bark only", got)
	}

	emailOnly := []models.NotificationChannel{{ID: 1, Type: "email", Enabled: true}, {ID: 4, Type: "webhook", Enabled: true}}
	got = SelectAlertChannels(emailOnly)
	if len(got) != 1 || got[0].Type != "email" {
		t.Fatalf("alert fallback = %+v, want email", got)
	}

	hookOnly := []models.NotificationChannel{{ID: 4, Type: "webhook", Enabled: true}}
	got = SelectAlertChannels(hookOnly)
	if len(got) != 1 || got[0].Type != "webhook" {
		t.Fatalf("alert webhook = %+v, want webhook", got)
	}
}

func TestSelectDigestChannels(t *testing.T) {
	withMail := []models.NotificationChannel{
		{ID: 1, Type: "email", Enabled: true},
		{ID: 2, Type: "bark", Enabled: true},
	}
	got := SelectDigestChannels(withMail)
	if len(got) != 1 || got[0].Type != "email" {
		t.Fatalf("digest = %+v, want email", got)
	}
	barkOnly := []models.NotificationChannel{{ID: 2, Type: "bark", Enabled: true}}
	got = SelectDigestChannels(barkOnly)
	if len(got) != 1 || got[0].Type != "bark" {
		t.Fatalf("digest bark = %+v, want bark", got)
	}
}

func TestBuildExpiryNotice(t *testing.T) {
	expiry := time.Date(2026, 12, 20, 0, 0, 0, 0, time.Local)
	notice := BuildExpiryNotice(
		[]models.Domain{{ID: 3, Name: "example.com", ExpiryDate: &expiry}},
		[]models.Certificate{{ID: 9, Domain: "example.com", NotAfter: &expiry}},
	)
	if notice.Title != "到期提醒" {
		t.Fatalf("title = %q", notice.Title)
	}
	if !strings.Contains(notice.Content, "example.com") || !strings.Contains(notice.Content, "证书") {
		t.Fatalf("content = %q", notice.Content)
	}
	if len(notice.DomainIDs) != 1 || notice.DomainIDs[0] != 3 || notice.CertIDs[0] != 9 {
		t.Fatalf("ids = %+v %+v", notice.DomainIDs, notice.CertIDs)
	}

	domainsOnly := BuildExpiryNotice([]models.Domain{{ID: 1, Name: "a.com"}}, nil)
	if domainsOnly.Title != "域名到期提醒" {
		t.Fatalf("domain title = %q", domainsOnly.Title)
	}
	certsOnly := BuildExpiryNotice(nil, []models.Certificate{{ID: 2, Domain: "a.com"}})
	if certsOnly.Title != "证书到期提醒" {
		t.Fatalf("cert title = %q", certsOnly.Title)
	}
}
