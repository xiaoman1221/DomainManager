package services

import (
	"bytes"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"DomainManager/models"
)

const maxRegistrarResponseBytes = 4 << 20

func randomNonce() string {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return fmt.Sprintf("%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(buf)
}

func FetchDomainsFromRegistrar(registrar models.Registrar) ([]models.Domain, error) {
	switch registrar.Type {
	case "aliyun":
		return fetchAliyunDomains(registrar, "https://domain.aliyuncs.com")
	case "aliyun_intl":
		return fetchAliyunDomains(registrar, "https://domain-intl.aliyuncs.com")
	case "tencent":
		return fetchTencentDomains(registrar, "domain.tencentcloudapi.com")
	case "tencent_intl":
		return fetchTencentDomains(registrar, "domain.intl.tencentcloudapi.com")
	case "huawei":
		return fetchHuaweiDomains(registrar)
	case "cloudflare":
		return fetchCloudflareDomains(registrar)
	case "godaddy":
		return fetchGoDaddyDomains(registrar)
	case "namecheap":
		return fetchNamecheapDomains(registrar)
	case "dynadot":
		return fetchDynadotDomains(registrar)
	case "namesilo":
		return fetchNameSiloDomains(registrar)
	case "porkbun":
		return fetchPorkbunDomains(registrar)
	case "amazon":
		return fetchRoute53Domains(registrar)
	case "digitalplat":
		return fetchDigitalPlatDomains(registrar)
	default:
		return nil, fmt.Errorf("registrar type %q does not support automatic domain fetching, please import domains manually", registrar.Type)
	}
}

// fetchAliyunDomains lists all domains by paging through QueryDomainList
// (the API caps PageSize at 100; without paging only the first 50 would be
// returned).
func fetchAliyunDomains(registrar models.Registrar, baseURL string) ([]models.Domain, error) {
	apiKey := registrar.APIKey
	apiSecret := registrar.APISecret
	if apiKey == "" || apiSecret == "" {
		return nil, fmt.Errorf("aliyun API key/secret not configured")
	}

	client := NewRegistrarClient(registrar, 15*time.Second)
	const pageSize = 100
	var all []models.Domain
	total := 0
	pageNum := 1
	for {
		params := map[string]string{
			"Action":           "QueryDomainList",
			"Version":          "2018-01-29",
			"Format":           "JSON",
			"RegionId":         "cn-hangzhou",
			"PageNum":          strconv.Itoa(pageNum),
			"PageSize":         strconv.Itoa(pageSize),
			"Timestamp":        time.Now().UTC().Format("2006-01-02T15:04:05Z"),
			"SignatureMethod":  "HMAC-SHA1",
			"SignatureNonce":   randomNonce(),
			"SignatureVersion": "1.0",
			"AccessKeyId":      apiKey,
		}

		signedParams := signAliyunRequest(params, apiSecret)
		query := url.Values{}
		for k, v := range signedParams {
			query.Set(k, v)
		}
		apiURL := baseURL + "/?" + query.Encode()

		resp, err := client.Get(apiURL)
		if err != nil {
			return nil, fmt.Errorf("aliyun API request failed: %w", sanitizeURLError(err))
		}
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, maxRegistrarResponseBytes))
		resp.Body.Close()
		if readErr != nil {
			return nil, fmt.Errorf("aliyun failed to read response: %w", readErr)
		}
		log.Printf("[aliyun] page %d: HTTP %d, body length=%d", pageNum, resp.StatusCode, len(body))
		if resp.StatusCode != 200 {
			return nil, fmt.Errorf("aliyun API returned HTTP %d: %s", resp.StatusCode, truncate(string(body), 300))
		}

		domains, pageTotal, err := parseAliyunPage(body)
		if err != nil {
			return nil, err
		}
		all = append(all, domains...)
		total = pageTotal
		if len(domains) == 0 || len(all) >= total {
			break
		}
		pageNum++
		if pageNum > 100 {
			break
		}
	}

	log.Printf("[aliyun] parsed %d/%d domains", len(all), total)
	return all, nil
}

func parseAliyunPage(body []byte) ([]models.Domain, int, error) {
	var apiErr struct {
		Code    string `json:"Code"`
		Message string `json:"Message"`
	}
	if err := json.Unmarshal(body, &apiErr); err == nil && apiErr.Code != "" {
		return nil, 0, fmt.Errorf("aliyun API error [%s]: %s", apiErr.Code, apiErr.Message)
	}

	var result struct {
		Data struct {
			Domain []struct {
				DomainName       string `json:"DomainName"`
				ExpirationDate   string `json:"ExpirationDate"`
				RegistrationDate string `json:"RegistrationDate"`
				DomainStatus     string `json:"DomainStatus"`
				AutoRenewEnabled bool   `json:"AutoRenewEnabled"`
				Remark           string `json:"Remark"`
			} `json:"Domain"`
		} `json:"Data"`
		TotalItemNum int `json:"TotalItemNum"`
	}
	if err := json.Unmarshal(body, &result); err != nil {
		return nil, 0, fmt.Errorf("failed to parse aliyun response: %w", err)
	}

	var domains []models.Domain
	for _, d := range result.Data.Domain {
		dm := models.Domain{
			Name:      d.DomainName,
			Status:    "active",
			Note:      d.Remark,
			AutoRenew: d.AutoRenewEnabled,
		}
		if t := parseISODate(d.ExpirationDate); t != nil {
			dm.ExpiryDate = t
		}
		if t := parseISODate(d.RegistrationDate); t != nil {
			dm.RegistrationDate = t
		}
		domains = append(domains, dm)
	}
	return domains, result.TotalItemNum, nil
}

