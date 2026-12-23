package handlers

import (
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"gorm.io/gorm"

	"DomainManager/database"
	"DomainManager/models"
	"DomainManager/services"

	"github.com/gin-gonic/gin"
)

func ListRegistrars(c *gin.Context) {
	userID := c.MustGet("user_id").(uint)

	var registrars []models.Registrar
	if err := database.DB.Where("user_id = ?", userID).Order("created_at DESC").Find(&registrars).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to list registrars"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": registrars})
}

func GetRegistrar(c *gin.Context) {
	userID := c.MustGet("user_id").(uint)
	id := c.Param("id")
	var registrar models.Registrar
	if err := database.DB.Where("id = ? AND user_id = ?", id, userID).First(&registrar).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "registrar not found"})
		return
	}
	c.JSON(http.StatusOK, registrar)
}

func CreateRegistrar(c *gin.Context) {
	userID := c.MustGet("user_id").(uint)

	var req models.RegistrarCreateRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if strings.TrimSpace(req.APIEndpoint) != "" {
		if _, err := services.ValidatePublicURL(req.APIEndpoint); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid api_endpoint: must be a public http(s) URL"})
			return
		}
	}

	registrar := models.Registrar{
		UserID:      userID,
		Name:        req.Name,
		Type:        req.Type,
		APIEndpoint: req.APIEndpoint,
		APIKey:      req.APIKey,
		APISecret:   req.APISecret,
		APIExtra:    req.APIExtra,
		ClientIP:    req.ClientIP,
		Enabled:     req.Enabled,
		SyncEnabled: req.SyncEnabled,
		UseProxy:    req.UseProxy,
	}

	// Select the bool columns so a false Enabled is stored instead of the column default.
	if err := database.DB.Select("UserID", "Name", "Type", "APIEndpoint", "APIKey", "APISecret", "APIExtra", "ClientIP", "Enabled", "SyncEnabled", "UseProxy").Create(&registrar).Error; err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "unique") {
			c.JSON(http.StatusConflict, gin.H{"error": "registrar name already exists"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to create registrar"})
		return
	}

	c.JSON(http.StatusCreated, registrar)
}

func UpdateRegistrar(c *gin.Context) {
	userID := c.MustGet("user_id").(uint)
	id := c.Param("id")
	var registrar models.Registrar
	if err := database.DB.Where("id = ? AND user_id = ?", id, userID).First(&registrar).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "registrar not found"})
		return
	}

	var req models.RegistrarUpdateRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	updates := map[string]interface{}{}
	if req.Name != "" {
		updates["name"] = req.Name
	}
	if req.Type != "" {
		updates["type"] = req.Type
	}
	if req.APIEndpoint != nil {
		if strings.TrimSpace(*req.APIEndpoint) != "" {
			if _, err := services.ValidatePublicURL(*req.APIEndpoint); err != nil {
				c.JSON(http.StatusBadRequest, gin.H{"error": "invalid api_endpoint: must be a public http(s) URL"})
				return
			}
		}
		updates["api_endpoint"] = *req.APIEndpoint
	}
	if req.APIKey != nil {
		updates["api_key"] = *req.APIKey
	}
	if req.APISecret != nil {
		updates["api_secret"] = *req.APISecret
	}
	if req.APIExtra != nil {
		updates["api_extra"] = *req.APIExtra
	}
	if req.ClientIP != nil {
		updates["client_ip"] = *req.ClientIP
	}
	if req.Enabled != nil {
		updates["enabled"] = *req.Enabled
	}
	if req.SyncEnabled != nil {
		updates["sync_enabled"] = *req.SyncEnabled
	}
	if req.UseProxy != nil {
		updates["use_proxy"] = *req.UseProxy
	}

	if err := database.DB.Model(&registrar).Updates(updates).Error; err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "unique") {
			c.JSON(http.StatusConflict, gin.H{"error": "registrar name already exists"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to update registrar"})
		return
	}
	database.DB.Where("id = ? AND user_id = ?", id, userID).First(&registrar)
	c.JSON(http.StatusOK, registrar)
}

func DeleteRegistrar(c *gin.Context) {
	userID := c.MustGet("user_id").(uint)
	id := c.Param("id")
	var registrar models.Registrar
	if err := database.DB.Where("id = ? AND user_id = ?", id, userID).First(&registrar).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "registrar not found"})
		return
	}
	// Unscoped delete so the (user_id, name) unique index is released and the
	// same registrar name can be created again afterwards.
	if err := database.DB.Unscoped().Delete(&registrar).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to delete registrar"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"message": "registrar deleted"})
}

// importOutcome reports what importOrRefreshDomain did with a candidate domain.
type importOutcome int

const (
	importCreated importOutcome = iota
	importRefreshed
	importSkipped
)

