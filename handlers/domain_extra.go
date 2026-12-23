package handlers

import (
	"log"
	"net/http"
	"sync"
	"time"

	"DomainManager/database"
	"DomainManager/models"
	"DomainManager/services"

	"github.com/gin-gonic/gin"
)

func QueryWhois(c *gin.Context) {
	rawDomain := c.Query("domain")
	if rawDomain == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "domain parameter is required"})
		return
	}
	domain, err := services.ValidateDomainName(rawDomain)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	userID := c.MustGet("user_id").(uint)
	var saved models.Domain
	target := &models.Domain{Name: domain, UserID: userID}
	if database.DB.Where("user_id = ? AND name = ?", userID, domain).First(&saved).Error == nil {
		target = &saved
	}
	info, err := queryDomainWhois(target)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, info)
}

func QueryICP(c *gin.Context) {
	rawDomain := c.Query("domain")
	if rawDomain == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "domain parameter is required"})
		return
	}
	domain, err := services.ValidateDomainName(rawDomain)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	info, err := services.QueryICP(domain)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, info)
}

func whoisUpdateFields(domain *models.Domain) map[string]interface{} {
	return map[string]interface{}{
		"registrar_whois":    domain.RegistrarWhois,
		"registrar_url":      domain.RegistrarURL,
		"whois_server":       domain.WhoisServer,
		"creation_date":      domain.CreationDate,
		"updated_date":       domain.UpdatedDate,
		"expiry_date":        domain.ExpiryDate,
		"registrant_name":    domain.RegistrantName,
		"registrant_org":     domain.RegistrantOrg,
		"registrant_email":   domain.RegistrantEmail,
		"registrant_phone":   domain.RegistrantPhone,
		"registrant_country": domain.RegistrantCountry,
		"nameservers":        domain.Nameservers,
		"dnssec":             domain.DNSSEC,
		"whois_status":       domain.WhoisStatus,
		"whois_raw":          domain.WhoisRaw,
		"whois_updated_at":   domain.WhoisUpdatedAt,
	}
}

func icpUpdateFields(domain *models.Domain) map[string]interface{} {
	return map[string]interface{}{
		"icp_status":        domain.ICPStatus,
		"icp_number":        domain.ICPNumber,
		"icp_owner_name":    domain.ICPOwnerName,
		"icp_owner_type":    domain.ICPOwnerType,
		"icp_verify_status": domain.ICPVerifyStatus,
		"icp_filing_date":   domain.ICPFilingDate,
		"icp_service_name":  domain.ICPServiceName,
		"icp_service_url":   domain.ICPServiceURL,
		"icp_updated_at":    domain.ICPUpdatedAt,
	}
}

func RefreshDomainInfo(c *gin.Context) {
	userID := c.MustGet("user_id").(uint)
	id := c.Param("id")

	var domain models.Domain
	if err := database.DB.Where("id = ? AND user_id = ?", id, userID).First(&domain).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "domain not found"})
		return
	}

	log.Printf("refreshing WHOIS+ICP for domain %q (id=%d)", domain.Name, domain.ID)

	whoisErr := refreshWhoisForDomain(&domain)
	icpErr := refreshICPForDomain(&domain)

	updates := map[string]interface{}{}
	now := time.Now()
	if whoisErr == nil {
		domain.WhoisUpdatedAt = &now
		for k, v := range whoisUpdateFields(&domain) {
			updates[k] = v
		}
	}
	if icpErr == nil {
		domain.ICPUpdatedAt = &now
		for k, v := range icpUpdateFields(&domain) {
			updates[k] = v
		}
	} else {
		updates["icp_status"] = domain.ICPStatus
	}
	if len(updates) > 0 {
		if err := database.DB.Model(&domain).Updates(updates).Error; err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to save refreshed domain"})
			return
		}
		database.DB.Where("id = ? AND user_id = ?", id, userID).First(&domain)
	}

	resp := gin.H{
		"message": "refresh completed",
		"domain":  domain,
	}
	if whoisErr != nil {
		resp["whois_error"] = whoisErr.Error()
	}
	if icpErr != nil {
		resp["icp_error"] = icpErr.Error()
	}

	c.JSON(http.StatusOK, resp)
}

