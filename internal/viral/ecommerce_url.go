package viral

import (
	"net/url"
	"regexp"
	"strings"
)

// ProductMeta captures structured e-commerce product context extracted by the
// Clipper extension or imported alongside product reference images (#940).
type ProductMeta struct {
	Platform     string   `json:"platform,omitempty"`
	ItemID       string   `json:"itemId,omitempty"`
	ASIN         string   `json:"asin,omitempty"`
	Title        string   `json:"title,omitempty"`
	Brand        string   `json:"brand,omitempty"`
	ShopName     string   `json:"shopName,omitempty"`
	Price        string   `json:"price,omitempty"`
	Currency     string   `json:"currency,omitempty"`
	Rating       string   `json:"rating,omitempty"`
	ReviewCount  string   `json:"reviewCount,omitempty"`
	Bullets      []string `json:"bullets,omitempty"`
	Specs        []string `json:"specs,omitempty"`
	Variants     []string `json:"variants,omitempty"`
	MainImages   []string `json:"mainImages,omitempty"`
	SkuImages    []string `json:"skuImages,omitempty"`
	DetailImages []string `json:"detailImages,omitempty"`
	MainCount    int      `json:"mainCount,omitempty"`
	SkuCount     int      `json:"skuCount,omitempty"`
	DetailCount  int      `json:"detailCount,omitempty"`
	Category     string   `json:"category,omitempty"`
}

var (
	// Amazon A+ and standard dynamic image modifiers (inspired by qsniyg/maxurl Apache-2.0
	// and omkarcloud/amazon-scraper MIT). RE2 lacks lookahead, so keep the extension in $1.
	reAmazonAPlus = regexp.MustCompile(`(?i)\._+[^/]*?_+(\.(?:jpe?g|png|webp|gif|avif))$`)
	reAmazonStd   = regexp.MustCompile(`(?i)\._[^./]+_(\.[a-z]+)$`)

	// Taobao / Tmall / Alibaba CDN resize & WebP wrapper suffixes
	// (inspired by omkarcloud/taobao-scraper MIT and henglyrepo/Taobao-Image-Downloader MIT).
	reTaobaoJpgSuffix   = regexp.MustCompile(`(?i)\.jpg_.*$`)
	reTaobaoPngSubWebp  = regexp.MustCompile(`(?i)\.png_(?:\d+x\d+)?(?:q\d+)?\.(?:jpe?g|webp)(?:_\.webp)?$`)
	reTaobaoSizedQWebp  = regexp.MustCompile(`(?i)_(?:\d+x\d+)?(?:q\d+)?\.jpg_\.webp$`)
	reTaobaoWebpSuffix  = regexp.MustCompile(`(?i)_\.webp$`)
	reTaobaoSizedQ      = regexp.MustCompile(`(?i)_\d+x\d+q\d+(\.(?:jpe?g|png))$`)
	reTaobaoSized       = regexp.MustCompile(`(?i)_\d+x\d+(\.(?:jpe?g|png))$`)
	reTaobaoQ           = regexp.MustCompile(`(?i)_q\d+(\.(?:jpe?g|png))$`)
	reEcommerceTinyDims = regexp.MustCompile(`(?i)_(?:[2-8]\d|90)x(?:[2-8]\d|90)(?:$|[^0-9])`)
)

var amazonTLDs = []string{
	"com", "co.jp", "co.uk", "de", "fr", "it", "es", "ca",
	"com.au", "com.mx", "com.br", "nl", "se", "pl", "sg", "in",
	"cn", "ae", "sa", "com.tr", "com.be", "eg",
}

func hostMatchesDomain(host, domain string) bool {
	return host == domain || strings.HasSuffix(host, "."+domain)
}

func isAmazonCDNHost(host string) bool {
	return hostMatchesDomain(host, "media-amazon.com") ||
		hostMatchesDomain(host, "images-amazon.com") ||
		hostMatchesDomain(host, "ssl-images-amazon.com")
}

func isTaobaoCDNHost(host string) bool {
	return hostMatchesDomain(host, "alicdn.com") ||
		hostMatchesDomain(host, "tbcdn.cn") ||
		hostMatchesDomain(host, "taobaocdn.com")
}