// doTencentCloudRequest sends a TC3-HMAC-SHA256 signed JSON POST to Tencent
// Cloud's domain API (shared by fetchTencentDomains and queryTencentRenewalPrice).
func doTencentCloudRequest(client *http.Client, secretID, secretKey, host, action, payload string) ([]byte, int, error) {
	const (
		service = "domain"
		version = "2018-08-08"
	)
	timestamp := time.Now().Unix()
	date := time.Unix(timestamp, 0).UTC().Format("2006-01-02")

	canonicalHeaders := "content-type:application/json\n" + "host:" + host + "\n"
	signedHeaders := "content-type;host"
	hashedRequestPayload := sha256Hex(payload)
	canonicalRequest := fmt.Sprintf("POST\n/\n\n%s\n%s\n%s",
		canonicalHeaders, signedHeaders, hashedRequestPayload)

	credentialScope := fmt.Sprintf("%s/%s/tc3_request", date, service)
	hashedCanonicalRequest := sha256Hex(canonicalRequest)
	stringToSign := fmt.Sprintf("TC3-HMAC-SHA256\n%d\n%s\n%s",
		timestamp, credentialScope, hashedCanonicalRequest)

	secretDate := hmacSHA256(date, "TC3"+secretKey)
	secretService := hmacSHA256(service, secretDate)
	secretSigning := hmacSHA256("tc3_request", secretService)
	signature := hex.EncodeToString([]byte(hmacSHA256(stringToSign, secretSigning)))
	authorization := fmt.Sprintf("TC3-HMAC-SHA256 Credential=%s/%s, SignedHeaders=%s, Signature=%s",
		secretID, credentialScope, signedHeaders, signature)

	req, err := http.NewRequest("POST", "https://"+host, strings.NewReader(payload))
	if err != nil {
		return nil, 0, fmt.Errorf("failed to create request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Host", host)
	req.Header.Set("X-TC-Action", action)
	req.Header.Set("X-TC-Version", version)
	req.Header.Set("X-TC-Timestamp", fmt.Sprintf("%d", timestamp))
	req.Header.Set("Authorization", authorization)

	resp, err := client.Do(req)
	if err != nil {
		return nil, 0, fmt.Errorf("tencent API request failed: %w", sanitizeURLError(err))
	}
	body, readErr := io.ReadAll(io.LimitReader(resp.Body, maxRegistrarResponseBytes))
	resp.Body.Close()
	if readErr != nil {
		return nil, resp.StatusCode, fmt.Errorf("failed to read tencent response: %w", readErr)
	}
	return body, resp.StatusCode, nil
}

// fetchTencentDomains lists all domains by paging through
// DescribeDomainNameList (Limit max is 100; without paging only the first 50
// would be returned).
func fetchTencentDomains(registrar models.Registrar, host string) ([]models.Domain, error) {
	secretID := registrar.APIKey
	secretKey := registrar.APISecret
	if secretID == "" || secretKey == "" {
		return nil, fmt.Errorf("tencent API secret_id/secret_key not configured")
	}

	client := NewRegistrarClient(registrar, 15*time.Second)
	const limit = 100
	var all []models.Domain
	total := 0
	offset := 0
	for {
		payload := fmt.Sprintf(`{"Offset":%d,"Limit":%d}`, offset, limit)
		body, statusCode, err := doTencentCloudRequest(client, secretID, secretKey, host, "DescribeDomainNameList", payload)
		if err != nil {
			return nil, err
		}
		log.Printf("[tencent] offset=%d HTTP %d, body length=%d", offset, statusCode, len(body))
		if statusCode != 200 {
			return nil, fmt.Errorf("tencent API returned HTTP %d: %s", statusCode, truncate(string(body), 300))
		}

		domains, pageTotal, err := parseTencentPage(body)
		if err != nil {
			return nil, err
		}
		all = append(all, domains...)
		total = pageTotal
		offset += limit
		if len(domains) == 0 || offset >= total {
			break
		}
	}

	log.Printf("[tencent] parsed %d/%d domains", len(all), total)
	return all, nil
}

func parseTencentPage(body []byte) ([]models.Domain, int, error) {
	var apiErr struct {
		Response struct {
			Error struct {
				Code    string `json:"Code"`
				Message string `json:"Message"`
			} `json:"Error"`
		} `json:"Response"`
	}
	if err := json.Unmarshal(body, &apiErr); err == nil && apiErr.Response.Error.Code != "" {
		return nil, 0, fmt.Errorf("tencent API error [%s]: %s", apiErr.Response.Error.Code, apiErr.Response.Error.Message)
	}

	var result struct {
		Response struct {
			RequestID  string `json:"RequestId"`
			TotalCount int    `json:"TotalCount"`
			DomainSet  []struct {
				DomainName     string `json:"DomainName"`
				ExpirationDate string `json:"ExpirationDate"`
				CreationDate   string `json:"CreationDate"`
				AutoRenew      int    `json:"AutoRenew"`
			} `json:"DomainSet"`
		} `json:"Response"`
	}
	if err := json.Unmarshal(body, &result); err != nil {
		return nil, 0, fmt.Errorf("failed to parse tencent response: %w", err)
	}

	var domains []models.Domain
	for _, d := range result.Response.DomainSet {
		dm := models.Domain{
			Name:      d.DomainName,
			Status:    "active",
			AutoRenew: d.AutoRenew == 1,
		}
		if t := parseISODate(d.ExpirationDate); t != nil {
			dm.ExpiryDate = t
		}
		if t := parseISODate(d.CreationDate); t != nil {
			dm.RegistrationDate = t
		}
		domains = append(domains, dm)
	}
	return domains, result.Response.TotalCount, nil
}

// fetchCloudflareDomains lists Registrar registrations, not DNS zones.
// APIKey is the account email and APISecret is the Global API Key.
// APIExtra may hold a single account id; otherwise every account is listed.
func fetchCloudflareDomains(registrar models.Registrar) ([]models.Domain, error) {
	email := strings.TrimSpace(registrar.APIKey)
	apiKey := strings.TrimSpace(registrar.APISecret)
	if email == "" || apiKey == "" {
		return nil, fmt.Errorf("cloudflare email/global API key not configured")
	}

	client := NewRegistrarClient(registrar, 20*time.Second)
	accounts := []string{strings.TrimSpace(registrar.APIExtra)}
	if accounts[0] == "" {
		ids, err := cloudflareAccountIDs(client, email, apiKey)
		if err != nil {
			return nil, err
		}
		accounts = ids
	}

	var all []models.Domain
	for _, accountID := range accounts {
		page, err := cloudflareRegistrations(client, email, apiKey, accountID)
		if err != nil {
			return nil, err
		}
		all = append(all, page...)
	}
	log.Printf("[cloudflare] parsed %d registrar domains", len(all))
	return all, nil
}

func cloudflareDo(client *http.Client, email, apiKey, apiURL string) ([]byte, error) {
	req, err := http.NewRequest("GET", apiURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("X-Auth-Email", email)
	req.Header.Set("X-Auth-Key", apiKey)
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("cloudflare API request failed: %w", err)
	}
	body, readErr := io.ReadAll(io.LimitReader(resp.Body, maxRegistrarResponseBytes))
	resp.Body.Close()
	if readErr != nil {
		return nil, readErr
	}
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("cloudflare API returned HTTP %d: %s", resp.StatusCode, truncate(string(body), 200))
	}
	return body, nil
}