func refreshWhoisForDomain(domain *models.Domain) error {
	info, err := queryDomainWhois(domain)
	if err != nil {
		log.Printf("WHOIS query failed for %s: %v", domain.Name, err)
		return err
	}

	if info.Registrar != "" {
		domain.RegistrarWhois = info.Registrar
	}
	if info.RegistrarURL != "" {
		domain.RegistrarURL = info.RegistrarURL
	}
	if info.WhoisServer != "" {
		domain.WhoisServer = info.WhoisServer
	}
	if info.CreationDate != nil {
		domain.CreationDate = info.CreationDate
	}
	if info.UpdatedDate != nil {
		domain.UpdatedDate = info.UpdatedDate
	}
	if info.ExpiryDate != nil {
		domain.ExpiryDate = info.ExpiryDate
	}
	if info.RegistrantName != "" {
		domain.RegistrantName = info.RegistrantName
	}
	if info.RegistrantOrg != "" {
		domain.RegistrantOrg = info.RegistrantOrg
	}
	if info.RegistrantEmail != "" {
		domain.RegistrantEmail = info.RegistrantEmail
	}
	if info.RegistrantPhone != "" {
		domain.RegistrantPhone = info.RegistrantPhone
	}
	if info.RegistrantCountry != "" {
		domain.RegistrantCountry = info.RegistrantCountry
	}
	if info.Nameservers != "" {
		domain.Nameservers = info.Nameservers
	}
	if info.DNSSEC != "" {
		domain.DNSSEC = info.DNSSEC
	}
	if info.Status != "" {
		domain.WhoisStatus = info.Status
	}
	domain.WhoisRaw = info.RawText

	log.Printf("WHOIS updated for %s: registrar=%s, expiry=%v", domain.Name, domain.RegistrarWhois, domain.ExpiryDate)
	return nil
}

// queryDomainWhois returns WHOIS info for a domain. For *.pp.ua free domains it
// prefers the UANIC whois server (dig.ua). For DigitalPlat domains (matched by
// suffix or by registrar type) it prefers the DigitalPlat WHOIS service. Both
// fall back to the default WHOIS API on failure.
func queryDomainWhois(domain *models.Domain) (*services.WhoisInfo, error) {
	if services.IsPPUADomain(domain.Name) {
		info, err := services.QueryUaWhois(domain.Name)
		if err == nil {
			return info, nil
		}
		log.Printf("UANIC WHOIS failed for %s, falling back to default WHOIS: %v", domain.Name, err)
		return services.QueryWhois(domain.Name)
	}

	useDigitalPlat := services.IsDigitalPlatDomain(domain.Name)
	if !useDigitalPlat && domain.Registrar != "" {
		if registrar := lookupRegistrar(domain.Registrar, domain.UserID); registrar != nil && registrar.Type == "digitalplat" {
			useDigitalPlat = true
		}
	}
	if useDigitalPlat {
		info, err := services.QueryDigitalPlatWhois(domain.Name)
		if err == nil {
			return info, nil
		}
		log.Printf("DigitalPlat WHOIS failed for %s, falling back to default WHOIS: %v", domain.Name, err)
	}
	return services.QueryWhois(domain.Name)
}

func refreshICPForDomain(domain *models.Domain) error {
	info, err := services.QueryICP(domain.Name)
	if err != nil {
		log.Printf("ICP query failed for %s: %v", domain.Name, err)
		// Preserve an already-known status (such as "registered") across
		// transient ICP API outages.
		if domain.ICPStatus == "" || domain.ICPStatus == "unknown" {
			domain.ICPStatus = "failed"
		}
		return err
	}

	if info.VerifyStatus == "未备案" {
		domain.ICPStatus = "not_found"
		domain.ICPNumber = ""
		domain.ICPOwnerName = ""
		domain.ICPOwnerType = ""
		domain.ICPVerifyStatus = ""
		domain.ICPFilingDate = nil
		domain.ICPServiceName = ""
		domain.ICPServiceURL = ""
	} else {
		domain.ICPStatus = "registered"
		if info.ICPNumber != "" {
			domain.ICPNumber = info.ICPNumber
		}
		if info.OwnerName != "" {
			domain.ICPOwnerName = info.OwnerName
		}
		if info.OwnerType != "" {
			domain.ICPOwnerType = info.OwnerType
		}
		if info.VerifyStatus != "" {
			domain.ICPVerifyStatus = info.VerifyStatus
		}
		if info.FilingDate != nil {
			domain.ICPFilingDate = info.FilingDate
		}
		if info.ServiceName != "" {
			domain.ICPServiceName = info.ServiceName
		}
		if info.ServiceURL != "" {
			domain.ICPServiceURL = info.ServiceURL
		}
	}

	log.Printf("ICP updated for %s: status=%s, number=%s", domain.Name, domain.ICPStatus, domain.ICPNumber)
	return nil
}

