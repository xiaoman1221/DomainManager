package services

import "testing"

func TestGetFallbackPricesIncludesRegistrars(t *testing.T) {
	prices := GetFallbackPrices("com")
	want := []string{"NameSilo", "Gandi", "Name.com", "Hover", "IONOS", "Gname", "易名", "爱名", "聚名", "时代互联", "阿里云", "Namecheap"}
	found := map[string]bool{}
	for _, row := range prices {
		found[row.Registrar] = true
		if row.RegisterPrice <= 0 || row.RenewPrice <= 0 || row.TransferPrice <= 0 {
			t.Fatalf("%s has a non-positive price: %+v", row.Registrar, row)
		}
		if row.Currency != "CNY" {
			t.Fatalf("%s currency = %s", row.Registrar, row.Currency)
		}
	}
	for _, name := range want {
		if !found[name] {
			t.Fatalf("missing registrar %s", name)
		}
	}
}

func TestSummarizePrices(t *testing.T) {
	prices := GetFallbackPrices("com")
	summary := SummarizePrices(prices)
	for _, kind := range []string{"register", "renew", "transfer"} {
		row, ok := summary[kind]
		if !ok {
			t.Fatalf("missing %s summary", kind)
		}
		got := priceOf(kind, row)
		for _, other := range prices {
			if priceOf(kind, other) < got {
				t.Fatalf("%s pick %s %.2f is not the lowest", kind, row.Registrar, got)
			}
		}
	}
	if len(SummarizePrices(nil)) != 0 {
		t.Fatal("empty input should summarize to nothing")
	}
}
