package services

import "strings"

// freeKind identifies which lookup path a free public suffix uses.
type freeKind int

const (
	kindDigitalPlat freeKind = iota
	kindPPUA
	kindOther
)

// freeSuffix is a public suffix that can be registered for free and must not
// be reduced to its parent label. example.dpdns.org is dpdns.org, not org.
// Sources: DigitalPlat FreeDomain, the Public Suffix List (2026-12-13), and
// the PSL-verified free-domain directory checked 2026-12-07. Paused zones stay
// listed so names that were already registered still resolve.
type freeSuffix struct {
	name string
	kind freeKind
}

var freeSuffixCatalog = []freeSuffix{
	// DigitalPlat FreeDomain. WHOIS goes to the DigitalPlat RDAP server.
	{"dpdns.org", kindDigitalPlat},
	{"us.kg", kindDigitalPlat},
	{"qzz.io", kindDigitalPlat},
	{"xx.kg", kindDigitalPlat},
	{"qd.je", kindDigitalPlat},

	// pp.ua. WHOIS goes to the UANIC server.
	{"pp.ua", kindPPUA},

	// EU.org and its country delegations. Longer entries win, so
	// name.fr.eu.org stays fr.eu.org.
	{"eu.org", kindOther},
	{"al.eu.org", kindOther},
	{"asso.eu.org", kindOther},
	{"at.eu.org", kindOther},
	{"au.eu.org", kindOther},
	{"be.eu.org", kindOther},
	{"bg.eu.org", kindOther},
	{"ca.eu.org", kindOther},
	{"cd.eu.org", kindOther},
	{"ch.eu.org", kindOther},
	{"cn.eu.org", kindOther},
	{"cy.eu.org", kindOther},
	{"cz.eu.org", kindOther},
	{"de.eu.org", kindOther},
	{"dk.eu.org", kindOther},
	{"edu.eu.org", kindOther},
	{"ee.eu.org", kindOther},
	{"es.eu.org", kindOther},
	{"fi.eu.org", kindOther},
	{"fr.eu.org", kindOther},
	{"gr.eu.org", kindOther},
	{"hr.eu.org", kindOther},
	{"hu.eu.org", kindOther},
	{"ie.eu.org", kindOther},
	{"il.eu.org", kindOther},
	{"in.eu.org", kindOther},
	{"int.eu.org", kindOther},
	{"is.eu.org", kindOther},
	{"it.eu.org", kindOther},
	{"jp.eu.org", kindOther},
	{"kr.eu.org", kindOther},
	{"lt.eu.org", kindOther},
	{"lu.eu.org", kindOther},
	{"lv.eu.org", kindOther},
	{"me.eu.org", kindOther},
	{"mk.eu.org", kindOther},
	{"mt.eu.org", kindOther},
	{"my.eu.org", kindOther},
	{"net.eu.org", kindOther},
	{"ng.eu.org", kindOther},
	{"nl.eu.org", kindOther},
	{"no.eu.org", kindOther},
	{"nz.eu.org", kindOther},
	{"pl.eu.org", kindOther},
	{"pt.eu.org", kindOther},
	{"ro.eu.org", kindOther},
	{"ru.eu.org", kindOther},
	{"se.eu.org", kindOther},
	{"si.eu.org", kindOther},
	{"sk.eu.org", kindOther},
	{"tr.eu.org", kindOther},
	{"uk.eu.org", kindOther},
	{"us.eu.org", kindOther},

	// Other free zones with their own public suffix (NS delegation or
	// record hosting). They use the normal WHOIS API.
	{"is-a.dev", kindOther},
	{"is-cool.dev", kindOther},
	{"js.org", kindOther},
	{"fs.kg", kindOther},
	{"bg5.net", kindOther},
	{"is-a.si", kindOther},
	{"ae.kg", kindOther},
	{"noho.st", kindOther},
	{"nohost.me", kindOther},
	{"ynh.fr", kindOther},
	{"dynu.net", kindOther},
	{"mywire.org", kindOther},
	{"ddns.net", kindOther},
	{"hopto.org", kindOther},
	{"zapto.org", kindOther},
	{"bounceme.net", kindOther},
	{"sytes.net", kindOther},
	{"servegame.com", kindOther},
	{"myftp.org", kindOther},
	{"myvnc.com", kindOther},
	{"onthewifi.com", kindOther},
	{"webhop.me", kindOther},
	{"ddnsking.com", kindOther},
	{"3utilities.com", kindOther},
	{"serveblog.net", kindOther},
	{"serveminecraft.net", kindOther},
	{"redirectme.net", kindOther},
	{"dynv6.net", kindOther},
	{"dns.army", kindOther},
	{"dns.navy", kindOther},
	{"v6.army", kindOther},
	{"v6.navy", kindOther},
	{"v6.rocks", kindOther},
	{"dedyn.io", kindOther},
	{"duckdns.org", kindOther},
	{"cloudns.asia", kindOther},
	{"cloudns.be", kindOther},
	{"cloudns.biz", kindOther},
	{"cloudns.cc", kindOther},
	{"cloudns.ch", kindOther},
	{"cloudns.cl", kindOther},
	{"cloudns.club", kindOther},
	{"cloudns.cx", kindOther},
	{"cloudns.eu", kindOther},
	{"cloudns.in", kindOther},
	{"cloudns.info", kindOther},
	{"cloudns.nz", kindOther},
	{"cloudns.org", kindOther},
	{"cloudns.ph", kindOther},
	{"cloudns.pro", kindOther},
	{"cloudns.pw", kindOther},
	{"cloudns.us", kindOther},
}

func normalizeDomain(domain string) string {
	domain = strings.ToLower(strings.TrimSpace(domain))
	return strings.TrimSuffix(domain, ".")
}

// matchFreeSuffix returns the longest catalogued free public suffix of domain.
func matchFreeSuffix(domain string) (freeSuffix, bool) {
	domain = normalizeDomain(domain)
	var best freeSuffix
	for _, item := range freeSuffixCatalog {
		if domain == item.name || strings.HasSuffix(domain, "."+item.name) {
			if len(item.name) > len(best.name) {
				best = item
			}
		}
	}
	return best, best.name != ""
}

// IsFreePublicSuffix reports whether suffix is a known free public suffix.
func IsFreePublicSuffix(suffix string) bool {
	suffix = normalizeDomain(suffix)
	for _, item := range freeSuffixCatalog {
		if item.name == suffix {
			return true
		}
	}
	return false
}

// IsFreePublicSuffixDomain reports whether the domain's public suffix is a
// free second-level (or deeper) zone, so it must not be priced as .org/.io/.kg.
func IsFreePublicSuffixDomain(domain string) bool {
	return IsFreePublicSuffix(DomainTLD(domain))
}

// DigitalPlatSuffixes returns the DigitalPlat free-domain suffixes.
func DigitalPlatSuffixes() []string {
	var out []string
	for _, item := range freeSuffixCatalog {
		if item.kind == kindDigitalPlat {
			out = append(out, item.name)
		}
	}
	return out
}

// IsDigitalPlatDomain reports whether domain is a name under a DigitalPlat
// free suffix. The zone apex itself is not a user registration.
func IsDigitalPlatDomain(domain string) bool {
	domain = normalizeDomain(domain)
	item, ok := matchFreeSuffix(domain)
	return ok && item.kind == kindDigitalPlat && domain != item.name
}