func parseEcommerceHost(rawURL string) string {
	s := strings.TrimSpace(rawURL)
	if s == "" {
		return ""
	}
	if strings.HasPrefix(s, "//") {
		s = "https:" + s
	} else if !strings.Contains(s, "://") {
		if !strings.Contains(s, ".") {
			return ""
		}
		s = "https://" + s
	}
	u, err := url.Parse(s)
	if err != nil {
		return ""
	}
	return strings.ToLower(strings.TrimSpace(u.Hostname()))
}

// DetectEcommercePlatform returns "amazon", "taobao", "tmall", or "" for a URL.
func DetectEcommercePlatform(rawURL string) string {
	host := parseEcommerceHost(rawURL)
	if host == "" {
		return ""
	}
	if hostMatchesDomain(host, "tmall.com") || hostMatchesDomain(host, "tmall.hk") {
		return "tmall"
	}
	if hostMatchesDomain(host, "taobao.com") || hostMatchesDomain(host, "tb.cn") || isTaobaoCDNHost(host) {
		return "taobao"
	}
	if isAmazonCDNHost(host) || hostMatchesDomain(host, "amzn.to") || hostMatchesDomain(host, "amzn.com") {
		return "amazon"
	}
	for _, tld := range amazonTLDs {
		if hostMatchesDomain(host, "amazon."+tld) {
			return "amazon"
		}
	}
	return ""
}

// NormalizeAmazonImageURL strips Amazon dynamic resize and A+ crop modifiers
// from image URL paths while preserving extensions and non-image query strings.
func NormalizeAmazonImageURL(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if strings.HasPrefix(s, "//") {
		s = "https:" + s
	}
	u, err := url.Parse(s)
	if err != nil {
		return s
	}
	orig := u.Path
	p := reAmazonAPlus.ReplaceAllString(orig, "$1")
	p = reAmazonStd.ReplaceAllString(p, "$1")
	if p == orig {
		return s
	}
	u.Path = p
	u.RawPath = ""
	return u.String()
}

// NormalizeTaobaoImageURL upgrades protocol-relative URLs to https: and strips
// Alibaba CDN thumbnail/WebP suffixes so Go receives true full-res JPEG/PNG bytes.
func NormalizeTaobaoImageURL(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	upgraded := false
	if strings.HasPrefix(s, "//") {
		s = "https:" + s
		upgraded = true
	}
	u, err := url.Parse(s)
	if err != nil {
		return s
	}
	orig := u.Path
	p := reTaobaoJpgSuffix.ReplaceAllString(orig, ".jpg")
	p = reTaobaoPngSubWebp.ReplaceAllString(p, ".png")
	p = reTaobaoSizedQWebp.ReplaceAllString(p, ".jpg")
	p = reTaobaoWebpSuffix.ReplaceAllString(p, "")
	p = reTaobaoSizedQ.ReplaceAllString(p, "$1")
	p = reTaobaoSized.ReplaceAllString(p, "$1")
	p = reTaobaoQ.ReplaceAllString(p, "$1")
	if p == orig {
		if upgraded {
			return u.String()
		}
		return s
	}
	u.Path = p
	u.RawPath = ""
	return u.String()
}

// NormalizeEcommerceImageURL dispatches Amazon or Taobao/Tmall CDN URL normalization
// based on host. Non-ecommerce URLs are returned trimmed without modification.
func NormalizeEcommerceImageURL(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	host := parseEcommerceHost(s)
	switch {
	case isAmazonCDNHost(host):
		return NormalizeAmazonImageURL(s)
	case isTaobaoCDNHost(host):
		return NormalizeTaobaoImageURL(s)
	default:
		return s
	}
}

// IsEcommercePlaceholderImage reports whether a raw (non-normalized) URL points
// to a known spacer, sprite, badge, or tiny thumbnail placeholder icon.
func IsEcommercePlaceholderImage(raw string) bool {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		return true
	}
	for _, token := range []string{
		"spaceball.gif",
		"grey-pixel",
		"transparent-pixel",
		"sprite",
		"/sash/",
		"._ss40_",
		"._ss64_",
		"._ac_us40_",
	} {
		if strings.Contains(s, token) {
			return true
		}
	}
	return reEcommerceTinyDims.MatchString(s)
}

