package services

import (
	"encoding/json"
	"errors"
	"log"
	"strings"
	"time"

	"DomainManager/database"
	"DomainManager/models"

	"gorm.io/gorm"
)

const (
	certimateConfigKey   = "certimate_config"
	certimateSyncedAtKey = "certimate_synced_at"
	certimateSyncEvery   = 24 * time.Hour
)

// CertMaintainResult counts what automatic certificate maintenance changed.
type CertMaintainResult struct {
	Refreshed int `json:"refreshed"`
	Matched   int `json:"matched"`
	Removed   int `json:"removed"`
	Synced    int `json:"synced"`
}

// MaintainAllCertificates refreshes, matches, and dedupes every user's
// certificates. Certimate is pulled at most once a day, and only into admin
// accounts, because the integration is a single system-wide credential.
func MaintainAllCertificates() {
	autoSyncCertimate()
	var userIDs []uint
	if err := database.DB.Model(&models.Certificate{}).Distinct("user_id").Pluck("user_id", &userIDs).Error; err != nil {
		log.Printf("[cert] list owners: %v", err)
		return
	}
	for _, userID := range userIDs {
		if _, err := MaintainUserCertificates(userID, false); err != nil {
			log.Printf("[cert] maintain user %d: %v", userID, err)
		}
	}
}

// MaintainUserCertificates dedupes, refreshes expiry status, and matches
// certificates to the user's domains. When syncCertimate is set and Certimate
// is configured, that user's certificates are pulled first.
func MaintainUserCertificates(userID uint, syncCertimate bool) (CertMaintainResult, error) {
	var result CertMaintainResult
	if syncCertimate {
		n, err := syncCertimateUser(userID)
		if err != nil {
			return result, err
		}
		result.Synced = n
	}
	removed, err := dedupeUserCertificates(userID)
	if err != nil {
		return result, err
	}
	result.Removed = removed
	refreshed, err := refreshCertificateStatus(userID)
	if err != nil {
		return result, err
	}
	result.Refreshed = refreshed
	matched, err := matchUserCertificates(userID)
	if err != nil {
		return result, err
	}
	result.Matched = matched
	return result, nil
}

func autoSyncCertimate() {
	cfg, ok := loadCertimateConfig()
	if !ok {
		return
	}
	if syncedAt, found := loadSettingTime(certimateSyncedAtKey); found && time.Since(syncedAt) < certimateSyncEvery {
		return
	}
	// Stamp the attempt first so a down Certimate is not retried every minute.
	if err := saveSetting(certimateSyncedAtKey, time.Now().Format(time.RFC3339)); err != nil {
		log.Printf("[cert] stamp certimate sync: %v", err)
		return
	}
	var admins []models.User
	if err := database.DB.Where("role_group = ?", "admin").Find(&admins).Error; err != nil {
		log.Printf("[cert] list admins: %v", err)
		return
	}
	svc := NewCertimateService(cfg)
	for _, admin := range admins {
		if _, err := svc.SyncCertificates(admin.ID); err != nil {
			log.Printf("[cert] certimate sync user %d: %v", admin.ID, err)
		}
	}
}

func syncCertimateUser(userID uint) (int, error) {
	cfg, ok := loadCertimateConfig()
	if !ok {
		return 0, nil
	}
	return NewCertimateService(cfg).SyncCertificates(userID)
}

func loadCertimateConfig() (models.CertimateConfig, bool) {
	raw, ok := loadSetting(certimateConfigKey)
	if !ok || strings.TrimSpace(raw) == "" {
		return models.CertimateConfig{}, false
	}
	var cfg models.CertimateConfig
	if err := json.Unmarshal([]byte(raw), &cfg); err != nil || strings.TrimSpace(cfg.URL) == "" {
		return models.CertimateConfig{}, false
	}
	return cfg, true
}

