package handlers

import (
	"log"
	"net/http"
	"time"

	"DomainManager/database"
	"DomainManager/models"
	"DomainManager/services"

	"github.com/gin-gonic/gin"
)

func ListNotificationChannels(c *gin.Context) {
	userID := c.MustGet("user_id").(uint)

	var channels []models.NotificationChannel
	if err := database.DB.Where("user_id = ?", userID).Order("created_at DESC").Find(&channels).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to list channels"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"data": channels})
}

func isValidNotificationType(t string) bool {
	switch t {
	case "bark", "telegram", "email", "webhook":
		return true
	}
	return false
}

func CreateNotificationChannel(c *gin.Context) {
	userID := c.MustGet("user_id").(uint)

	var req models.NotificationChannelCreateRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if !isValidNotificationType(req.Type) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "unsupported notification type: " + req.Type})
		return
	}

	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}

	channel := models.NotificationChannel{
		UserID:  userID,
		Name:    req.Name,
		Type:    req.Type,
		Enabled: enabled,
		Config:  req.Config,
	}

	// Select Enabled explicitly so false is persisted instead of GORM's default:true.
	if err := database.DB.Select("UserID", "Name", "Type", "Enabled", "Config").Create(&channel).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to create channel"})
		return
	}

	c.JSON(http.StatusCreated, channel)
}

func UpdateNotificationChannel(c *gin.Context) {
	userID := c.MustGet("user_id").(uint)
	id := c.Param("id")

	var channel models.NotificationChannel
	if err := database.DB.Where("id = ? AND user_id = ?", id, userID).First(&channel).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "channel not found"})
		return
	}

	var req models.NotificationChannelUpdateRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	if req.Name != "" {
		channel.Name = req.Name
	}
	if req.Type != "" {
		if !isValidNotificationType(req.Type) {
			c.JSON(http.StatusBadRequest, gin.H{"error": "unsupported notification type: " + req.Type})
			return
		}
		channel.Type = req.Type
	}
	if req.Config != "" {
		channel.Config = req.Config
	}
	if req.Enabled != nil {
		channel.Enabled = *req.Enabled
	}

	if err := database.DB.Save(&channel).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to update channel"})
		return
	}

	c.JSON(http.StatusOK, channel)
}

func DeleteNotificationChannel(c *gin.Context) {
	userID := c.MustGet("user_id").(uint)
	id := c.Param("id")

	result := database.DB.Where("id = ? AND user_id = ?", id, userID).Delete(&models.NotificationChannel{})
	if result.Error != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to delete channel"})
		return
	}
	if result.RowsAffected == 0 {
		c.JSON(http.StatusNotFound, gin.H{"error": "channel not found"})
		return
	}
	database.DB.Where("channel_id = ?", id).Delete(&models.NotificationLog{})

	c.JSON(http.StatusOK, gin.H{"message": "deleted"})
}

func TestNotificationChannel(c *gin.Context) {
	userID := c.MustGet("user_id").(uint)
	id := c.Param("id")

	var channel models.NotificationChannel
	if err := database.DB.Where("id = ? AND user_id = ?", id, userID).First(&channel).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "channel not found"})
		return
	}

	var req models.NotificationTestRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	var userEmail string
	if channel.Type == "email" {
		var user models.User
		if err := database.DB.First(&user, userID).Error; err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to load user"})
			return
		}
		userEmail = user.Email
		if _, err := services.RestrictGlobalSMTPTest(channel.Config, userEmail); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
	}

	svc := services.NewNotificationService()
	err := svc.SendChannelWithPolicy(channel.Type, channel.Config, req.Title, req.Content, userEmail, true)

	logEntry := models.NotificationLog{
		ChannelID: channel.ID,
		Title:     req.Title,
		Content:   req.Content,
		Status:    "success",
	}
	if err != nil {
		logEntry.Status = "failed"
		logEntry.Error = services.SanitizeNotificationError(err)
	}
	database.DB.Create(&logEntry)

	if err != nil {
		log.Printf("notification test failed: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "test failed"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"message": "test sent successfully"})
}

func ListNotificationLogs(c *gin.Context) {
	userID := c.MustGet("user_id").(uint)
	channelID := c.Query("channel_id")

	var logs []models.NotificationLog
	query := database.DB.Joins("JOIN notification_channels ON notification_logs.channel_id = notification_channels.id").
		Where("notification_channels.user_id = ?", userID)

	if channelID != "" {
		query = query.Where("notification_logs.channel_id = ?", channelID)
	}

	if err := query.Order("notification_logs.created_at DESC").Limit(100).Find(&logs).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to list logs"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"data": logs})
}

func ToggleNotificationChannel(c *gin.Context) {
	userID := c.MustGet("user_id").(uint)
	id := c.Param("id")

	var channel models.NotificationChannel
	if err := database.DB.Where("id = ? AND user_id = ?", id, userID).First(&channel).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "channel not found"})
		return
	}

	channel.Enabled = !channel.Enabled
	if err := database.DB.Save(&channel).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to toggle channel"})
		return
	}

	c.JSON(http.StatusOK, channel)
}

func GetNotificationTypes(c *gin.Context) {
	types := []map[string]string{
		{"value": "bark", "label": "Bark", "description": "iOS 推送通知"},
		{"value": "telegram", "label": "Telegram Bot", "description": "Telegram 机器人推送"},
		{"value": "email", "label": "邮件", "description": "SMTP 邮件通知"},
		{"value": "webhook", "label": "Webhook", "description": "自定义 Webhook 推送"},
	}
	c.JSON(http.StatusOK, gin.H{"data": types})
}

func SendDomainExpiryNotifications(c *gin.Context) {
	userID := c.MustGet("user_id").(uint)

	var channels []models.NotificationChannel
	if err := database.DB.Where("user_id = ? AND enabled = ?", userID, true).Find(&channels).Error; err != nil || len(channels) == 0 {
		c.JSON(http.StatusOK, gin.H{"message": "no enabled channels"})
		return
	}
	chosen := services.SelectAlertChannels(channels)
	if len(chosen) == 0 {
		c.JSON(http.StatusOK, gin.H{"message": "no enabled channels"})
		return
	}

	var domains []models.Domain
	database.DB.Where("user_id = ? AND expiry_reminder = ? AND "+domainExpiring7SQL, userID, true).Find(&domains)
	var certs []models.Certificate
	database.DB.Where("user_id = ? AND "+certExpiring7SQL, userID).Find(&certs)
	if len(domains) == 0 && len(certs) == 0 {
		c.JSON(http.StatusOK, gin.H{"message": "no expiring domains"})
		return
	}

	notice := services.BuildExpiryNotice(domains, certs)
	sent := services.DeliverChannels(chosen, notice.Title, notice.Content)
	if sent > 0 {
		now := time.Now()
		if len(notice.DomainIDs) > 0 {
			database.DB.Model(&models.Domain{}).Where("id IN ?", notice.DomainIDs).Update("expiry_reminded_at", now)
		}
		if len(notice.CertIDs) > 0 {
			database.DB.Model(&models.Certificate{}).Where("id IN ?", notice.CertIDs).Update("reminded_at", now)
		}
	}

	c.JSON(http.StatusOK, gin.H{"message": "notifications sent", "sent": sent, "total": len(chosen)})
}
