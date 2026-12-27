package config

import "testing"

func TestStatisticLinkerDomainsNormalizeToHostOnly(t *testing.T) {
	c := &PluginStatisticConfig{
		Open: true,
		LinkerDomains: []string{
			"Shop.Example.com",
			".example.com",
			"example.com:8080",
			"shop.example.com",
			"evil.com; path=/",
			":80",
			"",
		},
	}
	c.Normalize()
	want := []string{"shop.example.com", "example.com"}
	if len(c.LinkerDomains) != len(want) {
		t.Fatalf("linker domains = %v, want %v", c.LinkerDomains, want)
	}
	for i := range want {
		if c.LinkerDomains[i] != want[i] {
			t.Fatalf("linker domains = %v, want %v", c.LinkerDomains, want)
		}
	}
	// 反向对照：纯主机名入参继续保留（避免把合法项误删）。
	plain := &PluginStatisticConfig{Open: true, LinkerDomains: []string{"sub.example.com"}}
	plain.Normalize()
	if len(plain.LinkerDomains) != 1 || plain.LinkerDomains[0] != "sub.example.com" {
		t.Fatalf("纯主机名被误改：%v", plain.LinkerDomains)
	}
	if got := normalizeStatLinkerDomain(".Example.COM:443"); got != "example.com" {
		t.Fatalf("normalizeStatLinkerDomain = %q", got)
	}
}
