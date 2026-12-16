package handlers

import (
	"fmt"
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
	sendDueExpiryReminders()
}

func refreshAutoDomains() {
	cutoff := time.Now().Add(-24 * time.Hour)
	var whoisDomains []models.Domain
	database.DB.Where("auto_update = ? AND (whois_updated_at IS NULL OR whois_updated_at < ?)", true, cutoff).
		Limit(20).Find(&whoisDomains)
	for i := range whoisDomains {
		if err := refreshWhoisForDomain(&whoisDomains[i]); err != nil {
			log.Printf("[scheduler] whois %s: %v", whoisDomains[i].Name, err)
		}
		now := time.Now()
		whoisDomains[i].WhoisUpdatedAt = &now
		if err := database.DB.Save(&whoisDomains[i]).Error; err != nil {
			log.Printf("[scheduler] save whois %s: %v", whoisDomains[i].Name, err)
		}
	}

	var icpDomains []models.Domain
	database.DB.Where("update_icp = ? AND (icp_updated_at IS NULL OR icp_updated_at < ?)", true, cutoff).
		Limit(20).Find(&icpDomains)
	for i := range icpDomains {
		if err := refreshICPForDomain(&icpDomains[i]); err != nil {
			log.Printf("[scheduler] icp %s: %v", icpDomains[i].Name, err)
		}
		now := time.Now()
		icpDomains[i].ICPUpdatedAt = &now
		if err := database.DB.Save(&icpDomains[i]).Error; err != nil {
			log.Printf("[scheduler] save icp %s: %v", icpDomains[i].Name, err)
		}
	}
}

func sendDueExpiryReminders() {
	var domains []models.Domain
	database.DB.Where("expiry_reminder = ? AND "+domainExpiring7SQL+" AND (expiry_reminded_at IS NULL OR expiry_reminded_at < ?)",
		true, time.Now().Add(-24*time.Hour)).Find(&domains)
	if len(domains) == 0 {
		return
	}
	byUser := map[uint][]models.Domain{}
	for _, d := range domains {
		byUser[d.UserID] = append(byUser[d.UserID], d)
	}
	svc := services.NewNotificationService()
	for userID, list := range byUser {
		var channels []models.NotificationChannel
		if err := database.DB.Where("user_id = ? AND enabled = ?", userID, true).Find(&channels).Error; err != nil || len(channels) == 0 {
			continue
		}
		content := "以下域名将在7天内到期：\n"
		ids := make([]uint, 0, len(list))
		for _, d := range list {
			expiry := ""
			if d.ExpiryDate != nil {
				expiry = d.ExpiryDate.In(time.Local).Format("2006-01-02")
			}
			content += fmt.Sprintf("- %s (到期: %s)\n", d.Name, expiry)
			ids = append(ids, d.ID)
		}
		sent := 0
		for _, ch := range channels {
			cfg := services.ApplyGlobalSMTPDefaults(ch.Type, ch.Config)
			if err := svc.SendByType(ch.Type, cfg, "域名到期提醒", content); err != nil {
				log.Printf("[scheduler] expiry notify channel %d: %v", ch.ID, err)
				continue
			}
			sent++
		}
		if sent == 0 {
			continue
		}
		now := time.Now()
		if err := database.DB.Model(&models.Domain{}).Where("id IN ?", ids).Update("expiry_reminded_at", now).Error; err != nil {
			log.Printf("[scheduler] mark expiry reminded: %v", err)
		}
	}
}
