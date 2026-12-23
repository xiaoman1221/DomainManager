package handlers

import (
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"

	"DomainManager/database"
	"DomainManager/models"
	"DomainManager/services"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

func CreateDomain(c *gin.Context) {
	userID := c.MustGet("user_id").(uint)

	var req models.DomainCreateRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	normalizedName, err := services.ValidateDomainName(req.Name)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	domain := models.Domain{
		UserID:      userID,
		Name:        normalizedName,
		Registrar:   req.Registrar,
		Nameservers: req.Nameservers,
		AutoRenew:   req.AutoRenew,
		Note:        req.Note,
		Group:       req.Group,
		Tags:        req.Tags,
		CertCount:   req.CertCount,
	}

	if req.ExpiryDate != "" {
		t, err := services.ParseLocalDate(req.ExpiryDate)
		if err != nil || t == nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid expiry_date format, use YYYY-MM-DD"})
			return
		}
		domain.ExpiryDate = t
	}

	if err := database.DB.Create(&domain).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to create domain"})
		return
	}

	c.JSON(http.StatusCreated, domain)
}

func ListDomains(c *gin.Context) {
	userID := c.MustGet("user_id").(uint)

	query := database.DB.Where("user_id = ?", userID)

	if status := c.Query("status"); status != "" {
		switch status {
		case "active":
			query = query.Where("status = ? AND "+domainNotExpiredSQL, "active")
		case "expired":
			query = query.Where("(status = ? OR "+domainPastSQL+")", "expired")
		case "expiring_30":
			query = query.Where(domainExpiring30SQL)
		case "icp_registered":
			query = query.Where("icp_status = ?", "registered")
		case "icp_not_registered":
			query = query.Where("icp_status = ? OR icp_status = ?", "not_found", "unknown")
		}
	}
	if keyword := c.Query("keyword"); keyword != "" {
		escaped := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(keyword)
		query = query.Where("name LIKE ? ESCAPE '\\'", "%"+escaped+"%")
	}

	sortBy := c.DefaultQuery("sort_by", "created_at")
	sortOrder := c.DefaultQuery("sort_order", "DESC")
	allowedSorts := map[string]bool{
		"expiry_date": true, "renewal_price": true, "created_at": true, "name": true,
	}
	if !allowedSorts[sortBy] {
		sortBy = "created_at"
	}
	if sortOrder != "ASC" && sortOrder != "DESC" {
		sortOrder = "DESC"
	}
	orderClause := fmt.Sprintf("CASE WHEN %s IS NULL THEN 1 ELSE 0 END, %s %s", sortBy, sortBy, sortOrder)

	var total int64
	if err := query.Model(&models.Domain{}).Count(&total).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to list domains"})
		return
	}

	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	pageSize, _ := strconv.Atoi(c.DefaultQuery("page_size", "20"))
	if page < 1 {
		page = 1
	}
	if pageSize < 1 || pageSize > 100 {
		pageSize = 20
	}

	var domains []models.Domain
	if err := query.Order(orderClause).
		Offset((page - 1) * pageSize).Limit(pageSize).Find(&domains).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to list domains"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"data": domains, "total": total})
}

func GetDomain(c *gin.Context) {
	userID := c.MustGet("user_id").(uint)
	id := c.Param("id")

	var domain models.Domain
	if err := database.DB.Where("id = ? AND user_id = ?", id, userID).First(&domain).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "domain not found"})
		return
	}

	c.JSON(http.StatusOK, domain)
}

func UpdateDomain(c *gin.Context) {
	userID := c.MustGet("user_id").(uint)
	id := c.Param("id")

	var domain models.Domain
	if err := database.DB.Where("id = ? AND user_id = ?", id, userID).First(&domain).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "domain not found"})
		return
	}

	var req models.DomainUpdateRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	updates := map[string]interface{}{}
	if req.Name != "" {
		updates["name"] = req.Name
	}
	if req.Registrar != nil {
		updates["registrar"] = *req.Registrar
	}
	if req.ExpiryDate != nil {
		if *req.ExpiryDate == "" {
			updates["expiry_date"] = nil
		} else {
			t, err := services.ParseLocalDate(*req.ExpiryDate)
			if err != nil || t == nil {
				c.JSON(http.StatusBadRequest, gin.H{"error": "invalid expiry_date format"})
				return
			}
			updates["expiry_date"] = *t
		}
	}
	if req.Nameservers != nil {
		updates["nameservers"] = *req.Nameservers
	}
	if req.AutoRenew != nil {
		updates["auto_renew"] = *req.AutoRenew
	}
	if req.Status != "" {
		updates["status"] = req.Status
	}
	if req.Note != nil {
		updates["note"] = *req.Note
	}
	if req.Group != nil {
		updates["group"] = *req.Group
	}
	if req.Tags != nil {
		updates["tags"] = *req.Tags
	}
	if req.CertCount != nil {
		updates["cert_count"] = *req.CertCount
	}
	if req.AutoUpdate != nil {
		updates["auto_update"] = *req.AutoUpdate
	}
	if req.UpdateICP != nil {
		updates["update_icp"] = *req.UpdateICP
	}
	if req.ExpiryReminder != nil {
		updates["expiry_reminder"] = *req.ExpiryReminder
	}
	if req.RenewalPrice != nil {
		updates["renewal_price"] = *req.RenewalPrice
	}

	if err := database.DB.Model(&domain).Updates(updates).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to update domain"})
		return
	}

	database.DB.Where("id = ?", id).First(&domain)
	c.JSON(http.StatusOK, domain)
}

