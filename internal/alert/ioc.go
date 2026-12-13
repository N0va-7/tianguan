package alert

import (
	"fmt"
	"net/netip"
	"net/url"
	"regexp"
	"sort"
	"strings"
)

var (
	urlRE            = regexp.MustCompile(`https?://[^\s<>"')\]]+`)
	ipv4RE           = regexp.MustCompile(`\b(?:\d{1,3}\.){3}\d{1,3}\b`)
	hashRE           = regexp.MustCompile(`\b[0-9a-fA-F]{32}\b|\b[0-9a-fA-F]{40}\b|\b[0-9a-fA-F]{64}\b`)
	domainExtractRE  = regexp.MustCompile(`\b(?:[a-zA-Z0-9](?:[a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?\.)+[A-Za-z]{2,63}\b`)
	domainValidateRE = regexp.MustCompile(`^(?:[a-zA-Z0-9](?:[a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?\.)+[A-Za-z]{2,63}$`)
	tokenRE          = regexp.MustCompile(`[A-Fa-f0-9:]{3,}`)
)

func ValidateIOCType(typ string) bool {
	switch typ {
	case "ip", "domain", "hash", "url":
		return true
	default:
		return false
	}
}

func NormalizeIOC(typ, value string) (IOC, error) {
	typ = strings.ToLower(strings.TrimSpace(typ))
	value = strings.TrimSpace(value)
	if !ValidateIOCType(typ) {
		return IOC{}, fmt.Errorf("ioc type must be ip|domain|hash|url")
	}
	if value == "" {
		return IOC{}, fmt.Errorf("ioc value is required")
	}
	switch typ {
	case "ip":
		addr, err := netip.ParseAddr(value)
		if err != nil {
			return IOC{}, fmt.Errorf("invalid ip %q", value)
		}
		value = addr.String()
	case "domain":
		value = strings.TrimSuffix(strings.ToLower(value), ".")
		if !domainValidateRE.MatchString(value) || strings.Contains(value, "..") {
			return IOC{}, fmt.Errorf("invalid domain %q", value)
		}
	case "hash":
		value = strings.ToLower(value)
		if len(value) != 32 && len(value) != 40 && len(value) != 64 {
			return IOC{}, fmt.Errorf("hash must be md5/sha1/sha256 hex")
		}
		if !hashRE.MatchString(value) {
			return IOC{}, fmt.Errorf("invalid hash %q", value)
		}
	case "url":
		u, err := url.Parse(value)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return IOC{}, fmt.Errorf("invalid url %q", value)
		}
	}
	return IOC{Type: typ, Value: value}, nil
}

// DetectIOC determines the most specific IOC type for a bare value. URLs are
// tried before domains because a URL host is also syntactically a domain.
func DetectIOC(value string) (IOC, error) {
	for _, typ := range []string{"ip", "hash", "url", "domain"} {
		if ioc, err := NormalizeIOC(typ, value); err == nil {
			return ioc, nil
		}
	}
	return IOC{}, fmt.Errorf("value is not a valid ip, domain, hash or url IOC")
}

// ExtractIOCs extracts ip/domain/hash/url indicators from raw text and all
// string values recursively present in fields. It is deliberately local and
// deterministic; no external service or LLM is involved.
func ExtractIOCs(raw string, fields map[string]any) []IOC {
	texts := []string{raw}
	collectStrings(fields, &texts)
	seen := map[string]bool{}
	out := []IOC{}
	add := func(typ, value string) {
		ioc, err := NormalizeIOC(typ, value)
		if err != nil {
			return
		}
		key := ioc.Type + "\x00" + ioc.Value
		if !seen[key] {
			seen[key] = true
			out = append(out, ioc)
		}
	}
	for _, text := range texts {
		for _, match := range urlRE.FindAllString(text, -1) {
			add("url", strings.TrimRight(match, ".,;"))
		}
		for _, match := range ipv4RE.FindAllString(text, -1) {
			add("ip", match)
		}
		// IPv6 has too many textual forms for one sane regex. Candidate hex/colon
		// tokens are validated by netip instead.
		for _, match := range tokenRE.FindAllString(text, -1) {
			if strings.Contains(match, ":") {
				add("ip", strings.Trim(match, "[](){}<>,"))
			}
		}
		for _, match := range hashRE.FindAllString(text, -1) {
			add("hash", match)
		}
		for _, match := range domainExtractRE.FindAllString(text, -1) {
			add("domain", match)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Type == out[j].Type {
			return out[i].Value < out[j].Value
		}
		return out[i].Type < out[j].Type
	})
	return out
}

func collectStrings(v any, out *[]string) {
	switch x := v.(type) {
	case string:
		*out = append(*out, x)
	case []string:
		for _, item := range x {
			*out = append(*out, item)
		}
	case []any:
		for _, item := range x {
			collectStrings(item, out)
		}
	case map[string]any:
		for _, item := range x {
			collectStrings(item, out)
		}
	case map[string]string:
		for _, item := range x {
			*out = append(*out, item)
		}
	}
}
