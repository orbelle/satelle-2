package kernel

import (
	"testing"
)

func TestAC4ParseSizeReadsBinaryUnits(t *testing.T) {
	for in, want := range map[string]int64{"100": 100, "512B": 512, "3K": 3 << 10, "20G": 20 << 30, "20GB": 20 << 30, "20GiB": 20 << 30, "1t": 1 << 40, " 64M ": 64 << 20} {
		if got, err := ParseSize(in); err != nil || got != want {
			t.Errorf("AC4: ParseSize(%q) = %d, %v; want %d", in, got, err, want)
		}
	}
	for _, in := range []string{"", "G", "0G", "-1G", "1.5G", "20 G", "20X", "9999999999T"} {
		if got, err := ParseSize(in); err == nil {
			t.Errorf("AC4: ParseSize(%q) = %d, want an error", in, got)
		}
	}
}

func TestAC4CheckCacheSettingsAreValidated(t *testing.T) {
	for _, c := range []struct {
		d        Driver
		where    string
		severity Severity
	}{
		{Driver{CheckCaches: []string{"/var/tmp/gocache"}, CheckCacheLimit: "lots"}, "driver.check_cache_limit", SeverityError},
		{Driver{CheckCaches: []string{"relative/cache"}, CheckCacheLimit: "20G"}, "driver.check_caches[0]", SeverityError},
		{Driver{CheckCaches: []string{"/"}, CheckCacheLimit: "20G"}, "driver.check_caches[0]", SeverityError},
		{Driver{CheckCacheLimit: "20G"}, "driver.check_caches", SeverityWarning},
		{Driver{CheckCaches: []string{"/var/tmp/gocache"}}, "driver.check_cache_limit", SeverityWarning},
	} {
		found := false
		for _, d := range c.d.diagnoseCheckCaches() {
			found = found || d.Location == c.where && d.Severity == c.severity
		}
		if !found {
			t.Errorf("AC4: %+v: no %s at %s in %+v", c.d, c.severity, c.where, c.d.diagnoseCheckCaches())
		}
	}
	ok := Driver{CheckCaches: []string{"/var/tmp/gocache", "/var/tmp/other"}, CheckCacheLimit: "20G"}
	if ds := ok.diagnoseCheckCaches(); len(ds) != 0 || ok.CacheLimit() != 20<<30 {
		t.Errorf("AC4: %+v: %+v, limit %d", ok, ds, ok.CacheLimit())
	}
	if (Driver{CheckCacheLimit: "20G"}).CacheLimit() != 0 || (Driver{CheckCaches: []string{"/c"}}).CacheLimit() != 0 {
		t.Error("AC4: a limit with no cache, or a cache with no limit, trims")
	}
}