func DeleteDomain(c *gin.Context) {
	userID := c.MustGet("user_id").(uint)
	id := c.Param("id")

	result := database.DB.Where("id = ? AND user_id = ?", id, userID).Delete(&models.Domain{})
	if result.Error != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to delete domain"})
		return
	}
	if result.RowsAffected == 0 {
		c.JSON(http.StatusNotFound, gin.H{"error": "domain not found"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"message": "domain deleted"})
}

func BatchDeleteDomains(c *gin.Context) {
	userID := c.MustGet("user_id").(uint)

	var req struct {
		IDs []uint `json:"ids" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if len(req.IDs) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "ids is required"})
		return
	}

	result := database.DB.Where("id IN ? AND user_id = ?", req.IDs, userID).Delete(&models.Domain{})
	if result.Error != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to delete domains"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"deleted": result.RowsAffected})
}

func BatchUpdateDomains(c *gin.Context) {
	userID := c.MustGet("user_id").(uint)

	var req struct {
		IDs    []uint `json:"ids" binding:"required"`
		Fields struct {
			Registrar      *string  `json:"registrar"`
			Status         *string  `json:"status"`
			Note           *string  `json:"note"`
			Group          *string  `json:"group"`
			Tags           *string  `json:"tags"`
			CertCount      *int     `json:"cert_count"`
			AutoRenew      *bool    `json:"auto_renew"`
			AutoUpdate     *bool    `json:"auto_update"`
			UpdateICP      *bool    `json:"update_icp"`
			ExpiryReminder *bool    `json:"expiry_reminder"`
			RenewalPrice   *float64 `json:"renewal_price"`
			Nameservers    *string  `json:"nameservers"`
		} `json:"fields" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if len(req.IDs) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "ids is required"})
		return
	}

	filtered := map[string]interface{}{}
	f := req.Fields
	if f.Registrar != nil {
		filtered["registrar"] = *f.Registrar
	}
	if f.Status != nil && *f.Status != "" {
		filtered["status"] = *f.Status
	}
	if f.Note != nil {
		filtered["note"] = *f.Note
	}
	if f.Group != nil {
		filtered["group"] = *f.Group
	}
	if f.Tags != nil {
		filtered["tags"] = *f.Tags
	}
	if f.CertCount != nil {
		filtered["cert_count"] = *f.CertCount
	}
	if f.AutoRenew != nil {
		filtered["auto_renew"] = *f.AutoRenew
	}
	if f.AutoUpdate != nil {
		filtered["auto_update"] = *f.AutoUpdate
	}
	if f.UpdateICP != nil {
		filtered["update_icp"] = *f.UpdateICP
	}
	if f.ExpiryReminder != nil {
		filtered["expiry_reminder"] = *f.ExpiryReminder
	}
	if f.RenewalPrice != nil {
		filtered["renewal_price"] = *f.RenewalPrice
	}
	if f.Nameservers != nil {
		filtered["nameservers"] = *f.Nameservers
	}
	if len(filtered) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "no allowed fields to update"})
		return
	}

	result := database.DB.Where("id IN ? AND user_id = ?", req.IDs, userID).Model(&models.Domain{}).Updates(filtered)
	if result.Error != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to batch update domains"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"updated": result.RowsAffected})
}

func GetDomainStats(c *gin.Context) {
	userID := c.MustGet("user_id").(uint)

	var total int64
	var active int64
	var expiringSoon int64

	database.DB.Model(&models.Domain{}).Where("user_id = ?", userID).Count(&total)
	database.DB.Model(&models.Domain{}).
		Where("user_id = ? AND status = ? AND "+domainNotExpiredSQL, userID, "active").
		Count(&active)

	database.DB.Model(&models.Domain{}).
		Where("user_id = ? AND "+domainExpiring30SQL, userID).
		Count(&expiringSoon)

	c.JSON(http.StatusOK, gin.H{
		"total":         total,
		"active":        active,
		"expiring_soon": expiringSoon,
	})
}