func cloudflareAccountIDs(client *http.Client, email, apiKey string) ([]string, error) {
	body, err := cloudflareDo(client, email, apiKey, "https://api.cloudflare.com/client/v4/accounts?per_page=50")
	if err != nil {
		return nil, err
	}
	var result struct {
		Success bool `json:"success"`
		Errors  []struct {
			Message string `json:"message"`
		} `json:"errors"`
		Result []struct {
			ID string `json:"id"`
		} `json:"result"`
	}
	if err := json.Unmarshal(body, &result); err != nil {
		return nil, fmt.Errorf("failed to parse cloudflare accounts: %w", err)
	}
	if !result.Success {
		msg := "unknown error"
		if len(result.Errors) > 0 {
			msg = result.Errors[0].Message
		}
		return nil, fmt.Errorf("cloudflare API error: %s", msg)
	}
	var ids []string
	for _, a := range result.Result {
		if a.ID != "" {
			ids = append(ids, a.ID)
		}
	}
	if len(ids) == 0 {
		return nil, fmt.Errorf("cloudflare account id not found")
	}
	return ids, nil
}

func cloudflareRegistrations(client *http.Client, email, apiKey, accountID string) ([]models.Domain, error) {
	var all []models.Domain
	cursor := ""
	for page := 0; page < 200; page++ {
		apiURL := fmt.Sprintf("https://api.cloudflare.com/client/v4/accounts/%s/registrar/registrations?per_page=50", url.PathEscape(accountID))
		if cursor != "" {
			apiURL += "&cursor=" + url.QueryEscape(cursor)
		}
		body, err := cloudflareDo(client, email, apiKey, apiURL)
		if err != nil {
			return nil, err
		}
		var result struct {
			Success bool `json:"success"`
			Errors  []struct {
				Message string `json:"message"`
			} `json:"errors"`
			Result []struct {
				DomainName string `json:"domain_name"`
				ExpiresAt  string `json:"expires_at"`
				CreatedAt  string `json:"created_at"`
				AutoRenew  bool   `json:"auto_renew"`
			} `json:"result"`
			ResultInfo struct {
				Cursor string `json:"cursor"`
			} `json:"result_info"`
		}
		if err := json.Unmarshal(body, &result); err != nil {
			return nil, fmt.Errorf("failed to parse cloudflare registrations: %w", err)
		}
		if !result.Success {
			msg := "unknown error"
			if len(result.Errors) > 0 {
				msg = result.Errors[0].Message
			}
			return nil, fmt.Errorf("cloudflare API error: %s", msg)
		}
		for _, d := range result.Result {
			if d.DomainName == "" {
				continue
			}
			dm := models.Domain{Name: d.DomainName, Status: "active", AutoRenew: d.AutoRenew}
			if t := parseISODate(d.ExpiresAt); t != nil {
				dm.ExpiryDate = t
			}
			if t := parseISODate(d.CreatedAt); t != nil {
				dm.RegistrationDate = t
			}
			all = append(all, dm)
		}
		if result.ResultInfo.Cursor == "" || len(result.Result) == 0 {
			break
		}
		cursor = result.ResultInfo.Cursor
	}
	return all, nil
}

