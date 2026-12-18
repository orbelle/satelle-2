package kernel

import (
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
)

var sizeUnits = map[string]int64{"": 1, "B": 1, "K": 1 << 10, "M": 1 << 20, "G": 1 << 30, "T": 1 << 40}

func ParseSize(s string) (int64, error) {
	trimmed := strings.TrimSuffix(strings.TrimSuffix(strings.ToUpper(strings.TrimSpace(s)), "IB"), "B")
	digits := strings.TrimRight(trimmed, "KMGT")
	unit := trimmed[len(digits):]
	scale, ok := sizeUnits[unit]
	n, err := strconv.ParseInt(digits, 10, 64)
	if !ok || err != nil || n <= 0 || n > (1<<62)/scale {
		return 0, fmt.Errorf("invalid size %q", s)
	}
	return n * scale, nil
}

func (d Driver) CacheLimit() int64 {
	if len(d.CheckCaches) == 0 {
		return 0
	}
	limit, err := ParseSize(d.CheckCacheLimit)
	if err != nil {
		return 0
	}
	return limit
}

func (d Driver) diagnoseCheckCaches() Diagnostics {
	var out Diagnostics
	if d.CheckCacheLimit != "" {
		if _, err := ParseSize(d.CheckCacheLimit); err != nil {
			out = append(out, diagnostic(repoFile, "driver.check_cache_limit", fmt.Sprintf("malformed check_cache_limit %q", d.CheckCacheLimit),
				"the check caches are never trimmed", "set a positive size with an optional unit K, M, G or T (for example check_cache_limit = \"20G\")"))
		}
		if len(d.CheckCaches) == 0 {
			out = append(out, warning(repoFile, "driver.check_caches", "check_cache_limit with no check_caches",
				"no cache is trimmed", "list the cache directories the checks write in check_caches"))
		}
	}
	for i, dir := range d.CheckCaches {
		if !filepath.IsAbs(dir) || filepath.Dir(filepath.Clean(dir)) == filepath.Clean(dir) {
			out = append(out, diagnostic(repoFile, fmt.Sprintf("driver.check_caches[%d]", i), fmt.Sprintf("check cache %q is not an absolute directory below the root", dir),
				"the driver would trim files the checks do not own", "name the absolute cache directory, such as /var/tmp/factory/gocache"))
		}
	}
	if len(d.CheckCaches) > 0 && d.CheckCacheLimit == "" {
		out = append(out, warning(repoFile, "driver.check_cache_limit", "check_caches with no check_cache_limit",
			"no cache is trimmed", "set check_cache_limit (for example \"20G\")"))
	}
	return out
}
