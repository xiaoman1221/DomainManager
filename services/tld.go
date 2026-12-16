package services

import "strings"

// multiLabelTLDs are suffixes that must not be reduced to their last label.
// Longest match wins so example.com.cn stays com.cn.
var multiLabelTLDs = []string{
	"com.cn", "net.cn", "org.cn", "gov.cn", "ac.cn",
	"co.uk", "org.uk", "me.uk", "ltd.uk", "plc.uk",
	"com.au", "net.au", "org.au",
	"co.jp", "ne.jp", "or.jp",
	"com.hk", "com.tw", "com.sg", "co.nz", "com.br", "co.kr",
	"pp.ua", "com.ua",
}

// DomainTLD returns the public suffix used for pricing and registrar filters.
func DomainTLD(domain string) string {
	domain = strings.ToLower(strings.TrimSpace(domain))
	domain = strings.TrimSuffix(domain, ".")
	if domain == "" || !strings.Contains(domain, ".") {
		return ""
	}
	for _, suffix := range multiLabelTLDs {
		if domain == suffix || strings.HasSuffix(domain, "."+suffix) {
			return suffix
		}
	}
	i := strings.LastIndex(domain, ".")
	if i < 0 || i == len(domain)-1 {
		return ""
	}
	return domain[i+1:]
}