// fetchGoDaddyDomains pages GET /v1/domains with limit and marker.
func fetchGoDaddyDomains(registrar models.Registrar) ([]models.Domain, error) {
	key := registrar.APIKey
	secret := registrar.APISecret
	if key == "" || secret == "" {
		return nil, fmt.Errorf("godaddy API key/secret not configured")
	}

	client := NewRegistrarClient(registrar, 15*time.Second)
	const limit = 100
	var all []models.Domain
	marker := ""
	seen := map[string]struct{}{}
	for page := 0; page < 200; page++ {
		apiURL := fmt.Sprintf("https://api.godaddy.com/v1/domains?statuses=ACTIVE&limit=%d&includes=nameServers", limit)
		if marker != "" {
			apiURL += "&marker=" + url.QueryEscape(marker)
		}
		req, err := http.NewRequest("GET", apiURL, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", "sso-key "+key+":"+secret)
		req.Header.Set("Content-Type", "application/json")

		resp, err := client.Do(req)
		if err != nil {
			return nil, fmt.Errorf("godaddy API request failed: %w", err)
		}
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, maxRegistrarResponseBytes))
		resp.Body.Close()
		if readErr != nil {
			return nil, readErr
		}
		log.Printf("[godaddy] marker=%q HTTP %d, body length=%d", marker, resp.StatusCode, len(body))
		if resp.StatusCode != 200 {
			return nil, fmt.Errorf("godaddy API returned HTTP %d: %s", resp.StatusCode, truncate(string(body), 200))
		}

		var domains []struct {
			Domain      string   `json:"domain"`
			Status      string   `json:"status"`
			Expires     string   `json:"expires"`
			NameServers []string `json:"nameServers"`
			RenewAuto   bool     `json:"renewAuto"`
		}
		if err := json.Unmarshal(body, &domains); err != nil {
			return nil, fmt.Errorf("failed to parse godaddy response: %w", err)
		}
		if len(domains) == 0 {
			break
		}

		added := 0
		last := ""
		for _, d := range domains {
			last = d.Domain
			if d.Domain == "" {
				continue
			}
			if _, ok := seen[d.Domain]; ok {
				continue
			}
			seen[d.Domain] = struct{}{}
			dm := models.Domain{Name: d.Domain, Status: "active", AutoRenew: d.RenewAuto}
			if st := strings.ToLower(d.Status); st != "" {
				dm.Status = st
			}
			if t := parseISODate(d.Expires); t != nil {
				dm.ExpiryDate = t
			}
			if len(d.NameServers) > 0 {
				dm.Nameservers = strings.Join(d.NameServers, ",")
			}
			all = append(all, dm)
			added++
		}
		if added == 0 || len(domains) < limit || last == "" || last == marker {
			break
		}
		marker = last
	}

	log.Printf("[godaddy] parsed %d domains", len(all))
	return all, nil
}

// fetchNamecheapDomains pages through namecheap.domains.getList
// (only the first 50 were fetched before).
func fetchNamecheapDomains(registrar models.Registrar) ([]models.Domain, error) {
	user := registrar.APIKey
	apiKey := registrar.APISecret
	username := registrar.APIExtra
	if user == "" || apiKey == "" {
		return nil, fmt.Errorf("namecheap API credentials not configured")
	}

	client := NewRegistrarClient(registrar, 15*time.Second)
	const pageSize = 100
	var all []models.Domain
	total := 0
	page := 1
	for {
		params := url.Values{}
		params.Set("ApiUser", user)
		params.Set("ApiKey", apiKey)
		params.Set("UserName", username)
		params.Set("Command", "namecheap.domains.getList")
		clientIP := strings.TrimSpace(registrar.ClientIP)
		if clientIP == "" {
			return nil, fmt.Errorf("namecheap ClientIp is required: set the whitelisted public IPv4 on the registrar")
		}
		params.Set("ClientIp", clientIP)
		params.Set("Page", strconv.Itoa(page))
		params.Set("PageSize", strconv.Itoa(pageSize))

		apiURL := "https://api.namecheap.com/xml.response?" + params.Encode()
		resp, err := client.Get(apiURL)
		if err != nil {
			return nil, fmt.Errorf("namecheap API request failed: %w", sanitizeURLError(err))
		}
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, maxRegistrarResponseBytes))
		resp.Body.Close()
		if readErr != nil {
			return nil, fmt.Errorf("namecheap failed to read response: %w", readErr)
		}
		log.Printf("[namecheap] page %d: HTTP %d, body length=%d", page, resp.StatusCode, len(body))
		if resp.StatusCode != 200 {
			return nil, fmt.Errorf("namecheap API returned HTTP %d: %s", resp.StatusCode, truncate(string(body), 300))
		}

		domains, pageTotal, err := parseNamecheapPage(body)
		if err != nil {
			return nil, err
		}
		all = append(all, domains...)
		total = pageTotal
		if len(domains) == 0 || len(all) >= total {
			break
		}
		page++
	}

	log.Printf("[namecheap] parsed %d/%d domains", len(all), total)
	return all, nil
}

func parseNamecheapPage(body []byte) ([]models.Domain, int, error) {
	var doc struct {
		Status string `xml:"Status,attr"`
		Errors struct {
			Error []struct {
				Number  string `xml:"Number,attr"`
				Message string `xml:",chardata"`
			} `xml:"Error"`
		} `xml:"Errors"`
		CommandResponse struct {
			Result *struct {
				TotalDomains int `xml:"TotalDomains,attr"`
				Domains      []struct {
					Name      string `xml:"Name,attr"`
					AutoRenew string `xml:"AutoRenew,attr"`
					Expires   string `xml:"Expires,attr"`
				} `xml:"Domain"`
			} `xml:"DomainGetListResult"`
			Paging struct {
				TotalItems int `xml:"TotalItems"`
			} `xml:"Paging"`
		} `xml:"CommandResponse"`
	}
	if err := xml.Unmarshal(body, &doc); err != nil {
		return nil, 0, fmt.Errorf("failed to parse namecheap response: %w", err)
	}
	if strings.EqualFold(doc.Status, "ERROR") || len(doc.Errors.Error) > 0 {
		if len(doc.Errors.Error) > 0 {
			msg := strings.TrimSpace(doc.Errors.Error[0].Message)
			if msg != "" {
				return nil, 0, fmt.Errorf("namecheap API error: %s", msg)
			}
		}
		return nil, 0, fmt.Errorf("namecheap API returned an error")
	}
	if doc.CommandResponse.Result == nil {
		return nil, 0, fmt.Errorf("unexpected namecheap response: missing DomainGetListResult")
	}

	total := doc.CommandResponse.Paging.TotalItems
	if total == 0 {
		total = doc.CommandResponse.Result.TotalDomains
	}

	var domains []models.Domain
	for _, d := range doc.CommandResponse.Result.Domains {
		name := strings.TrimSpace(d.Name)
		if name == "" || !strings.Contains(name, ".") {
			continue
		}
		dm := models.Domain{
			Name:      name,
			Status:    "active",
			AutoRenew: strings.EqualFold(strings.TrimSpace(d.AutoRenew), "true"),
		}
		if exp := strings.TrimSpace(d.Expires); exp != "" {
			if t, err := time.ParseInLocation("01/02/2006", exp, time.Local); err == nil {
				dm.ExpiryDate = &t
			}
		}
		domains = append(domains, dm)
	}

	return domains, total, nil
}