func ExportDomains(c *gin.Context) {
	userID := c.MustGet("user_id").(uint)

	var domains []models.Domain
	if err := database.DB.Where("user_id = ?", userID).Order("created_at DESC").Find(&domains).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to export domains"})
		return
	}

	c.Header("Content-Type", "text/csv; charset=utf-8")
	c.Header("Content-Disposition", "attachment; filename=domains_export.csv")
	// UTF-8 BOM so Excel opens Chinese headers correctly
	c.Writer.Write([]byte{0xEF, 0xBB, 0xBF})

	w := csv.NewWriter(c.Writer)
	w.Write([]string{"域名", "注册商", "到期时间", "分组", "标签", "备注", "自动续费", "NS服务器", "证书数量"})

	for _, d := range domains {
		expiry := ""
		if d.ExpiryDate != nil {
			expiry = d.ExpiryDate.Format("2006-01-02")
		}
		w.Write([]string{
			sanitizeCSVCell(d.Name),
			sanitizeCSVCell(d.Registrar),
			expiry,
			sanitizeCSVCell(d.Group),
			sanitizeCSVCell(d.Tags),
			sanitizeCSVCell(d.Note),
			strconv.FormatBool(d.AutoRenew),
			sanitizeCSVCell(d.Nameservers),
			strconv.Itoa(d.CertCount),
		})
	}
	w.Flush()
}

func ImportDomainsCSV(c *gin.Context) {
	userID := c.MustGet("user_id").(uint)

	file, _, err := c.Request.FormFile("file")
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "file is required"})
		return
	}
	defer file.Close()

	reader := csv.NewReader(io.LimitReader(file, maxCSVUploadBytes))
	records, err := reader.ReadAll()
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "failed to parse CSV: " + err.Error()})
		return
	}

	if len(records) < 2 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "CSV file is empty or has no data rows"})
		return
	}
	if len(records)-1 > maxCSVRows {
		c.JSON(http.StatusBadRequest, gin.H{"error": fmt.Sprintf("CSV row count exceeds limit (%d)", maxCSVRows)})
		return
	}

	colMap := newCSVColumnMap(records[0])
	getCol := colMap.get

	var imported, skipped, updated int
	for _, row := range records[1:] {
		domain, err := services.ValidateDomainName(getCol(row, "域名"))
		if err != nil {
			skipped++
			continue
		}

		var existing models.Domain
		result := database.DB.Where("name = ? AND user_id = ?", domain, userID).First(&existing)
		if result.Error == nil {
			updates := map[string]interface{}{}
			if reg := getCol(row, "注册商"); reg != "" {
				updates["registrar"] = reg
			}
			if expiry := getCol(row, "到期时间"); expiry != "" {
				if t, err := services.ParseLocalDate(expiry); err == nil && t != nil {
					updates["expiry_date"] = *t
				}
			}
			if g := getCol(row, "分组"); g != "" {
				updates["group"] = g
			}
			if t := getCol(row, "标签"); t != "" {
				updates["tags"] = t
			}
			if n := getCol(row, "备注"); n != "" {
				updates["note"] = n
			}
			if ar := getCol(row, "自动续费"); ar != "" {
				updates["auto_renew"] = ar == "true" || ar == "TRUE" || ar == "1"
			}
			if ns := getCol(row, "NS服务器"); ns != "" {
				updates["nameservers"] = ns
			}
			if cc := getCol(row, "证书数量"); cc != "" {
				if v, err := strconv.Atoi(cc); err == nil {
					updates["cert_count"] = v
				}
			}
			if len(updates) == 0 {
				skipped++
				continue
			}
			if err := database.DB.Model(&existing).Updates(updates).Error; err != nil {
				skipped++
				continue
			}
			updated++
		} else if !errors.Is(result.Error, gorm.ErrRecordNotFound) {
			skipped++
			continue
		} else {
			newDomain := models.Domain{
				UserID:      userID,
				Name:        domain,
				Registrar:   getCol(row, "注册商"),
				Status:      "active",
				Note:        getCol(row, "备注"),
				Group:       getCol(row, "分组"),
				Tags:        getCol(row, "标签"),
				Nameservers: getCol(row, "NS服务器"),
			}
			if expiry := getCol(row, "到期时间"); expiry != "" {
				if t, err := services.ParseLocalDate(expiry); err == nil && t != nil {
					newDomain.ExpiryDate = t
				}
			}
			if ar := getCol(row, "自动续费"); ar == "true" || ar == "TRUE" || ar == "1" {
				newDomain.AutoRenew = true
			}
			if cc := getCol(row, "证书数量"); cc != "" {
				if v, err := strconv.Atoi(cc); err == nil {
					newDomain.CertCount = v
				}
			}
			if err := database.DB.Create(&newDomain).Error; err != nil {
				skipped++
				continue
			}
			imported++
		}
	}

	c.JSON(http.StatusOK, gin.H{
		"imported": imported,
		"updated":  updated,
		"skipped":  skipped,
		"message":  fmt.Sprintf("导入完成: 新增 %d, 更新 %d, 跳过 %d", imported, updated, skipped),
	})
}