func truncateMetaRunes(s string, max int) string {
	s = strings.TrimSpace(s)
	if max <= 0 || s == "" {
		return s
	}
	rs := []rune(s)
	if len(rs) <= max {
		return s
	}
	return strings.TrimSpace(string(rs[:max]))
}

func sanitizeMetaStringList(items []string, maxItems, maxRunes int) []string {
	if len(items) == 0 || maxItems <= 0 {
		return nil
	}
	out := make([]string, 0, min(len(items), maxItems))
	seen := make(map[string]bool, min(len(items), maxItems))
	for _, raw := range items {
		v := truncateMetaRunes(raw, maxRunes)
		if v == "" {
			continue
		}
		key := strings.ToLower(v)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, v)
		if len(out) >= maxItems {
			break
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func sanitizeMetaImageList(items []string, maxItems int) []string {
	if len(items) == 0 || maxItems <= 0 {
		return nil
	}
	out := make([]string, 0, min(len(items), maxItems))
	seen := make(map[string]bool, min(len(items), maxItems))
	for _, raw := range items {
		s := strings.TrimSpace(raw)
		if s == "" || IsEcommercePlaceholderImage(s) {
			continue
		}
		if strings.HasPrefix(s, "//") {
			s = "https:" + s
		}
		if SanitizeHTTPURL(s) == "" {
			continue
		}
		norm := NormalizeEcommerceImageURL(s)
		if SanitizeHTTPURL(norm) == "" || seen[norm] {
			continue
		}
		seen[norm] = true
		out = append(out, norm)
		if len(out) >= maxItems {
			break
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func clampMetaCount(n, fallback, max int) int {
	if n < 0 {
		n = 0
	}
	if n < fallback {
		n = fallback
	}
	if n > max {
		n = max
	}
	return n
}

// SanitizeProductMeta trims, caps field lengths/counts, filters placeholders, and
// normalizes Amazon/Taobao CDN image URLs. Returns nil if input is nil or empty.
func SanitizeProductMeta(in *ProductMeta) *ProductMeta {
	if in == nil {
		return nil
	}
	out := &ProductMeta{
		Platform:     strings.ToLower(truncateMetaRunes(in.Platform, 32)),
		ItemID:       truncateMetaRunes(in.ItemID, 64),
		ASIN:         strings.ToUpper(truncateMetaRunes(in.ASIN, 32)),
		Title:        truncateMetaRunes(in.Title, 300),
		Brand:        truncateMetaRunes(in.Brand, 120),
		ShopName:     truncateMetaRunes(in.ShopName, 120),
		Price:        truncateMetaRunes(in.Price, 64),
		Currency:     truncateMetaRunes(in.Currency, 16),
		Rating:       truncateMetaRunes(in.Rating, 48),
		ReviewCount:  truncateMetaRunes(in.ReviewCount, 48),
		Category:     truncateMetaRunes(in.Category, 160),
		Bullets:      sanitizeMetaStringList(in.Bullets, 20, 320),
		Specs:        sanitizeMetaStringList(in.Specs, 30, 200),
		Variants:     sanitizeMetaStringList(in.Variants, 40, 120),
		MainImages:   sanitizeMetaImageList(in.MainImages, 36),
		SkuImages:    sanitizeMetaImageList(in.SkuImages, 36),
		DetailImages: sanitizeMetaImageList(in.DetailImages, 36),
	}
	out.MainCount = clampMetaCount(in.MainCount, len(out.MainImages), 200)
	out.SkuCount = clampMetaCount(in.SkuCount, len(out.SkuImages), 200)
	out.DetailCount = clampMetaCount(in.DetailCount, len(out.DetailImages), 200)
	if out.Platform == "" && out.ItemID == "" && out.ASIN == "" &&
		out.Title == "" && out.Brand == "" && out.ShopName == "" &&
		out.Price == "" && out.Category == "" &&
		len(out.Bullets) == 0 && len(out.Specs) == 0 && len(out.Variants) == 0 &&
		len(out.MainImages) == 0 && len(out.SkuImages) == 0 && len(out.DetailImages) == 0 &&
		out.MainCount == 0 && out.SkuCount == 0 && out.DetailCount == 0 {
		return nil
	}
	return out
}