// fetchPorkbunDomains uses the Porkbun JSON API
// (POST https://api.porkbun.com/api/json/v3/domain/listAll).
// APIKey = apikey, APISecret = secretapikey.
func fetchPorkbunDomains(registrar models.Registrar) ([]models.Domain, error) {
	apiKey := registrar.APIKey
	secretKey := registrar.APISecret
	if apiKey == "" || secretKey == "" {
		return nil, fmt.Errorf("porkbun API key/secret not configured")
	}

	client := NewRegistrarClient(registrar, 20*time.Second)
	var domains []models.Domain
	for start := 0; start < 100000; start += 1000 {
		jsonData, err := json.Marshal(map[string]interface{}{
			"apikey":       apiKey,
			"secretapikey": secretKey,
			"start":        start,
		})
		if err != nil {
			return nil, fmt.Errorf("failed to marshal porkbun request: %w", err)
		}
		req, err := http.NewRequest("POST", "https://api.porkbun.com/api/json/v3/domain/listAll", bytes.NewBuffer(jsonData))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Content-Type", "application/json")

		resp, err := client.Do(req)
		if err != nil {
			return nil, fmt.Errorf("porkbun API request failed: %w", err)
		}
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, maxRegistrarResponseBytes))
		resp.Body.Close()
		if readErr != nil {
			return nil, fmt.Errorf("porkbun failed to read response: %w", readErr)
		}
		log.Printf("[porkbun] start=%d HTTP %d, body length=%d", start, resp.StatusCode, len(body))
		if resp.StatusCode != 200 {
			return nil, fmt.Errorf("porkbun API returned HTTP %d: %s", resp.StatusCode, truncate(string(body), 300))
		}

		var result struct {
			Status  string `json:"status"`
			Message string `json:"message"`
			Domains []struct {
				Domain     string  `json:"domain"`
				Status     string  `json:"status"`
				CreateDate string  `json:"createDate"`
				ExpireDate string  `json:"expireDate"`
				AutoRenew  flexYes `json:"autoRenew"`
			} `json:"domains"`
		}
		if err := json.Unmarshal(body, &result); err != nil {
			return nil, fmt.Errorf("failed to parse porkbun response: %w", err)
		}
		if result.Status != "SUCCESS" {
			return nil, fmt.Errorf("porkbun API error: %s", result.Message)
		}
		if len(result.Domains) == 0 {
			break
		}
		for _, d := range result.Domains {
			dm := models.Domain{Name: d.Domain, Status: "active", AutoRenew: bool(d.AutoRenew)}
			if st := strings.ToLower(d.Status); st != "" && st != "active" {
				dm.Status = st
			}
			if t := parseISODate(d.ExpireDate); t != nil {
				dm.ExpiryDate = t
			}
			if t := parseISODate(d.CreateDate); t != nil {
				dm.RegistrationDate = t
			}
			domains = append(domains, dm)
		}
		if len(result.Domains) < 1000 {
			break
		}
	}
	log.Printf("[porkbun] parsed %d domains", len(domains))
	return domains, nil
}

type flexYes bool

func (b *flexYes) UnmarshalJSON(data []byte) error {
	s := strings.ToLower(strings.Trim(string(data), `"`))
	*b = s == "1" || s == "true" || s == "yes"
	return nil
}