// resolveRenewalPrice queries the registrar API first and falls back to the
// built-in reference price table. It returns the price (0 when unavailable),
// its source ("registrar"/"fallback") and a user-facing error message.
func resolveRenewalPrice(domainName string, registrar *models.Registrar) (float64, string, string) {
	if services.IsFreePublicSuffixDomain(domainName) {
		return 0, "free", ""
	}
	if registrar != nil {
		result, err := services.QueryRenewalPrice(domainName, *registrar)
		if err == nil && result.Error == "" && result.Price > 0 {
			return result.Price, result.Source, ""
		}
		if result != nil {
			log.Printf("registrar price query failed for %s: %v (error: %s)", domainName, err, result.Error)
		} else {
			log.Printf("registrar price query failed for %s: %v", domainName, err)
		}
	}
	if price := services.LowestFallbackRenewPrice(services.DomainTLD(domainName)); price > 0 {
		return price, "fallback", ""
	}
	return 0, "", "no price data available"
}

// lookupRegistrar returns the current user's registrar with the given name.
func lookupRegistrar(name string, userID uint) *models.Registrar {
	if name == "" {
		return nil
	}
	var registrar models.Registrar
	if err := database.DB.Where("name = ? AND user_id = ?", name, userID).First(&registrar).Error; err != nil {
		return nil
	}
	return &registrar
}

func QueryRenewalPrice(c *gin.Context) {
	userID := c.MustGet("user_id").(uint)
	id := c.Param("id")

	var domain models.Domain
	if err := database.DB.Where("id = ? AND user_id = ?", id, userID).First(&domain).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "domain not found"})
		return
	}

	price, source, errMsg := resolveRenewalPrice(domain.Name, lookupRegistrar(domain.Registrar, userID))
	if source == "free" {
		if err := database.DB.Model(&domain).Updates(map[string]interface{}{
			"renewal_price": 0,
			"price_source":  "free",
		}).Error; err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to save renewal price"})
			return
		}
		c.JSON(http.StatusOK, &services.RenewalPriceResult{
			Domain:   domain.Name,
			Price:    0,
			Currency: "CNY",
			Source:   "free",
		})
		return
	}
	if price <= 0 {
		c.JSON(http.StatusOK, &services.RenewalPriceResult{
			Domain: domain.Name,
			Error:  errMsg,
		})
		return
	}

	if err := database.DB.Model(&domain).Updates(map[string]interface{}{
		"renewal_price": price,
		"price_source":  source,
	}).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to save renewal price"})
		return
	}

	c.JSON(http.StatusOK, &services.RenewalPriceResult{
		Domain:   domain.Name,
		Price:    price,
		Currency: "CNY",
		Source:   source,
	})
}

func BatchQueryRenewalPrice(c *gin.Context) {
	userID := c.MustGet("user_id").(uint)

	var req struct {
		IDs []uint `json:"ids"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if len(req.IDs) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "ids is required"})
		return
	}
	if len(req.IDs) > 200 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "too many domains, max 200"})
		return
	}

	var domains []models.Domain
	if err := database.DB.Where("id IN ? AND user_id = ?", req.IDs, userID).Find(&domains).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to query domains"})
		return
	}

	// Cache registrar lookups
	registrarCache := make(map[string]models.Registrar)
	var cacheMu sync.Mutex
	// Serialize SQLite writes from the worker goroutines.
	var writeMu sync.Mutex

	type result struct {
		ID     uint    `json:"id"`
		Name   string  `json:"name"`
		Price  float64 `json:"price"`
		Source string  `json:"source"`
		Error  string  `json:"error,omitempty"`
	}

	results := make([]result, len(domains))
	var wg sync.WaitGroup
	sem := make(chan struct{}, 8) // max 8 concurrent

	for i, d := range domains {
		wg.Add(1)
		go func(idx int, dom models.Domain) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()

			r := result{ID: dom.ID, Name: dom.Name}

			// Look up (and cache) the registrar owning this domain.
			cacheMu.Lock()
			reg, cached := registrarCache[dom.Registrar]
			if !cached {
				if found := lookupRegistrar(dom.Registrar, userID); found != nil {
					reg = *found
					registrarCache[dom.Registrar] = reg
					cached = true
				}
			}
			cacheMu.Unlock()

			var registrar *models.Registrar
			if cached {
				registrar = &reg
			}

			price, source, errMsg := resolveRenewalPrice(dom.Name, registrar)
			if source == "free" {
				r.Price = 0
				r.Source = "free"
				writeMu.Lock()
				database.DB.Model(&dom).Updates(map[string]interface{}{
					"renewal_price": 0,
					"price_source":  "free",
				})
				writeMu.Unlock()
			} else if price <= 0 {
				r.Error = errMsg
			} else {
				r.Price = price
				r.Source = source
				writeMu.Lock()
				database.DB.Model(&dom).Updates(map[string]interface{}{
					"renewal_price": price,
					"price_source":  source,
				})
				writeMu.Unlock()
			}
			results[idx] = r
		}(i, d)
	}

	wg.Wait()

	c.JSON(http.StatusOK, gin.H{"data": results})
}

func GetDigitalPlatSuffixes(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{"suffixes": services.DigitalPlatSuffixes()})
}