// importOrRefreshDomain creates candidate for the user when it is new, and
// otherwise refreshes WHOIS/ICP on the existing row. The registrar name always
// comes from the caller's registrar record.
func importOrRefreshDomain(userID uint, registrar models.Registrar, candidate models.Domain) importOutcome {
	normalized, err := services.ValidateDomainName(candidate.Name)
	if err != nil {
		return importSkipped
	}
	candidate.Name = normalized

	var existing models.Domain
	err = database.DB.Where("name = ? AND user_id = ?", candidate.Name, userID).First(&existing).Error
	if err == nil {
		log.Printf("domain %s already exists, refreshing WHOIS/ICP", candidate.Name)
		whoisErr := refreshWhoisForDomain(&existing)
		icpErr := refreshICPForDomain(&existing)
		existing.Registrar = registrar.Name
		now := time.Now()
		if whoisErr == nil {
			existing.WhoisUpdatedAt = &now
		}
		if icpErr == nil {
			existing.ICPUpdatedAt = &now
		}
		if err := database.DB.Save(&existing).Error; err != nil {
			log.Printf("failed to save refreshed domain %s: %v", candidate.Name, err)
			return importSkipped
		}
		return importRefreshed
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		log.Printf("failed to look up domain %s: %v", candidate.Name, err)
		return importSkipped
	}

	candidate.ID = 0
	candidate.UserID = userID
	candidate.Registrar = registrar.Name
	if candidate.Status == "" {
		candidate.Status = "active"
	}
	if err := database.DB.Create(&candidate).Error; err != nil {
		log.Printf("failed to import domain %s: %v", candidate.Name, err)
		return importSkipped
	}
	return importCreated
}

func ImportDomainsFromRegistrar(c *gin.Context) {
	userID := c.MustGet("user_id").(uint)

	var req models.ImportDomainsRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	var registrar models.Registrar
	if err := database.DB.Where("id = ? AND user_id = ?", req.RegistrarID, userID).First(&registrar).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "registrar not found"})
		return
	}

	var imported int
	var skipped int
	var refreshed int

	count := func(outcome importOutcome) {
		switch outcome {
		case importCreated:
			imported++
		case importRefreshed:
			refreshed++
		default:
			skipped++
		}
	}

	if req.Domains != "" {
		for _, line := range strings.Split(strings.TrimSpace(req.Domains), "\n") {
			domain := strings.TrimSpace(line)
			if domain == "" {
				continue
			}
			count(importOrRefreshDomain(userID, registrar, models.Domain{Name: domain}))
		}
	} else {
		log.Printf("auto-fetching domains from registrar %q (type=%q)", registrar.Name, registrar.Type)
		fetchedDomains, err := services.FetchDomainsFromRegistrar(registrar)
		if err != nil {
			log.Printf("fetch domains failed: %v", err)
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to fetch domains: " + err.Error()})
			return
		}
		log.Printf("fetched %d domains from registrar %q", len(fetchedDomains), registrar.Name)

		for _, domain := range fetchedDomains {
			count(importOrRefreshDomain(userID, registrar, domain))
		}
	}

	now := time.Now()
	database.DB.Model(&registrar).Update("last_sync_at", now)

	c.JSON(http.StatusOK, gin.H{
		"imported":  imported,
		"refreshed": refreshed,
		"skipped":   skipped,
		"message":   fmt.Sprintf("导入完成: 新增 %d 个, 刷新 %d 个, 跳过 %d 个", imported, refreshed, skipped),
	})
}

func GetRegistrarTypes(c *gin.Context) {
	types := []map[string]string{
		{"value": "aliyun", "label": "阿里云（万网）", "region": "cn"},
		{"value": "aliyun_intl", "label": "阿里云（国际）", "region": "global"},
		{"value": "tencent", "label": "腾讯云（DNSPod）", "region": "cn"},
		{"value": "tencent_intl", "label": "腾讯云（国际）", "region": "global"},
		{"value": "huawei", "label": "华为云", "region": "cn"},
		{"value": "cloudflare", "label": "Cloudflare", "region": "global"},
		{"value": "godaddy", "label": "GoDaddy", "region": "global"},
		{"value": "namecheap", "label": "Namecheap", "region": "global"},
		{"value": "namesilo", "label": "NameSilo", "region": "global"},
		{"value": "porkbun", "label": "Porkbun", "region": "global"},
		{"value": "dynadot", "label": "Dynadot", "region": "global"},
		{"value": "digitalplat", "label": "DigitalPlat（免费域名）", "region": "global"},
		{"value": "amazon", "label": "AWS Route53", "region": "global"},
		{"value": "other", "label": "其他（手动导入）", "region": "other"},
	}
	c.JSON(http.StatusOK, gin.H{"data": types})
}