// fetchHuaweiDomains lists Huawei Cloud domains via
// GET /v2/domains (SDK-HMAC-SHA256 signing).
// APIKey = AccessKey, APISecret = SecretKey, APIEndpoint overrides the host.
func fetchHuaweiDomains(registrar models.Registrar) ([]models.Domain, error) {
	ak := registrar.APIKey
	sk := registrar.APISecret
	if ak == "" || sk == "" {
		return nil, fmt.Errorf("huawei AccessKey/SecretKey not configured")
	}

	base := strings.TrimRight(strings.TrimSpace(registrar.APIEndpoint), "/")
	if base == "" {
		base = "https://domain.myhuaweicloud.com"
	} else if _, err := ValidatePublicURL(base); err != nil {
		return nil, fmt.Errorf("invalid huawei API endpoint")
	}
	u, err := url.Parse(base)
	if err != nil {
		return nil, fmt.Errorf("invalid huawei API endpoint: %w", err)
	}
	host := u.Host

	client := NewSafeRegistrarClient(registrar, 15*time.Second)
	const limit = 100
	var all []models.Domain
	total := 0
	offset := 0
	for {
		canonicalQuery := fmt.Sprintf("limit=%d&offset=%d", limit, offset)
		xSdkDate := time.Now().UTC().Format("20060102T150405Z")
		canonicalURI := "/v2/domains"

		canonicalHeaders := "host:" + host + "\n" + "x-sdk-date:" + xSdkDate + "\n"
		signedHeaders := "host;x-sdk-date"
		payloadHash := sha256Hex("")
		canonicalRequest := fmt.Sprintf("GET\n%s\n%s\n%s\n%s\n%s",
			canonicalURI, canonicalQuery, canonicalHeaders, signedHeaders, payloadHash)
		stringToSign := "SDK-HMAC-SHA256\n" + xSdkDate + "\n" + sha256Hex(canonicalRequest)
		signature := hex.EncodeToString([]byte(hmacSHA256(stringToSign, sk)))
		authorization := fmt.Sprintf("SDK-HMAC-SHA256 Access=%s, SignedHeaders=%s, Signature=%s", ak, signedHeaders, signature)

		apiURL := base + canonicalURI + "?" + canonicalQuery
		req, err := http.NewRequest("GET", apiURL, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Host", host)
		req.Header.Set("X-Sdk-Date", xSdkDate)
		req.Header.Set("Authorization", authorization)

		resp, err := client.Do(req)
		if err != nil {
			return nil, fmt.Errorf("huawei API request failed: %w", sanitizeURLError(err))
		}
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, maxRegistrarResponseBytes))
		resp.Body.Close()
		if readErr != nil {
			return nil, fmt.Errorf("huawei failed to read response: %w", readErr)
		}
		log.Printf("[huawei] offset=%d HTTP %d, body length=%d", offset, resp.StatusCode, len(body))
		if resp.StatusCode != 200 {
			log.Printf("[huawei] unexpected HTTP %d body: %s", resp.StatusCode, truncate(string(body), 300))
			return nil, fmt.Errorf("huawei API returned HTTP %d", resp.StatusCode)
		}

		domains, pageTotal, err := parseHuaweiPage(body)
		if err != nil {
			return nil, err
		}
		all = append(all, domains...)
		total = pageTotal
		offset += limit
		if len(domains) == 0 || offset >= total {
			break
		}
	}

	log.Printf("[huawei] parsed %d/%d domains", len(all), total)
	return all, nil
}

func parseHuaweiPage(body []byte) ([]models.Domain, int, error) {
	var apiErr struct {
		ErrorCode string `json:"error_code"`
		ErrorMsg  string `json:"error_msg"`
	}
	if err := json.Unmarshal(body, &apiErr); err == nil && apiErr.ErrorCode != "" {
		return nil, 0, fmt.Errorf("huawei API error [%s]: %s", apiErr.ErrorCode, apiErr.ErrorMsg)
	}

	var result struct {
		TotalCount int `json:"total_count"`
		Domains    []struct {
			DomainName     string `json:"domain_name"`
			DomainStatus   string `json:"domain_status"`
			ExpirationDate string `json:"expiration_date"`
		} `json:"domains"`
	}
	if err := json.Unmarshal(body, &result); err != nil {
		return nil, 0, fmt.Errorf("failed to parse huawei response: %w", err)
	}

	var domains []models.Domain
	for _, d := range result.Domains {
		dm := models.Domain{Name: d.DomainName, Status: "active"}
		if st := strings.ToLower(d.DomainStatus); st != "" && st != "active" {
			dm.Status = st
		}
		if t := parseISODate(d.ExpirationDate); t != nil {
			dm.ExpiryDate = t
		}
		domains = append(domains, dm)
	}
	return domains, result.TotalCount, nil
}

// fetchRoute53Domains calls Route 53 Domains ListDomains (JSON 1.1 protocol).
// APIKey = Access Key ID, APISecret = Secret Access Key.
func fetchRoute53Domains(registrar models.Registrar) ([]models.Domain, error) {
	accessKey := registrar.APIKey
	secretKey := registrar.APISecret
	if accessKey == "" || secretKey == "" {
		return nil, fmt.Errorf("aws access key/secret not configured")
	}

	region := "us-east-1"
	service := "route53domains"
	host := "route53domains." + region + ".amazonaws.com"
	const target = "Route53Domains_v20140515.ListDomains"

	client := NewRegistrarClient(registrar, 15*time.Second)
	var all []models.Domain
	marker := ""
	for page := 0; page < 200; page++ {
		payloadObj := map[string]interface{}{"MaxItems": 100}
		if marker != "" {
			payloadObj["Marker"] = marker
		}
		payload, err := json.Marshal(payloadObj)
		if err != nil {
			return nil, err
		}

		now := time.Now().UTC()
		amzDate := now.Format("20060102T150405Z")
		dateStamp := now.Format("20060102")
		payloadHash := sha256Hex(string(payload))
		canonicalHeaders := "content-type:application/x-amz-json-1.1\n" +
			"host:" + host + "\n" +
			"x-amz-date:" + amzDate + "\n" +
			"x-amz-target:" + target + "\n"
		signedHeaders := "content-type;host;x-amz-date;x-amz-target"
		canonicalRequest := "POST\n/\n\n" + canonicalHeaders + "\n" + signedHeaders + "\n" + payloadHash

		credentialScope := dateStamp + "/" + region + "/" + service + "/aws4_request"
		stringToSign := "AWS4-HMAC-SHA256\n" + amzDate + "\n" + credentialScope + "\n" + sha256Hex(canonicalRequest)
		kDate := hmacSHA256(dateStamp, "AWS4"+secretKey)
		kRegion := hmacSHA256(region, kDate)
		kService := hmacSHA256(service, kRegion)
		kSigning := hmacSHA256("aws4_request", kService)
		signature := hex.EncodeToString([]byte(hmacSHA256(stringToSign, kSigning)))
		authorization := fmt.Sprintf("AWS4-HMAC-SHA256 Credential=%s/%s, SignedHeaders=%s, Signature=%s",
			accessKey, credentialScope, signedHeaders, signature)

		req, err := http.NewRequest("POST", "https://"+host+"/", bytes.NewReader(payload))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Content-Type", "application/x-amz-json-1.1")
		req.Header.Set("Host", host)
		req.Header.Set("X-Amz-Date", amzDate)
		req.Header.Set("X-Amz-Target", target)
		req.Header.Set("Authorization", authorization)

		resp, err := client.Do(req)
		if err != nil {
			return nil, fmt.Errorf("route53 API request failed: %w", err)
		}
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, maxRegistrarResponseBytes))
		resp.Body.Close()
		if readErr != nil {
			return nil, fmt.Errorf("route53 failed to read response: %w", readErr)
		}
		log.Printf("[route53] marker=%q HTTP %d, body length=%d", marker, resp.StatusCode, len(body))
		if resp.StatusCode != 200 {
			return nil, fmt.Errorf("route53 API returned HTTP %d: %s", resp.StatusCode, truncate(string(body), 300))
		}

		var result struct {
			Domains []struct {
				DomainName string  `json:"DomainName"`
				AutoRenew  bool    `json:"AutoRenew"`
				Expiry     float64 `json:"Expiry"`
			} `json:"Domains"`
			NextPageMarker string `json:"NextPageMarker"`
		}
		if err := json.Unmarshal(body, &result); err != nil {
			return nil, fmt.Errorf("failed to parse route53 response: %w", err)
		}
		for _, d := range result.Domains {
			dm := models.Domain{Name: d.DomainName, Status: "active", AutoRenew: d.AutoRenew}
			if d.Expiry > 0 {
				t := time.Unix(int64(d.Expiry), 0).UTC()
				dm.ExpiryDate = &t
			}
			all = append(all, dm)
		}
		if result.NextPageMarker == "" || len(result.Domains) == 0 {
			break
		}
		marker = result.NextPageMarker
	}

	log.Printf("[route53] parsed %d domains", len(all))
	return all, nil
}

