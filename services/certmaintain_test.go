package services

import (
	"path/filepath"
	"testing"
	"time"

	"DomainManager/config"
	"DomainManager/database"
	"DomainManager/models"
)

func TestMaintainUserCertificatesDedupeAndMatch(t *testing.T) {
	config.AppConfig = &config.Config{
		DBPath: filepath.Join(t.TempDir(), "test.db"),
		JWTKey: "test-jwt",
	}
	database.Init()
	t.Cleanup(func() {
		if sqlDB, err := database.DB.DB(); err == nil {
			sqlDB.Close()
		}
	})

	user := models.User{Username: "cert-user", Email: "cert-user@example.com", Password: "x", RoleGroup: "user"}
	if err := database.DB.Create(&user).Error; err != nil {
		t.Fatal(err)
	}
	domain := models.Domain{UserID: user.ID, Name: "example.com", Status: "active"}
	if err := database.DB.Create(&domain).Error; err != nil {
		t.Fatal(err)
	}

	later := time.Now().Add(48 * time.Hour)
	earlier := time.Now().Add(24 * time.Hour)
	expired := time.Now().Add(-48 * time.Hour)
	sameDay := time.Date(later.Year(), later.Month(), later.Day(), 1, 0, 0, 0, time.Local)

	rows := []models.Certificate{
		{UserID: user.ID, Domain: "example.com", SerialNumber: "ABC", NotAfter: &earlier, Status: "active", Issuer: "Let's Encrypt"},
		{UserID: user.ID, Domain: "*.example.com", SerialNumber: "abc", NotAfter: &later, Status: "active", Issuer: "Let's Encrypt", SubjectAltNames: "DNS:www.example.com"},
		{UserID: user.ID, Domain: "other.com", Issuer: "Let's Encrypt", NotAfter: &sameDay, Status: "active", Certificate: "pem"},
		{UserID: user.ID, Domain: "other.com", Issuer: "Let's Encrypt", NotAfter: &sameDay, Status: "active"},
		{UserID: user.ID, Domain: "old.example.com", NotAfter: &expired, Status: "active", IsExpired: false},
	}
	for i := range rows {
		if err := database.DB.Create(&rows[i]).Error; err != nil {
			t.Fatal(err)
		}
	}

	result, err := MaintainUserCertificates(user.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	if result.Removed != 2 {
		t.Fatalf("removed = %d, want 2", result.Removed)
	}
	if result.Refreshed < 1 {
		t.Fatalf("refreshed = %d, want the expired certificate updated", result.Refreshed)
	}

	var left []models.Certificate
	if err := database.DB.Where("user_id = ?", user.ID).Find(&left).Error; err != nil {
		t.Fatal(err)
	}
	if len(left) != 3 {
		t.Fatalf("kept %d certificates, want 3", len(left))
	}
	for _, cert := range left {
		switch cert.Domain {
		case "*.example.com":
			if cert.MatchedDomainID != domain.ID {
				t.Fatalf("wildcard cert matched %d, want domain %d", cert.MatchedDomainID, domain.ID)
			}
			if !cert.NotAfter.Equal(later) && cert.NotAfter.Before(later.Add(-time.Second)) {
				t.Fatalf("kept earlier serial duplicate: %v", cert.NotAfter)
			}
		case "other.com":
			if cert.Certificate == "" {
				t.Fatal("fingerprint dedupe dropped the row that has a certificate body")
			}
		case "old.example.com":
			if !cert.IsExpired || cert.Status != "expired" {
				t.Fatalf("expired cert status = %s is_expired=%v", cert.Status, cert.IsExpired)
			}
			if cert.MatchedDomainID != domain.ID {
				t.Fatalf("subdomain cert matched %d, want parent %d", cert.MatchedDomainID, domain.ID)
			}
		}
	}

	var saved models.Domain
	if err := database.DB.First(&saved, domain.ID).Error; err != nil {
		t.Fatal(err)
	}
	if saved.CertCount != 2 {
		t.Fatalf("cert_count = %d, want 2", saved.CertCount)
	}
}

func TestExtractPrimaryDomainDNSWildcard(t *testing.T) {
	if got := extractPrimaryDomain("DNS:*.example.com, DNS:example.com"); got != "example.com" {
		t.Fatalf("extractPrimaryDomain = %q, want example.com", got)
	}
}

func TestDedupeKeepsDistinctSerialWildcardAndApex(t *testing.T) {
	config.AppConfig = &config.Config{
		DBPath: filepath.Join(t.TempDir(), "test.db"),
		JWTKey: "test-jwt",
	}
	database.Init()
	t.Cleanup(func() {
		if sqlDB, err := database.DB.DB(); err == nil {
			sqlDB.Close()
		}
	})

	user := models.User{Username: "dual-user", Email: "dual@example.com", Password: "x", RoleGroup: "user"}
	if err := database.DB.Create(&user).Error; err != nil {
		t.Fatal(err)
	}
	exp := time.Now().Add(72 * time.Hour)
	rows := []models.Certificate{
		{UserID: user.ID, Domain: "example.com", SerialNumber: "111", KeyAlgorithm: "RSA 2048", Issuer: "Let's Encrypt", NotAfter: &exp, Status: "active"},
		{UserID: user.ID, Domain: "*.example.com", SerialNumber: "222", KeyAlgorithm: "ECC P-256", Issuer: "Let's Encrypt", NotAfter: &exp, Status: "active"},
	}
	for i := range rows {
		if err := database.DB.Create(&rows[i]).Error; err != nil {
			t.Fatal(err)
		}
	}

	res, err := MaintainUserCertificates(user.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	if res.Removed != 0 {
		t.Fatalf("distinct serial certs were erroneously removed: removed=%d", res.Removed)
	}
}