func ExportRegistrars(c *gin.Context) {
	userID := c.MustGet("user_id").(uint)

	var registrars []models.Registrar
	if err := database.DB.Where("user_id = ?", userID).Order("created_at DESC").Find(&registrars).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to export registrars"})
		return
	}

	c.Header("Content-Type", "text/csv; charset=utf-8")
	c.Header("Content-Disposition", "attachment; filename=registrars_export.csv")
	// UTF-8 BOM so Excel opens Chinese headers correctly
	c.Writer.Write([]byte{0xEF, 0xBB, 0xBF})

	w := csv.NewWriter(c.Writer)
	w.Write([]string{"名称", "类型", "API端点", "APIKey", "APISecret", "额外参数", "ClientIP", "启用", "自动同步", "使用代理"})

	for _, r := range registrars {
		w.Write([]string{
			sanitizeCSVCell(r.Name),
			sanitizeCSVCell(r.Type),
			sanitizeCSVCell(r.APIEndpoint),
			sanitizeCSVCell(r.APIKey),
			sanitizeCSVCell(r.APISecret),
			sanitizeCSVCell(r.APIExtra),
			sanitizeCSVCell(r.ClientIP),
			strconv.FormatBool(r.Enabled),
			strconv.FormatBool(r.SyncEnabled),
			strconv.FormatBool(r.UseProxy),
		})
	}
	w.Flush()
}

func ImportRegistrarsCSV(c *gin.Context) {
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

	var created, updated, skipped int
	for _, row := range records[1:] {
		name := getCol(row, "名称")
		regType := getCol(row, "类型")
		if name == "" || regType == "" {
			skipped++
			continue
		}
		endpoint := getCol(row, "API端点")
		if endpoint != "" {
			if _, err := services.ValidatePublicURL(endpoint); err != nil {
				skipped++
				continue
			}
		}

		var existing models.Registrar
		result := database.DB.Where("name = ? AND user_id = ?", name, userID).First(&existing)
		if result.Error == nil {
			existing.Type = regType
			if endpoint != "" {
				existing.APIEndpoint = endpoint
			}
			if v := getCol(row, "APIKey"); v != "" {
				existing.APIKey = v
			}
			if v := getCol(row, "APISecret"); v != "" {
				existing.APISecret = v
			}
			if v := getCol(row, "额外参数"); v != "" {
				existing.APIExtra = v
			}
			if v := getCol(row, "ClientIP"); v != "" {
				existing.ClientIP = v
			}
			if v := getCol(row, "启用"); v != "" {
				existing.Enabled = v == "true" || v == "TRUE" || v == "1"
			}
			if v := getCol(row, "自动同步"); v != "" {
				existing.SyncEnabled = v == "true" || v == "TRUE" || v == "1"
			}
			if v := getCol(row, "使用代理"); v != "" {
				existing.UseProxy = v == "true" || v == "TRUE" || v == "1"
			}
			if err := database.DB.Save(&existing).Error; err != nil {
				log.Printf("failed to update registrar %s: %v", name, err)
				skipped++
				continue
			}
			updated++
		} else if !errors.Is(result.Error, gorm.ErrRecordNotFound) {
			log.Printf("failed to query registrar %s: %v", name, result.Error)
			skipped++
			continue
		} else {
			newReg := models.Registrar{
				UserID:      userID,
				Name:        name,
				Type:        regType,
				APIEndpoint: endpoint,
				APIKey:      getCol(row, "APIKey"),
				APISecret:   getCol(row, "APISecret"),
				APIExtra:    getCol(row, "额外参数"),
				ClientIP:    getCol(row, "ClientIP"),
				Enabled:     getCol(row, "启用") == "true" || getCol(row, "启用") == "TRUE" || getCol(row, "启用") == "1",
				SyncEnabled: getCol(row, "自动同步") == "true" || getCol(row, "自动同步") == "TRUE" || getCol(row, "自动同步") == "1",
				UseProxy:    getCol(row, "使用代理") == "true" || getCol(row, "使用代理") == "TRUE" || getCol(row, "使用代理") == "1",
			}
			// Select bool columns explicitly so Enabled: false is stored instead of GORM's default:true.
			if err := database.DB.Select("UserID", "Name", "Type", "APIEndpoint", "APIKey", "APISecret", "APIExtra", "ClientIP", "Enabled", "SyncEnabled", "UseProxy").Create(&newReg).Error; err != nil {
				log.Printf("failed to create registrar %s: %v", name, err)
				skipped++
				continue
			}
			created++
		}
	}

	c.JSON(http.StatusOK, gin.H{
		"created": created,
		"updated": updated,
		"skipped": skipped,
		"message": fmt.Sprintf("导入完成: 新建 %d, 更新 %d, 跳过 %d", created, updated, skipped),
	})
}