func signAliyunRequest(params map[string]string, secret string) map[string]string {
	keys := make([]string, 0, len(params))
	for k := range params {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	var canonicalParts []string
	for _, k := range keys {
		canonicalParts = append(canonicalParts, percentEncode(k)+"="+percentEncode(params[k]))
	}
	canonicalQueryString := strings.Join(canonicalParts, "&")

	stringToSign := "GET&%2F&" + percentEncode(canonicalQueryString)

	mac := hmac.New(sha1.New, []byte(secret+"&"))
	mac.Write([]byte(stringToSign))
	signature := base64.StdEncoding.EncodeToString(mac.Sum(nil))

	params["Signature"] = signature
	return params
}

func sha256Hex(s string) string {
	b := sha256.Sum256([]byte(s))
	return hex.EncodeToString(b[:])
}

func hmacSHA256(s, key string) string {
	h := hmac.New(sha256.New, []byte(key))
	h.Write([]byte(s))
	return string(h.Sum(nil))
}

func percentEncode(s string) string {
	s = url.QueryEscape(s)
	s = strings.ReplaceAll(s, "+", "%20")
	s = strings.ReplaceAll(s, "*", "%2A")
	s = strings.ReplaceAll(s, "%7E", "~")
	return s
}

func truncate(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	return s[:maxLen] + "..."
}

func fetchDynadotDomains(registrar models.Registrar) ([]models.Domain, error) {
	apiKey := strings.TrimSpace(registrar.APIKey)
	if apiKey == "" {
		return nil, fmt.Errorf("dynadot API key not configured")
	}

	// Dynadot listDomains uses Legacy XML API v3 — no HMAC signing needed
	apiURL := "https://api.dynadot.com/api3.xml?key=" + url.QueryEscape(apiKey) + "&command=list_domain"

	client := NewRegistrarClient(registrar, 15*time.Second)
	resp, err := client.Get(apiURL)
	if err != nil {
		return nil, fmt.Errorf("dynadot API request failed: %w", sanitizeURLError(err))
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxRegistrarResponseBytes))
	if err != nil {
		return nil, fmt.Errorf("dynadot failed to read response: %w", err)
	}

	log.Printf("[dynadot] HTTP %d, body length=%d", resp.StatusCode, len(body))

	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("dynadot API returned HTTP %d: %s", resp.StatusCode, truncate(string(body), 500))
	}

	bodyStr := string(body)

	// Check for API error in XML response
	if strings.Contains(bodyStr, "<SuccessCode>-1</SuccessCode>") {
		errMsg := extractXMLValue(bodyStr, "Error")
		if errMsg == "" {
			errMsg = "unknown error"
		}
		return nil, fmt.Errorf("dynadot API error: %s", errMsg)
	}

	// Parse XML: ListDomainInfoResponse > ListDomainInfoContent > DomainInfoList > DomainInfo > Domain[]
	domainBlock := extractXMLBlock(bodyStr, "DomainInfoList")
	if domainBlock == "" {
		log.Printf("[dynadot] no domains found (empty DomainInfoList)")
		return nil, nil
	}

	var domains []models.Domain
	// Each domain is wrapped in <Domain>...</Domain>
	for {
		startIdx := strings.Index(domainBlock, "<Domain>")
		if startIdx == -1 {
			break
		}
		endIdx := strings.Index(domainBlock[startIdx:], "</Domain>")
		if endIdx == -1 {
			break
		}
		dBlock := domainBlock[startIdx : startIdx+endIdx+len("</Domain>")]
		domainBlock = domainBlock[startIdx+endIdx:]

		name := extractXMLValue(dBlock, "Name")
		if name == "" {
			continue
		}

		domain := models.Domain{Name: name, Status: "active"}

		// Expiration date (Unix timestamp in milliseconds)
		if expStr := extractXMLValue(dBlock, "Expiration"); expStr != "" {
			if ts, err := strconv.ParseInt(expStr, 10, 64); err == nil {
				t := time.UnixMilli(ts)
				domain.ExpiryDate = &t
			}
		}

		// Nameservers
		var nsList []string
		for i := 0; i < 10; i++ {
			ns := extractXMLValue(dBlock, fmt.Sprintf("Ns%d", i))
			if ns == "" {
				break
			}
			nsList = append(nsList, ns)
		}
		if len(nsList) > 0 {
			domain.Nameservers = strings.Join(nsList, ",")
		}

		domains = append(domains, domain)
	}

	log.Printf("[dynadot] parsed %d domains", len(domains))
	return domains, nil
}

