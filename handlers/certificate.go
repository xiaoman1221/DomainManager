package handlers

import (
	"DomainManager/database"
	"DomainManager/models"
	"DomainManager/services"
	"encoding/json"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
)

func ListCertificates(c *gin.Context) {
	userID := c.MustGet("user_id").(uint)

	var certs []models.Certificate
	query := database.DB.Where("user_id = ?", userID)

	if keyword := c.Query("keyword"); keyword != "" {
		escaped := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(keyword)
		query = query.Where("domain LIKE ? ESCAPE '\\' OR issuer LIKE ? ESCAPE '\\'", "%"+escaped+"%", "%"+escaped+"%")
	}
	if status := c.Query("status"); status != "" {
		switch status {
		case "active":
			query = query.Where("status = ? AND "+certNotExpiredSQL, "active")
		case "expired":
			query = query.Where("(status = ? OR "+certPastSQL+")", "expired")
		case "expiring_30":
			query = query.Where(certExpiring30SQL)
		}
	}

	if err := query.Order("not_after IS NULL, not_after ASC").Find(&certs).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to list certificates"})
		return
	}
	fillMatchedDomainNames(userID, certs)

	c.JSON(http.StatusOK, gin.H{"data": certs, "total": len(certs)})
}

func fillMatchedDomainNames(userID uint, certs []models.Certificate) {
	ids := make([]uint, 0, len(certs))
	seen := map[uint]bool{}
	for _, cert := range certs {
		if cert.MatchedDomainID == 0 || seen[cert.MatchedDomainID] {
			continue
		}
		seen[cert.MatchedDomainID] = true
		ids = append(ids, cert.MatchedDomainID)
	}
	if len(ids) == 0 {
		return
	}
	var domains []models.Domain
	database.DB.Where("user_id = ? AND id IN ?", userID, ids).Find(&domains)
	names := map[uint]string{}
	for _, domain := range domains {
		names[domain.ID] = domain.Name
	}
	for i := range certs {
		certs[i].MatchedDomainName = names[certs[i].MatchedDomainID]
	}
}

func MaintainCertificates(c *gin.Context) {
	userID := c.MustGet("user_id").(uint)
	var user models.User
	if err := database.DB.First(&user, userID).Error; err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "invalid user"})
		return
	}
	result, err := services.MaintainUserCertificates(userID, user.RoleGroup == "admin")
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "certificate maintenance failed"})
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"message":   "maintained",
		"refreshed": result.Refreshed,
		"matched":   result.Matched,
		"removed":   result.Removed,
		"synced":    result.Synced,
	})
}

func GetCertificate(c *gin.Context) {
	userID := c.MustGet("user_id").(uint)
	id := c.Param("id")

	var cert models.Certificate
	if err := database.DB.Where("id = ? AND user_id = ?", id, userID).First(&cert).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "certificate not found"})
		return
	}

	c.JSON(http.StatusOK, cert)
}

func CreateCertificate(c *gin.Context) {
	userID := c.MustGet("user_id").(uint)

	var req models.CertificateCreateRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	cert := models.Certificate{
		UserID:          userID,
		Domain:          req.Domain,
		CertimateID:     req.CertimateID,
		Issuer:          req.Issuer,
		SerialNumber:    "",
		SubjectAltNames: req.SubjectAltNames,
		KeyAlgorithm:    req.KeyAlgorithm,
		Source:          req.Source,
		Certificate:     req.Certificate,
		PrivateKey:      req.PrivateKey,
		Note:            req.Note,
		Status:          "active",
	}

	if req.NotBefore != "" {
		t, err := services.ParseLocalDate(req.NotBefore)
		if err != nil || t == nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid not_before format, use YYYY-MM-DD"})
			return
		}
		cert.NotBefore = t
	}
	if req.NotAfter != "" {
		t, err := services.ParseLocalDate(req.NotAfter)
		if err != nil || t == nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid not_after format, use YYYY-MM-DD"})
			return
		}
		cert.NotAfter = t
		if services.CalendarBeforeToday(*t) {
			cert.IsExpired = true
			cert.Status = "expired"
		}
	}

	if err := database.DB.Create(&cert).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to create certificate"})
		return
	}

	c.JSON(http.StatusCreated, cert)
}