func loadSetting(key string) (string, bool) {
	var setting models.SystemSetting
	if err := database.DB.Where("`key` = ?", key).First(&setting).Error; err != nil {
		return "", false
	}
	return setting.Value, true
}

func loadSettingTime(key string) (time.Time, bool) {
	raw, ok := loadSetting(key)
	if !ok || strings.TrimSpace(raw) == "" {
		return time.Time{}, false
	}
	t, err := time.Parse(time.RFC3339, strings.TrimSpace(raw))
	if err != nil {
		return time.Time{}, false
	}
	return t, true
}

func saveSetting(key, value string) error {
	var setting models.SystemSetting
	err := database.DB.Where("`key` = ?", key).First(&setting).Error
	if err == nil {
		setting.Value = value
		return database.DB.Save(&setting).Error
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return err
	}
	setting = models.SystemSetting{Key: key, Value: value}
	return database.DB.Create(&setting).Error
}

func dedupeUserCertificates(userID uint) (int, error) {
	removed := 0
	for _, mode := range []string{"serial", "certimate", "fingerprint"} {
		n, err := dedupePass(userID, mode)
		if err != nil {
			return removed, err
		}
		removed += n
	}
	return removed, nil
}

func dedupePass(userID uint, mode string) (int, error) {
	var certs []models.Certificate
	if err := database.DB.Where("user_id = ?", userID).Order("id ASC").Find(&certs).Error; err != nil {
		return 0, err
	}
	groups := map[string][]models.Certificate{}
	for _, cert := range certs {
		key := certDedupeKey(cert, mode)
		if key == "" {
			continue
		}
		groups[key] = append(groups[key], cert)
	}
	removed := 0
	for _, group := range groups {
		if len(group) < 2 {
			continue
		}
		winner := group[0]
		for _, cert := range group[1:] {
			winner = preferCertificate(winner, cert, mode)
		}
		drop := make([]uint, 0, len(group)-1)
		for _, cert := range group {
			if cert.ID != winner.ID {
				drop = append(drop, cert.ID)
			}
		}
		if len(drop) == 0 {
			continue
		}
		if err := database.DB.Delete(&models.Certificate{}, drop).Error; err != nil {
			return removed, err
		}
		removed += len(drop)
	}
	return removed, nil
}

func certDedupeKey(cert models.Certificate, mode string) string {
	switch mode {
	case "serial":
		return strings.ToLower(strings.TrimSpace(cert.SerialNumber))
	case "certimate":
		return strings.TrimSpace(cert.CertimateID)
	default:
		// Certificates with a serial number are uniquely identified by serial
		// in pass 1; never collapse two certs with distinct serials (e.g. RSA +
		// ECDSA dual certs or apex + wildcard) by heuristic fingerprint.
		if strings.TrimSpace(cert.SerialNumber) != "" || cert.NotAfter == nil {
			return ""
		}
		domain := strings.ToLower(strings.TrimSpace(cert.Domain))
		domain = strings.TrimPrefix(domain, "dns:")
		domain = strings.Trim(domain, ".")
		if domain == "" {
			return ""
		}
		day := cert.NotAfter.In(time.Local).Format("2006-01-02")
		alg := strings.ToLower(strings.TrimSpace(cert.KeyAlgorithm))
		return domain + "|" + strings.ToLower(strings.TrimSpace(cert.Issuer)) + "|" + alg + "|" + day
	}
}

func preferCertificate(a, b models.Certificate, mode string) models.Certificate {
	switch mode {
	case "serial":
		if laterNotAfter(a, b) {
			return a
		}
		if laterNotAfter(b, a) {
			return b
		}
	case "fingerprint":
		if a.Certificate != "" && b.Certificate == "" {
			return a
		}
		if b.Certificate != "" && a.Certificate == "" {
			return b
		}
	}
	if a.ID >= b.ID {
		return a
	}
	return b
}

func laterNotAfter(a, b models.Certificate) bool {
	if a.NotAfter == nil {
		return false
	}
	if b.NotAfter == nil {
		return true
	}
	return a.NotAfter.After(*b.NotAfter)
}

