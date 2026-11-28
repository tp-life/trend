package normalize

import (
	"strings"
	"unicode"
)

// promoSignals detects commercial deals, affiliate coupons, and promotional
// spam commonly embedded in tech/consumer feeds (e.g., e-commerce coupon posts).
var promoSignals = []string{
	"【广告】", "[广告]", "领券", "优惠券", "立减", "满减", "红包口令", "京东红包", "淘宝红包",
	"天猫红包", "白菜价", "好价", "神价", "史低价", "限时特惠", "限时秒杀", "买一送一",
	"点击领取", "包邮", "折后", "券后", "补贴价", "百亿补贴", "大促", "囤货", "拼团",
	"sponsored:", "advertisement:",
}

// boilerplateTitles are non-news navigation labels that must never become events.
var boilerplateTitles = map[string]bool{
	"首页": true, "登录": true, "注册": true, "查看更多": true, "更多": true,
	"点击查看原文": true, "点击查看原文>": true, "热搜": true, "热搜榜": true,
	"广告": true, "专题": true, "专题汇总": true, "隐私政策": true, "用户协议": true,
}

// ShouldFilterNoise decides whether a raw item should be dropped before
// entering the event table (promotional coupons, navigation stubs, or
// ultra-short non-event noise).
func ShouldFilterNoise(sourceCode, title, summary string) (bool, string) {
	t := strings.TrimSpace(title)
	if t == "" {
		return true, "empty_title"
	}
	runes := []rune(t)
	if len(runes) < 3 {
		return true, "too_short"
	}
	lowerTitle := strings.ToLower(t)
	if boilerplateTitles[lowerTitle] {
		return true, "boilerplate"
	}
	// Promotional / affiliate deal filter (especially common in consumer tech feeds).
	for _, sig := range promoSignals {
		if strings.Contains(lowerTitle, sig) {
			return true, "promo_noise"
		}
	}
	// Price-tag deal pattern such as "XX元起" + "券" or "到手价".
	if strings.Contains(lowerTitle, "到手价") || strings.Contains(lowerTitle, "直降") ||
		(strings.Contains(lowerTitle, "元") && (strings.Contains(lowerTitle, "抢购") || strings.Contains(lowerTitle, "特价") || strings.Contains(lowerTitle, "开抢"))) {
		return true, "deal_noise"
	}
	// Filter bare 3-4 CJK character static entity/person headwords when coming
	// from non-hotlist sources with no news summary.
	if !isHotlistCode(sourceCode) && len(runes) <= 4 && isPureCJK(runes) && strings.TrimSpace(summary) == "" {
		return true, "bare_entity"
	}
	return false, ""
}

func isHotlistCode(code string) bool {
	switch code {
	case "weibo", "baidu_hot", "douyin":
		return true
	}
	return false
}

func isPureCJK(runes []rune) bool {
	for _, r := range runes {
		if !unicode.Is(unicode.Han, r) && r != '·' && r != '・' {
			return false
		}
	}
	return len(runes) > 0
}
