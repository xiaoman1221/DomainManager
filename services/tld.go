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
// The longest known multi-label suffix wins, including free zones such as
// dpdns.org and fr.eu.org, so those names are not priced as .org or .eu.
func DomainTLD(domain string) string {
	domain = normalizeDomain(domain)
	if domain == "" || !strings.Contains(domain, ".") {
		return ""
	}
	best := ""
	consider := func(suffix string) {
		if domain == suffix || strings.HasSuffix(domain, "."+suffix) {
			if len(suffix) > len(best) {
				best = suffix
			}
		}
	}
	for _, suffix := range multiLabelTLDs {
		consider(suffix)
	}
	if item, ok := matchFreeSuffix(domain); ok {
		consider(item.name)
	}
	if best != "" {
		return best
	}
	i := strings.LastIndex(domain, ".")
	if i < 0 || i == len(domain)-1 {
		return ""
	}
	return domain[i+1:]
}