func refreshCertificateStatus(userID uint) (int, error) {
	var certs []models.Certificate
	if err := database.DB.Where("user_id = ?", userID).Find(&certs).Error; err != nil {
		return 0, err
	}
	changed := 0
	for i := range certs {
		cert := &certs[i]
		if cert.NotAfter == nil {
			continue
		}
		expired := CalendarBeforeToday(*cert.NotAfter)
		status := "active"
		if expired {
			status = "expired"
		}
		if cert.IsExpired == expired && cert.Status == status {
			continue
		}
		if err := database.DB.Model(cert).Updates(map[string]interface{}{
			"is_expired": expired,
			"status":     status,
		}).Error; err != nil {
			return changed, err
		}
		changed++
	}
	return changed, nil
}

func matchUserCertificates(userID uint) (int, error) {
	var certs []models.Certificate
	if err := database.DB.Where("user_id = ?", userID).Find(&certs).Error; err != nil {
		return 0, err
	}
	var domains []models.Domain
	if err := database.DB.Where("user_id = ?", userID).Find(&domains).Error; err != nil {
		return 0, err
	}
	matched := 0
	counts := map[uint]int{}
	for i := range certs {
		id := matchCertificateDomain(certs[i], domains)
		if id != certs[i].MatchedDomainID {
			if err := database.DB.Model(&certs[i]).Update("matched_domain_id", id).Error; err != nil {
				return matched, err
			}
		}
		if id != 0 {
			matched++
			counts[id]++
		}
	}
	if err := database.DB.Model(&models.Domain{}).Where("user_id = ?", userID).Update("cert_count", 0).Error; err != nil {
		return matched, err
	}
	for id, n := range counts {
		if err := database.DB.Model(&models.Domain{}).Where("id = ? AND user_id = ?", id, userID).Update("cert_count", n).Error; err != nil {
			return matched, err
		}
	}
	return matched, nil
}

func matchCertificateDomain(cert models.Certificate, domains []models.Domain) uint {
	names := certificateNames(cert)
	if len(names) == 0 || len(domains) == 0 {
		return 0
	}
	exact := map[string]uint{}
	for _, domain := range domains {
		exact[normalizeCertName(domain.Name)] = domain.ID
	}
	for _, name := range names {
		if id, ok := exact[name]; ok {
			return id
		}
	}
	bestID := uint(0)
	bestScore := -1
	for _, name := range names {
		for _, domain := range domains {
			dn := normalizeCertName(domain.Name)
			score := -1
			if strings.HasSuffix(name, "."+dn) {
				score = len(dn) * 2
			} else if strings.HasSuffix(dn, "."+name) {
				score = len(name)
			}
			if score < 0 {
				continue
			}
			if score > bestScore || (score == bestScore && (bestID == 0 || domain.ID < bestID)) {
				bestScore = score
				bestID = domain.ID
			}
		}
	}
	return bestID
}

func certificateNames(cert models.Certificate) []string {
	raw := cert.Domain
	if cert.SubjectAltNames != "" {
		if raw != "" {
			raw += ","
		}
		raw += cert.SubjectAltNames
	}
	seen := map[string]bool{}
	var out []string
	for _, part := range strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || r == ';' || r == ' ' || r == '\n' || r == '\t'
	}) {
		name := normalizeCertName(part)
		if name == "" || !strings.Contains(name, ".") || seen[name] {
			continue
		}
		seen[name] = true
		out = append(out, name)
	}
	return out
}

func normalizeCertName(s string) string {
	name := strings.ToLower(strings.TrimSpace(s))
	name = strings.Trim(name, ".")
	for {
		next := strings.TrimPrefix(name, "dns:")
		next = strings.TrimPrefix(next, "*.")
		next = strings.Trim(next, ".")
		if next == name {
			return name
		}
		name = next
	}
}
