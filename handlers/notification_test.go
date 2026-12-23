package handlers

import (
	"encoding/json"
	"testing"

	"DomainManager/config"
	"DomainManager/services"
)

func TestApplyGlobalSMTPDefaults(t *testing.T) {
	config.AppConfig = &config.Config{DBSettings: map[string]string{
		config.SettingSMTPHost:       "smtp.example.com",
		config.SettingSMTPPort:       "465",
		config.SettingSMTPUsername:   "mailer",
		config.SettingSMTPPassword:   "secret",
		config.SettingSMTPFrom:       "noreply@example.com",
		config.SettingSMTPEncryption: "ssl",
	}}

	// Email channel without its own SMTP -> filled from global settings.
	out := services.ApplyGlobalSMTPDefaults("email", `{"to":"a@b.com"}`)
	var cfg services.EmailConfig
	if err := json.Unmarshal([]byte(out), &cfg); err != nil {
		t.Fatalf("unmarshal merged config: %v", err)
	}
	if cfg.SMTPHost != "smtp.example.com" || cfg.SMTPPort != "465" || cfg.Username != "mailer" || cfg.Password != "secret" {
		t.Fatalf("global SMTP not applied: %+v", cfg)
	}
	if cfg.From != "noreply@example.com" {
		t.Fatalf("from = %q, want noreply@example.com", cfg.From)
	}
	if !cfg.UseTLS {
		t.Fatal("use_tls should be true for ssl encryption")
	}

	// Email channel with STARTTLS global setting -> enables UseTLS.
	config.AppConfig.DBSettings[config.SettingSMTPEncryption] = "starttls"
	outStartTLS := services.ApplyGlobalSMTPDefaults("email", `{"to":"a@b.com"}`)
	var cfgStartTLS services.EmailConfig
	if err := json.Unmarshal([]byte(outStartTLS), &cfgStartTLS); err != nil {
		t.Fatalf("unmarshal starttls config: %v", err)
	}
	if !cfgStartTLS.UseTLS {
		t.Fatal("use_tls should be true for starttls encryption")
	}

	// Email channel with its own SMTP -> left completely untouched (must NOT
	// leak global SMTP username, password, from, or encryption settings).
	out2 := services.ApplyGlobalSMTPDefaults("email", `{"smtp_host":"own.example.com","smtp_port":"587","username":"own","to":"a@b.com"}`)
	var cfg2 services.EmailConfig
	if err := json.Unmarshal([]byte(out2), &cfg2); err != nil {
		t.Fatalf("unmarshal own config: %v", err)
	}
	if cfg2.SMTPHost != "own.example.com" || cfg2.SMTPPort != "587" || cfg2.Username != "own" {
		t.Fatalf("channel SMTP was overridden: %+v", cfg2)
	}
	if cfg2.Password != "" || cfg2.From != "" || cfg2.UseTLS {
		t.Fatalf("global SMTP credentials/settings leaked onto custom SMTP host: %+v", cfg2)
	}

	// Non-email channel -> passthrough unchanged.
	if got := services.ApplyGlobalSMTPDefaults("bark", `{"key":"x"}`); got != `{"key":"x"}` {
		t.Fatalf("bark config should pass through, got %q", got)
	}
}
