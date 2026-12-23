package handlers

import (
	"log"
	"time"

	"DomainManager/database"
	"DomainManager/models"
	"DomainManager/services"
)

func init() {
	services.SetMaintenance(runDomainMaintenance)
}

func runDomainMaintenance() {
	refreshAutoDomains()
	services.MaintainAllCertificates()
	sendDueExpiryReminders()
}

func refreshAutoDomains() {
	cutoff := time.Now().Add(-24 * time.Hour)
	var whoisDomains []models.Domain
	database.DB.Where("auto_update = ? AND (whois_updated_at IS NULL OR whois_updated_at < ?)", true, cutoff).
		Limit(20).Find(&whoisDomains)
	for i := range whoisDomains {
		now := time.Now()
		whoisDomains[i].WhoisUpdatedAt = &now
		if err := refreshWhoisForDomain(&whoisDomains[i]); err != nil {
			log.Printf("[scheduler] whois %s: %v", whoisDomains[i].Name, err)
			if saveErr := database.DB.Model(&whoisDomains[i]).Update("whois_updated_at", now).Error; saveErr != nil {
				log.Printf("[scheduler] save whois timestamp %s: %v", whoisDomains[i].Name, saveErr)
			}
			continue
		}
		if err := database.DB.Model(&whoisDomains[i]).Updates(whoisUpdateFields(&whoisDomains[i])).Error; err != nil {
			log.Printf("[scheduler] save whois %s: %v", whoisDomains[i].Name, err)
		}
	}

	var icpDomains []models.Domain
	database.DB.Where("update_icp = ? AND (icp_updated_at IS NULL OR icp_updated_at < ?)", true, cutoff).
		Limit(20).Find(&icpDomains)
	for i := range icpDomains {
		now := time.Now()
		icpDomains[i].ICPUpdatedAt = &now
		if err := refreshICPForDomain(&icpDomains[i]); err != nil {
			log.Printf("[scheduler] icp %s: %v", icpDomains[i].Name, err)
			if saveErr := database.DB.Model(&icpDomains[i]).Updates(map[string]interface{}{
				"icp_status":     icpDomains[i].ICPStatus,
				"icp_updated_at": now,
			}).Error; saveErr != nil {
				log.Printf("[scheduler] save icp timestamp %s: %v", icpDomains[i].Name, saveErr)
			}
			continue
		}
		if err := database.DB.Model(&icpDomains[i]).Updates(icpUpdateFields(&icpDomains[i])).Error; err != nil {
			log.Printf("[scheduler] save icp %s: %v", icpDomains[i].Name, err)
		}
	}
}

func sendDueExpiryReminders() {
	if services.InQuietHours(time.Now()) {
		return
	}
	cutoff := time.Now().Add(-24 * time.Hour)
	var domains []models.Domain
	database.DB.Where("expiry_reminder = ? AND "+domainExpiring7SQL+" AND (expiry_reminded_at IS NULL OR expiry_reminded_at < ?)",
		true, cutoff).Find(&domains)
	var certs []models.Certificate
	database.DB.Where(certExpiring7SQL+" AND (reminded_at IS NULL OR reminded_at < ?)", cutoff).Find(&certs)
	if len(domains) == 0 && len(certs) == 0 {
		return
	}

	type bucket struct {
		domains []models.Domain
		certs   []models.Certificate
	}
	byUser := map[uint]*bucket{}
	ensure := func(userID uint) *bucket {
		b := byUser[userID]
		if b == nil {
			b = &bucket{}
			byUser[userID] = b
		}
		return b
	}
	for _, d := range domains {
		ensure(d.UserID).domains = append(ensure(d.UserID).domains, d)
	}
	for _, cert := range certs {
		ensure(cert.UserID).certs = append(ensure(cert.UserID).certs, cert)
	}

	for userID, list := range byUser {
		var channels []models.NotificationChannel
		if err := database.DB.Where("user_id = ? AND enabled = ?", userID, true).Find(&channels).Error; err != nil {
			log.Printf("[scheduler] expiry channels for user %d: %v", userID, err)
			continue
		}
		chosen := services.SelectAlertChannels(channels)
		if len(chosen) == 0 {
			continue
		}
		notice := services.BuildExpiryNotice(list.domains, list.certs)
		if services.DeliverChannels(chosen, notice.Title, notice.Content) == 0 {
			continue
		}
		now := time.Now()
		if len(notice.DomainIDs) > 0 {
			if err := database.DB.Model(&models.Domain{}).Where("id IN ?", notice.DomainIDs).Update("expiry_reminded_at", now).Error; err != nil {
				log.Printf("[scheduler] mark domain expiry reminded: %v", err)
			}
		}
		if len(notice.CertIDs) > 0 {
			if err := database.DB.Model(&models.Certificate{}).Where("id IN ?", notice.CertIDs).Update("reminded_at", now).Error; err != nil {
				log.Printf("[scheduler] mark certificate expiry reminded: %v", err)
			}
		}
	}
}