func UpdateCertificate(c *gin.Context) {
	userID := c.MustGet("user_id").(uint)
	id := c.Param("id")

	var cert models.Certificate
	if err := database.DB.Where("id = ? AND user_id = ?", id, userID).First(&cert).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "certificate not found"})
		return
	}

	var req models.CertificateUpdateRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	if req.Domain != "" {
		cert.Domain = req.Domain
	}
	if req.Issuer != nil {
		cert.Issuer = *req.Issuer
	}
	if req.SubjectAltNames != nil {
		cert.SubjectAltNames = *req.SubjectAltNames
	}
	if req.KeyAlgorithm != nil {
		cert.KeyAlgorithm = *req.KeyAlgorithm
	}
	if req.Source != "" {
		cert.Source = req.Source
	}
	if req.Certificate != nil {
		cert.Certificate = *req.Certificate
	}
	if req.PrivateKey != nil {
		cert.PrivateKey = *req.PrivateKey
	}
	if req.Note != nil {
		cert.Note = *req.Note
	}
	if req.Status != "" {
		cert.Status = req.Status
	}
	if req.NotBefore != nil {
		if strings.TrimSpace(*req.NotBefore) == "" {
			cert.NotBefore = nil
		} else {
			t, err := services.ParseLocalDate(*req.NotBefore)
			if err != nil || t == nil {
				c.JSON(http.StatusBadRequest, gin.H{"error": "invalid not_before format, use YYYY-MM-DD"})
				return
			}
			cert.NotBefore = t
		}
	}
	if req.NotAfter != nil {
		if strings.TrimSpace(*req.NotAfter) == "" {
			cert.NotAfter = nil
			cert.IsExpired = false
			if cert.Status == "expired" {
				cert.Status = "active"
			}
		} else {
			t, err := services.ParseLocalDate(*req.NotAfter)
			if err != nil || t == nil {
				c.JSON(http.StatusBadRequest, gin.H{"error": "invalid not_after format, use YYYY-MM-DD"})
				return
			}
			cert.NotAfter = t
			cert.IsExpired = services.CalendarBeforeToday(*t)
			if cert.IsExpired {
				cert.Status = "expired"
			} else if cert.Status == "expired" || cert.Status == "" {
				cert.Status = "active"
			}
		}
	}

	if err := database.DB.Save(&cert).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to update certificate"})
		return
	}

	c.JSON(http.StatusOK, cert)
}

func DeleteCertificate(c *gin.Context) {
	userID := c.MustGet("user_id").(uint)
	id := c.Param("id")

	res := database.DB.Where("id = ? AND user_id = ?", id, userID).Delete(&models.Certificate{})
	if res.Error != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to delete certificate"})
		return
	}
	if res.RowsAffected == 0 {
		c.JSON(http.StatusNotFound, gin.H{"error": "certificate not found"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"message": "deleted"})
}

func SyncCertimateCertificates(c *gin.Context) {
	userID := c.MustGet("user_id").(uint)

	var setting models.SystemSetting
	if err := database.DB.Where("`key` = ?", "certimate_config").First(&setting).Error; err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Certimate not configured"})
		return
	}

	var config models.CertimateConfig
	if err := json.Unmarshal([]byte(setting.Value), &config); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid Certimate config"})
		return
	}

	svc := services.NewCertimateService(config)
	total, err := svc.SyncCertificates(userID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "sync failed: " + err.Error()})
		return
	}
	if _, err := services.MaintainUserCertificates(userID, false); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "sync saved, but certificate maintenance failed"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"message": "sync completed", "total": total})
}

func GetCertimateConfig(c *gin.Context) {
	var setting models.SystemSetting
	if err := database.DB.Where("`key` = ?", "certimate_config").First(&setting).Error; err != nil {
		c.JSON(http.StatusOK, gin.H{"url": "", "username": "", "configured": false})
		return
	}

	var config models.CertimateConfig
	if err := json.Unmarshal([]byte(setting.Value), &config); err != nil {
		c.JSON(http.StatusOK, gin.H{"url": "", "username": "", "configured": false})
		return
	}

	// The password is write-only; it is never echoed back to the client.
	c.JSON(http.StatusOK, gin.H{"url": config.URL, "username": config.Username, "configured": true})
}

func SaveCertimateConfig(c *gin.Context) {
	var req models.CertimateConfigRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	config := models.CertimateConfig{URL: req.URL, Username: req.Username, Password: req.Password}
	jsonData, err := json.Marshal(config)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to encode config"})
		return
	}

	if err := upsertSetting(database.DB, "certimate_config", string(jsonData)); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to save config"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"message": "saved"})
}

func GetCertificateStats(c *gin.Context) {
	userID := c.MustGet("user_id").(uint)

	var total, active, expired, expiringSoon int64

	database.DB.Model(&models.Certificate{}).Where("user_id = ?", userID).Count(&total)
	database.DB.Model(&models.Certificate{}).Where("user_id = ? AND status = ? AND "+certNotExpiredSQL, userID, "active").Count(&active)
	database.DB.Model(&models.Certificate{}).Where("user_id = ? AND (status = ? OR "+certPastSQL+")", userID, "expired").Count(&expired)

	database.DB.Model(&models.Certificate{}).Where("user_id = ? AND "+certExpiring30SQL, userID).Count(&expiringSoon)

	c.JSON(http.StatusOK, gin.H{
		"total":         total,
		"active":        active,
		"expired":       expired,
		"expiring_soon": expiringSoon,
	})
}