func fetchNameSiloDomains(registrar models.Registrar) ([]models.Domain, error) {
	apiKey := registrar.APIKey
	if apiKey == "" {
		return nil, fmt.Errorf("namesilo API key not configured")
	}

	client := NewRegistrarClient(registrar, 20*time.Second)
	const pageSize = 100
	var domains []models.Domain
	seen := map[string]struct{}{}
	for page := 1; page <= 200; page++ {
		apiURL := fmt.Sprintf("https://www.namesilo.com/api/listDomains?version=1&type=xml&key=%s&pageSize=%d&page=%d", url.QueryEscape(apiKey), pageSize, page)
		resp, err := client.Get(apiURL)
		if err != nil {
			return nil, fmt.Errorf("namesilo API request failed: %w", sanitizeURLError(err))
		}
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, maxRegistrarResponseBytes))
		resp.Body.Close()
		if readErr != nil {
			return nil, fmt.Errorf("namesilo failed to read response: %w", readErr)
		}
		log.Printf("[namesilo] page=%d HTTP %d, body length=%d", page, resp.StatusCode, len(body))
		if resp.StatusCode != 200 {
			return nil, fmt.Errorf("namesilo API returned HTTP %d: %s", resp.StatusCode, truncate(string(body), 300))
		}

		pageDomains, total, code, detail, err := parseNameSiloPage(body)
		if err != nil {
			return nil, err
		}
		if code != "300" {
			return nil, fmt.Errorf("namesilo API error %s: %s", code, detail)
		}
		added := 0
		for _, d := range pageDomains {
			if _, ok := seen[d.Name]; ok {
				continue
			}
			seen[d.Name] = struct{}{}
			domains = append(domains, d)
			added++
		}
		if added == 0 || len(pageDomains) < pageSize || (total > 0 && len(domains) >= total) {
			break
		}
	}

	log.Printf("[namesilo] parsed %d domains", len(domains))
	return domains, nil
}

func parseNameSiloPage(body []byte) ([]models.Domain, int, string, string, error) {
	var doc struct {
		XMLName xml.Name `xml:"namesilo"`
		Reply   struct {
			Code   string `xml:"code"`
			Detail string `xml:"detail"`
			Domains struct {
				Domain []struct {
					Name    string `xml:",chardata"`
					Created string `xml:"created,attr"`
					Expires string `xml:"expires,attr"`
				} `xml:"domain"`
			} `xml:"domains"`
			Pager struct {
				Total string `xml:"total"`
			} `xml:"pager"`
		} `xml:"reply"`
	}
	if err := xml.Unmarshal(body, &doc); err != nil {
		return nil, 0, "", "", fmt.Errorf("failed to parse namesilo response: %w", err)
	}
	total, _ := strconv.Atoi(strings.TrimSpace(doc.Reply.Pager.Total))
	var domains []models.Domain
	for _, d := range doc.Reply.Domains.Domain {
		name := strings.TrimSpace(d.Name)
		if name == "" || !strings.Contains(name, ".") {
			continue
		}
		dm := models.Domain{Name: name, Status: "active"}
		if t, err := time.ParseInLocation("2006-01-02", strings.TrimSpace(d.Expires), time.Local); err == nil {
			dm.ExpiryDate = &t
		}
		if t, err := time.ParseInLocation("2006-01-02", strings.TrimSpace(d.Created), time.Local); err == nil {
			dm.RegistrationDate = &t
		}
		domains = append(domains, dm)
	}
	return domains, total, strings.TrimSpace(doc.Reply.Code), strings.TrimSpace(doc.Reply.Detail), nil
}

func extractXMLValue(xml, tag string) string {
	startTag := "<" + tag + ">"
	endTag := "</" + tag + ">"
	startIdx := strings.Index(xml, startTag)
	if startIdx == -1 {
		return ""
	}
	startIdx += len(startTag)
	endIdx := strings.Index(xml[startIdx:], endTag)
	if endIdx == -1 {
		return ""
	}
	return strings.TrimSpace(xml[startIdx : startIdx+endIdx])
}

func extractXMLBlock(xml, tag string) string {
	startTag := "<" + tag
	endTag := "</" + tag + ">"

	// Find <tag followed by a boundary (> or whitespace) so tags that carry
	// attributes (e.g. <DomainGetListResult Domain="..." ...>) also match.
	startIdx := strings.Index(xml, startTag)
	for startIdx != -1 {
		after := startIdx + len(startTag)
		if after >= len(xml) || xml[after] == '>' || xml[after] == ' ' ||
			xml[after] == '\t' || xml[after] == '\n' || xml[after] == '\r' {
			break
		}
		next := strings.Index(xml[after:], startTag)
		if next == -1 {
			startIdx = -1
			break
		}
		startIdx = after + next
	}
	if startIdx == -1 {
		return ""
	}

	openEnd := strings.Index(xml[startIdx:], ">")
	if openEnd == -1 {
		return ""
	}
	contentStart := startIdx + openEnd + 1

	endIdx := strings.Index(xml[contentStart:], endTag)
	if endIdx == -1 {
		return ""
	}
	return xml[contentStart : contentStart+endIdx]
}
