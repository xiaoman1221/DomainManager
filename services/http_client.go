package services

import (
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"DomainManager/config"
	"DomainManager/models"
)

var (
	proxyTransportMu    sync.Mutex
	proxyTransportCache = map[string]*http.Transport{}
)

// systemProxyURL returns the system-wide HTTP proxy (PROXY_URL) or "".
func systemProxyURL() string {
	if snap := config.Snapshot(); snap.ProxyURL != "" {
		return snap.ProxyURL
	}
	return strings.TrimSpace(config.GetSetting(config.SettingProxyURL))
}

func getProxyTransport(proxyURL *url.URL) *http.Transport {
	key := proxyURL.String()
	proxyTransportMu.Lock()
	defer proxyTransportMu.Unlock()
	if tr, ok := proxyTransportCache[key]; ok {
		return tr
	}
	// Bound cache size in case proxy URL is changed repeatedly.
	if len(proxyTransportCache) >= 8 {
		for k, old := range proxyTransportCache {
			old.CloseIdleConnections()
			delete(proxyTransportCache, k)
		}
	}
	tr := &http.Transport{
		Proxy:               http.ProxyURL(proxyURL),
		DialContext:         (&net.Dialer{Timeout: 15 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		MaxIdleConns:        32,
		IdleConnTimeout:     60 * time.Second,
		TLSHandshakeTimeout: 10 * time.Second,
		ForceAttemptHTTP2:   true,
	}
	proxyTransportCache[key] = tr
	return tr
}

// NewRegistrarClient builds an HTTP client for registrar API calls. When the
// registrar opts in via UseProxy and a system proxy (PROXY_URL) is configured,
// requests are routed through the proxy. http:// and https:// proxies are
// supported (socks5:// is not).
func NewRegistrarClient(registrar models.Registrar, timeout time.Duration) *http.Client {
	client := &http.Client{Timeout: timeout}
	if !registrar.UseProxy {
		return client
	}
	raw := systemProxyURL()
	if raw == "" {
		return client
	}
	proxyURL, err := url.Parse(raw)
	if err != nil || proxyURL.Host == "" || (proxyURL.Scheme != "http" && proxyURL.Scheme != "https") {
		return client
	}
	client.Transport = getProxyTransport(proxyURL)
	return client
}

// NewSafeRegistrarClient builds an HTTP client for registrars that allow a
// user-configurable APIEndpoint. Direct requests use publicHTTPTransport to
// block private/loopback IPs and re-validate redirects.
func NewSafeRegistrarClient(registrar models.Registrar, timeout time.Duration) *http.Client {
	client := NewRegistrarClient(registrar, timeout)
	if client.Transport == nil {
		client.Transport = publicHTTPTransport
	}
	client.CheckRedirect = publicCheckRedirect
	return client
}
