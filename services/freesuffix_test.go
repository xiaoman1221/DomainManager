package services

import "testing"

func TestDomainTLDFreeSuffixes(t *testing.T) {
	cases := []struct {
		in, want string
	}{
		{"example.com", "com"},
		{"example.com.cn", "com.cn"},
		{"example.co.uk", "co.uk"},
		{"example.org", "org"},
		{"blog.dpdns.org", "dpdns.org"},
		{"a.us.kg", "us.kg"},
		{"a.qzz.io", "qzz.io"},
		{"a.xx.kg", "xx.kg"},
		{"a.qd.je", "qd.je"},
		{"a.pp.ua", "pp.ua"},
		{"a.eu.org", "eu.org"},
		{"a.fr.eu.org", "fr.eu.org"},
		{"a.cloudns.org", "cloudns.org"},
		{"a.duckdns.org", "duckdns.org"},
		{"a.is-a.dev", "is-a.dev"},
		{"a.ae.kg", "ae.kg"},
		{"dpdns.org", "dpdns.org"},
	}
	for _, c := range cases {
		if got := DomainTLD(c.in); got != c.want {
			t.Errorf("DomainTLD(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestFreeSuffixRecognition(t *testing.T) {
	if !IsDigitalPlatDomain("name.dpdns.org") || !IsDigitalPlatDomain("name.us.kg") {
		t.Fatal("expected DigitalPlat names to match")
	}
	if IsDigitalPlatDomain("dpdns.org") || IsDigitalPlatDomain("example.org") || IsDigitalPlatDomain("name.eu.org") {
		t.Fatal("zone apex, .org, and eu.org must not be DigitalPlat user domains")
	}
	if !IsFreePublicSuffixDomain("name.fr.eu.org") || !IsFreePublicSuffixDomain("name.pp.ua") {
		t.Fatal("expected free public suffix domains")
	}
	if IsFreePublicSuffixDomain("example.org") || IsFreePublicSuffixDomain("example.com") {
		t.Fatal("paid TLDs must not be free suffixes")
	}
	if LowestFallbackRenewPrice(DomainTLD("blog.dpdns.org")) != 0 {
		t.Fatal("free suffix must not inherit .org reference prices")
	}
	if LowestFallbackRenewPrice(DomainTLD("example.org")) <= 0 {
		t.Fatal("expected a reference price for .org")
	}
	suffixes := DigitalPlatSuffixes()
	if len(suffixes) != 5 {
		t.Fatalf("DigitalPlat suffixes = %v", suffixes)
	}
}
