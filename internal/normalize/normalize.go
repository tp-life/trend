// Package normalize converts raw connector output into a stable item shape:
// canonical URL, content fingerprint, language, tokens, keywords and entities.
// It never invents data: missing publication times stay NULL, and content is
// only retained when the source's storage authorization allows it.
package normalize

import (
	"crypto/sha256"
	"encoding/hex"
	"html"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/tping/trendradar/internal/source"
)

// Entity is a lightweight extracted named mention.
type Entity struct {
	Type       string  `json:"type"`
	Name       string  `json:"name"`
	Confidence float64 `json:"confidence"`
}

// Item is the normalized representation persisted as a source_item.
type Item struct {
	ExternalID       string
	Platform         string
	Title            string
	URL              *string
	CanonicalURLHash *string
	Summary          *string
	ContentText      *string
	Language         string
	PublishedAt      *time.Time
	CollectedAt      time.Time
	Fingerprint      string
	LicenseProfile   string
	Metadata         map[string]any
	Metrics          map[string]float64
	Tokens           []string
	Keywords         []string
	Entities         []Entity
	Actions          []string
	Locations        []string
	Category         string
	Region           string
}

// Options are the source-level authorization decisions that affect storage.
type Options struct {
	SourceCode     string
	StorageAllowed bool
	LicenseProfile string
	CollectedAt    time.Time
}

var (
	tagRE       = regexp.MustCompile(`<[^>]+>`)
	spaceRE     = regexp.MustCompile(`[\s\x{00A0}]+`)
	controlRE   = regexp.MustCompile(`[\x00-\x08\x0B\x0C\x0E-\x1F\x7F]`)
	wordRE      = regexp.MustCompile(`[a-zA-Z][a-zA-Z0-9_'’-]{1,}`)
	trackingKey = map[string]bool{
		"utm_source": true, "utm_medium": true, "utm_campaign": true, "utm_term": true,
		"utm_content": true, "utm_id": true, "fbclid": true, "gclid": true, "gclsrc": true,
		"dclid": true, "msclkid": true, "yclid": true, "igshid": true, "mc_cid": true,
		"mc_eid": true, "_hsenc": true, "_hsmi": true, "ref": true, "ref_src": true,
		"referrer": true, "spm": true, "from": true, "share_token": true,
	}
)

// Normalize builds a normalized item. It is deterministic and side-effect free.
func Normalize(raw source.RawItem, opts Options) Item {
	collected := opts.CollectedAt
	if collected.IsZero() {
		collected = time.Now().UTC()
	}
	title := CleanText(raw.Title)
	summary := CleanText(raw.Summary)
	content := CleanText(raw.Content)

	canonical := CanonicalizeURL(raw.URL)
	var urlPtr *string
	if canonical != "" {
		urlPtr = &canonical
	}
	var hashPtr *string
	if canonical != "" {
		h := sha256.Sum256([]byte(canonical))
		hs := hex.EncodeToString(h[:])
		hashPtr = &hs
	}

	lang := strings.TrimSpace(raw.Language)
	if lang == "" {
		lang = DetectLanguage(title + " " + summary)
	}
	lang = normalizeLangCode(lang)

	license := opts.LicenseProfile
	if license == "" {
		if opts.StorageAllowed {
			license = "metadata_and_excerpt"
		} else {
			license = "metadata_only"
		}
	}

	var summaryPtr, contentPtr *string
	if opts.StorageAllowed {
		if summary != "" {
			s := truncateRunes(summary, 1000)
			summaryPtr = &s
		}
		if content != "" {
			c := truncateRunes(content, 4000)
			if summaryPtr == nil && c != summary {
				summaryPtr = &c
			}
			contentPtr = &c
		}
	}

	allText := strings.Join([]string{title, summary, content}, " ")
	tokens := Tokenize(allText)
	keywords := Keywords(title+" "+summary, tokens, 8)
	entities := ExtractEntities(allText)
	locations := ExtractLocations(allText)
	actions := ExtractActions(strings.ToLower(allText))
	category := DetectCategory(strings.ToLower(allText))

	region := ""
	if loc := firstLocation(locations); loc != "" {
		region = regionForLocation(loc)
	}
	if region == "" {
		region = regionForMetadata(raw.Metadata, lang)
	}
	if region == "" {
		region = "global"
	}

	fp := Fingerprint(title, canonical, raw.PublishedAt, opts.SourceCode)

	return Item{
		ExternalID:       raw.ExternalID,
		Platform:         opts.SourceCode,
		Title:            title,
		URL:              urlPtr,
		CanonicalURLHash: hashPtr,
		Summary:          summaryPtr,
		ContentText:      contentPtr,
		Language:         lang,
		PublishedAt:      raw.PublishedAt,
		CollectedAt:      collected,
		Fingerprint:      fp,
		LicenseProfile:   license,
		Metadata:         sanitizeMetadata(raw.Metadata),
		Metrics:          raw.Metrics,
		Tokens:           tokens,
		Keywords:         keywords,
		Entities:         entities,
		Actions:          actions,
		Locations:        locations,
		Category:         category,
		Region:           region,
	}
}

// CleanText strips HTML, entities and control characters, and collapses
// whitespace. It intentionally keeps Unicode text intact.
func CleanText(v string) string {
	v = html.UnescapeString(v)
	v = tagRE.ReplaceAllString(v, " ")
	v = controlRE.ReplaceAllString(v, "")
	v = spaceRE.ReplaceAllString(v, " ")
	return strings.TrimSpace(v)
}

// ContainsTerm matches a term without substring false positives in Latin text.
// For example "war" must not match "software", and "ai" must not match "said".
// CJK terms use plain substring matching because they have no word boundaries.
func ContainsTerm(text, term string) bool {
	term = strings.ToLower(strings.TrimSpace(term))
	if term == "" {
		return false
	}
	lower := strings.ToLower(text)
	if !isASCII(term) {
		return strings.Contains(lower, term)
	}
	idx := 0
	for {
		j := strings.Index(lower[idx:], term)
		if j < 0 {
			return false
		}
		start, end := idx+j, idx+j+len(term)
		leftOK := start == 0 || !isWordByte(lower[start-1])
		rightOK := end == len(lower) || !isWordByte(lower[end])
		if leftOK && rightOK {
			return true
		}
		idx = start + 1
	}
}

func isASCII(v string) bool {
	for i := 0; i < len(v); i++ {
		if v[i] >= 0x80 {
			return false
		}
	}
	return true
}

func isWordByte(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9')
}

// CanonicalizeURL normalizes scheme/host, removes fragments, default ports,
// trailing slashes and common tracking parameters. It preserves query order
// after sorting so equivalent URLs hash identically.
func CanonicalizeURL(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return raw
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return raw
	}
	host := strings.ToLower(u.Hostname())
	port := u.Port()
	if (scheme == "http" && port == "80") || (scheme == "https" && port == "443") {
		port = ""
	}
	hostname := host
	if port != "" {
		hostname = host + ":" + port
	}
	path := u.EscapedPath()
	path = strings.TrimRight(path, "/")
	if path == "" {
		path = "/"
	}
	q := u.Query()
	for key := range q {
		if trackingKey[strings.ToLower(key)] {
			q.Del(key)
		}
	}
	enc := q.Encode()
	var b strings.Builder
	b.WriteString(scheme)
	b.WriteString("://")
	b.WriteString(hostname)
	b.WriteString(path)
	if enc != "" {
		b.WriteString("?")
		b.WriteString(enc)
	}
	return b.String()
}

// Fingerprint hashes the normalized title, canonical URL, publication day and
// source. A missing publication date is represented as "unknown"; current time
// is never substituted.
func Fingerprint(title, canonicalURL string, published *time.Time, sourceCode string) string {
	day := "unknown"
	if published != nil {
		day = published.UTC().Format("2006-01-02")
	}
	normTitle := normalizeForHash(title)
	sum := sha256.Sum256([]byte(strings.Join([]string{
		strings.ToLower(sourceCode), normTitle, canonicalURL, day,
	}, "|")))
	return "sha256:" + hex.EncodeToString(sum[:])
}

func normalizeForHash(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// DetectLanguage returns a coarse ISO 639-1 code. It is intentionally simple:
// event clustering uses it only as a secondary signal, and item language is
// displayed with a sample-size caveat.
func DetectLanguage(text string) string {
	var han, hiragana, katakana, hangul, cyrillic, arabic, latin int
	for _, r := range text {
		switch {
		case unicode.Is(unicode.Han, r):
			han++
		case unicode.Is(unicode.Hiragana, r):
			hiragana++
		case unicode.Is(unicode.Katakana, r):
			katakana++
		case unicode.Is(unicode.Hangul, r):
			hangul++
		case unicode.Is(unicode.Cyrillic, r):
			cyrillic++
		case unicode.Is(unicode.Arabic, r):
			arabic++
		case unicode.Is(unicode.Latin, r):
			latin++
		}
	}
	total := han + hiragana + katakana + hangul + cyrillic + arabic + latin
	if total == 0 {
		return "und"
	}
	if hangul > total/5 {
		return "ko"
	}
	if hiragana+katakana > total/10 {
		return "ja"
	}
	if han > total/5 {
		// Distinguish traditional/simplified only superficially; both are zh.
		return "zh"
	}
	if cyrillic > total/2 {
		return "ru"
	}
	if arabic > total/2 {
		return "ar"
	}
	lower := " " + strings.ToLower(text) + " "
	stop := []string{" the ", " and ", " of ", " to ", " in ", " is ", " for ", " with ", " on ", " that "}
	hits := 0
	for _, s := range stop {
		if strings.Contains(lower, s) {
			hits++
		}
	}
	if hits >= 2 {
		return "en"
	}
	if latin > total/2 {
		return "und"
	}
	return "und"
}

func normalizeLangCode(v string) string {
	v = strings.ToLower(strings.TrimSpace(v))
	v = strings.ReplaceAll(v, "_", "-")
	if i := strings.Index(v, "-"); i > 0 {
		v = v[:i]
	}
	switch v {
	case "english":
		return "en"
	case "chinese":
		return "zh"
	case "spanish":
		return "es"
	case "french":
		return "fr"
	case "german":
		return "de"
	case "japanese":
		return "ja"
	case "korean":
		return "ko"
	case "russian":
		return "ru"
	case "arabic":
		return "ar"
	}
	if v == "" {
		return "und"
	}
	return v
}

// Tokenize emits lowercase Latin words (length >= 2) and CJK bigrams. Bigrams
// are a pragmatic stand-in for a Chinese segmenter and are only used for
// candidate recall and similarity, never for display.
func Tokenize(text string) []string {
	var tokens []string
	words := wordRE.FindAllString(strings.ToLower(text), -1)
	for _, w := range words {
		w = strings.Trim(w, "'’-")
		if len(w) < 2 || stopwords[w] {
			continue
		}
		tokens = append(tokens, w)
	}
	var cjkRun []rune
	flush := func() {
		if len(cjkRun) == 1 {
			tokens = append(tokens, string(cjkRun))
		}
		for i := 0; i+1 < len(cjkRun); i++ {
			bigram := string(cjkRun[i : i+2])
			if !stopBigrams[bigram] {
				tokens = append(tokens, bigram)
			}
		}
		cjkRun = cjkRun[:0]
	}
	for _, r := range text {
		if unicode.Is(unicode.Han, r) {
			cjkRun = append(cjkRun, r)
			continue
		}
		flush()
	}
	flush()
	return dedupe(tokens)
}

// Keywords returns up to n high-signal tokens: title tokens weighted higher,
// then by frequency. Entity names are added when available.
func Keywords(text string, tokens []string, n int) []string {
	titleTokens := map[string]bool{}
	for _, t := range Tokenize(text) {
		titleTokens[t] = true
	}
	counts := map[string]int{}
	for _, t := range tokens {
		weight := 1
		if titleTokens[t] {
			weight = 2
		}
		counts[t] += weight
	}
	type kv struct {
		k string
		v int
		l int
	}
	all := make([]kv, 0, len(counts))
	for k, v := range counts {
		all = append(all, kv{k: k, v: v, l: len([]rune(k))})
	}
	sort.Slice(all, func(i, j int) bool {
		if all[i].v != all[j].v {
			return all[i].v > all[j].v
		}
		if all[i].l != all[j].l {
			return all[i].l > all[j].l
		}
		return all[i].k < all[j].k
	})
	out := make([]string, 0, n)
	for _, kw := range all {
		if len(out) >= n {
			break
		}
		out = append(out, kw.k)
	}
	return out
}

var locationSet = map[string]string{
	"中国": "CN", "北京": "CN", "上海": "CN", "深圳": "CN", "广州": "CN", "杭州": "CN",
	"香港": "HK", "台湾": "TW", "日本": "JP", "东京": "JP", "美国": "US", "华盛顿": "US",
	"纽约": "US", "硅谷": "US", "英国": "GB", "伦敦": "GB", "法国": "FR", "巴黎": "FR",
	"德国": "DE", "柏林": "DE", "俄罗斯": "RU", "莫斯科": "RU", "印度": "IN", "韩国": "KR",
	"首尔": "KR", "新加坡": "SG", "欧盟": "EU", "欧洲": "EU", "非洲": "AF", "中东": "ME",
	"china": "CN", "beijing": "CN", "shanghai": "CN", "shenzhen": "CN", "hong kong": "HK",
	"taiwan": "TW", "japan": "JP", "tokyo": "JP", "united states": "US", "america": "US",
	"washington": "US", "new york": "US", "silicon valley": "US", "united kingdom": "GB",
	"london": "GB", "france": "FR", "paris": "FR", "germany": "DE", "berlin": "DE",
	"russia": "RU", "moscow": "RU", "india": "IN", "korea": "KR", "seoul": "KR",
	"singapore": "SG", "european union": "EU", "europe": "EU", "middle east": "ME",
}

var actionWords = map[string]string{
	"launch": "launch", "launches": "launch", "launched": "launch",
	"release": "release", "released": "release", "releases": "release",
	"acquire": "acquire", "acquired": "acquire", "acquisition": "acquire",
	"ban": "ban", "banned": "ban", "sue": "lawsuit", "sued": "lawsuit", "lawsuit": "lawsuit",
	"announce": "announce", "announced": "announce", "announces": "announce",
	"rise": "rise", "rises": "rise", "rose": "rise", "surge": "rise", "surges": "rise",
	"fall": "fall", "falls": "fall", "fell": "fall", "drop": "fall", "drops": "fall",
	"partnership": "partnership", "partner": "partnership",
	"election": "election", "war": "conflict", "attack": "conflict",
	"发布": "launch", "推出": "launch", "上线": "launch", "收购": "acquire",
	"起诉": "lawsuit", "诉讼": "lawsuit", "禁止": "ban", "封禁": "ban",
	"宣布": "announce", "增长": "rise", "上涨": "rise", "下跌": "fall", "下降": "fall",
	"合作": "partnership", "融资": "funding", "上市": "ipo", "裁员": "layoff",
	"战争": "conflict", "袭击": "conflict", "选举": "election",
}

// categoryOrder keeps classification deterministic when two categories have
// the same number of keyword hits; Go map iteration order is random. Specific
// topic categories come before broad ones such as world and society.
var categoryOrder = []string{
	"tech", "finance", "policy", "health", "sports", "entertainment",
	"gaming", "pets", "lifestyle", "education", "science", "world",
	"society",
}

var categoryWords = map[string][]string{
	"tech": {
		"ai", "人工智能", "大模型", "智能体", "agent", "llm", "gpt", "openai", "claude", "anthropic",
		"deepseek", "gemini", "chatgpt", "codex", "cursor", "mcp", "算力", "芯片", "半导体", "gpu",
		"英伟达", "nvidia", "amd", "intel", "英特尔", "高通", "台积电", "中芯国际", "华为", "鸿蒙",
		"苹果", "apple", "iphone", "ipad", "ios", "macos", "android", "安卓", "微软", "microsoft",
		"谷歌", "google", "meta", "字节跳动", "腾讯", "阿里", "蚂蚁", "百度", "机器人", "人形机器人",
		"自动驾驶", "智驾", "无人机", "云计算", "cloud", "database", "数据库", "postgres", "linux",
		"kernel", "software", "软件", "developer", "开发者", "开源", "open source", "github",
		"startup", "科技", "互联网", "模型", "网络安全", "cybersecurity", "数据泄露", "漏洞", "黑客",
		"saas", "编程", "代码", "算法", "数码", "手机", "电脑", "操作系统", "app", "silicon valley",
	},
	"finance": {
		"stock", "stocks", "shares", "股票", "股市", "a股", "港股", "美股", "中概股", "股民", "大盘",
		"创业板", "科创板", "沪指", "深指", "上证", "纳斯达克", "nasdaq", "标普", "道琼斯", "wall street",
		"market", "市场", "finance", "金融", "财经", "bank", "银行", "央行", "美联储", "fed", "federal reserve",
		"降息", "加息", "利率", "汇率", "人民币", "美元", "黄金", "金价", "原油", "油价", "大宗商品",
		"大额存单", "存款", "基金", "债券", "国债", "券商", "保险", "财报", "营收", "利润", "earnings",
		"revenue", "估值", "市值", "并购", "收购", "上市", "港交所", "ipo", "融资", "创投", "vc",
		"economy", "经济", "gdp", "cpi", "pmi", "inflation", "通胀", "通缩", "贸易", "进出口", "外贸",
		"消费", "零售", "电商", "楼市", "房价", "房地产", "地产", "bitcoin", "比特币", "crypto", "etf",
		"billion", "trillion", "投资", "资本", "债市", "期货", "涨停", "跌停", "大涨", "大跌", "反弹",
	},
	"policy": {
		"government", "政府", "国务院", "部委", "商务部", "工信部", "发改委", "财政部", "证监会", "医保局",
		"外交部", "国防部", "最高法", "最高检", "中央", "总书记", "总理", "政策", "policy", "regulation",
		"监管", "law", "法律", "立法", "法规", "条例", "管理办法", "征求意见稿", "新规", "试点", "补贴",
		"国补", "以旧换新", "反垄断", "合规", "审查", "election", "选举", "大选", "congress", "议会",
		"白宫", "white house", "senate", "parliament", "tariff", "tariffs", "关税", "法案", "人大", "政协",
	},
	"society": {
		"society", "police", "crime", "court", "accident", "protest", "社会", "民生", "警方", "公安",
		"法院", "检察院", "犯罪", "案件", "诈骗", "维权", "投诉", "消费者", "整改", "通报", "调查",
		"曝光", "辱骂", "冲突", "事故", "火灾", "地震", "台风", "暴雨", "救援", "消防", "社区", "治安",
		"抗议", "职场", "裁员", "加班", "工资", "社保", "医保", "养老", "退休", "婚姻", "生育", "高铁",
		"地铁", "航班", "交通", "外卖", "快递", "食品安全", "假冒", "直播间", "网红", "博主", "热议",
	},
	"world": {
		"international", "geopolitics", "diplomacy", "diplomatic", "sanction", "sanctions", "treaty",
		"embassy", "united nations", "war", "conflict", "ceasefire", "nato", "g20", "apec", "summit",
		"国际", "外交", "制裁", "联合国", "安理会", "大使馆", "地缘", "战争", "冲突", "停火", "峰会",
		"条约", "俄乌", "乌克兰", "ukraine", "俄罗斯", "russia", "中东", "以色列", "israel", "加沙", "gaza",
		"伊朗", "iran", "朝鲜", "韩国", "日本", "欧盟", "欧洲", "北约", "东盟", "亚太", "边境", "军演",
	},
	"health": {
		"health", "健康", "hospital", "医院", "医生", "患者", "virus", "病毒", "vaccine", "疫苗",
		"disease", "疾病", "covid", "流感", "癌症", "医药", "制药", "新药", "临床", "medical", "医疗", "fda",
	},
	"sports": {
		"sport", "sports", "体育", "football", "soccer", "足球", "国足", "中超", "英超", "欧冠", "世界杯",
		"basketball", "篮球", "nba", "cba", "olympic", "奥运", "冬奥", "亚运", "全运", "match", "比赛",
		"乒乓球", "羽毛球", "网球", "游泳", "田径", "马拉松", "f1", "冠军", "金牌", "夺冠", "绝杀",
	},
	"entertainment": {
		"movie", "film", "电影", "music", "音乐", "celebrity", "明星", "concert", "演出", "演唱会",
		"tv", "drama", "电视剧", "剧集", "热播", "上映", "综艺", "票房", "艺人", "演员", "歌手", "导演",
		"春晚", "颁奖", "奥斯卡", "红毯", "官宣", "粉丝", "偶像", "动漫", "二次元", "纪录片", "工作室",
	},
	"gaming": {
		"game", "gaming", "esports", "游戏", "电竞", "lpl", "主机", "手游", "网游", "steam",
		"playstation", "ps5", "xbox", "nintendo", "任天堂", "黑神话", "王者荣耀", "原神", "gta",
	},
	"pets": {
		"pet", "pets", "宠物", "萌宠", "猫咪", "狗狗", "铲屎官", "领养", "兽医", "猫粮", "狗粮",
		"小猫", "小狗", "animal", "动物", "panda", "熊猫",
	},
	"lifestyle": {
		"food", "recipe", "travel", "tourism", "car", "automobile", "ev", "fashion", "美食", "旅游",
		"旅行", "景区", "免签", "出境游", "机票", "酒店", "汽车", "新车", "新能源汽车", "电动车", "车展",
		"比亚迪", "小米汽车", "理想汽车", "蔚来", "小鹏", "问界", "家居", "家电", "穿搭", "露营",
		"咖啡", "奶茶", "餐厅", "菜谱", "二手", "生活方式",
	},
	"education": {
		"education", "school", "university", "college", "student", "exam", "admission", "教育", "教育部",
		"学校", "大学", "高校", "学生", "老师", "教师", "高考", "考研", "留学", "课程", "招生", "校园", "学位",
	},
	"science": {
		"science", "scientific", "research", "space", "nasa", "spacex", "physics", "biology", "astronomy",
		"科学", "科研", "研究", "太空", "航天", "火箭", "卫星", "月球", "火星", "物理", "生物", "天文",
		"论文", "实验", "量子", "核聚变", "气候", "环保", "碳中和",
	},
}

// DetectCategory returns a coarse category; "general" is the honest fallback.
func DetectCategory(lowerText string) string {
	best := "general"
	bestHits := 0
	for _, cat := range categoryOrder {
		hits := 0
		for _, w := range categoryWords[cat] {
			if ContainsTerm(lowerText, w) {
				hits++
			}
		}
		if hits > bestHits {
			best = cat
			bestHits = hits
		}
	}
	return best
}

// ExtractEntities uses deterministic surface patterns. Confidence is low by
// design; entities are clustering hints, not asserted facts.
func ExtractEntities(text string) []Entity {
	var out []Entity
	add := func(typ, name string, conf float64) {
		name = strings.TrimSpace(name)
		if len([]rune(name)) < 2 {
			return
		}
		for _, e := range out {
			if e.Type == typ && strings.EqualFold(e.Name, name) {
				return
			}
		}
		out = append(out, Entity{Type: typ, Name: name, Confidence: conf})
	}
	// Quoted topics: 「…」 “…” 《…》.
	for _, pair := range [][2]string{{"「", "」"}, {"“", "”"}, {"《", "》"}, {"\"", "\""}} {
		parts := strings.Split(text, pair[0])
		for i := 1; i < len(parts); i++ {
			if idx := strings.Index(parts[i], pair[1]); idx > 0 {
				name := parts[i][:idx]
				if len([]rune(name)) >= 2 && len([]rune(name)) <= 40 {
					add("topic", name, 0.6)
				}
			}
		}
	}
	// Hashtags / cashtags.
	for _, field := range strings.Fields(text) {
		if strings.HasPrefix(field, "#") && len([]rune(field)) > 2 {
			add("topic", strings.Trim(field, "#,.;:!?，。；：！？"), 0.7)
		}
	}
	// Capitalized Latin sequences of 2-4 words.
	words := strings.Fields(text)
	var seq []string
	flushSeq := func() {
		if len(seq) >= 1 {
			name := strings.Join(seq, " ")
			if len(name) >= 3 {
				add("mention", name, 0.45)
			}
		}
		seq = nil
	}
	for _, w := range words {
		clean := strings.Trim(w, ".,;:!?()[]{}'\"，。；：！？（）「」“”")
		if clean == "" {
			flushSeq()
			continue
		}
		r, _ := utf8FirstRune(clean)
		if unicode.IsUpper(r) {
			seq = append(seq, clean)
			if len(seq) >= 4 {
				flushSeq()
			}
			continue
		}
		flushSeq()
	}
	flushSeq()
	// Known high-signal organizations, markets, and tech/news entities so
	// different outlets covering the same story share canonical entity names.
	for _, ent := range knownEntities {
		if ContainsTerm(text, ent.term) {
			add(ent.typ, ent.canonical, 0.72)
		}
	}
	// Chinese organization/location suffix heuristic.
	for loc := range locationSet {
		if ContainsTerm(text, loc) {
			typ := "location"
			add(typ, loc, 0.65)
		}
	}
	for _, suffix := range []string{"公司", "集团", "科技", "大学", "银行", "政府", "研究院", "实验室", "平台"} {
		idx := 0
		for {
			j := strings.Index(text[idx:], suffix)
			if j < 0 {
				break
			}
			end := idx + j + len(suffix)
			start := end - len(suffix)
			for start > 0 {
				r, size := utf8LastRune(text[:start])
				if !unicode.Is(unicode.Han, r) {
					break
				}
				start -= size
				if end-start > 30 {
					break
				}
			}
			name := strings.TrimSpace(text[start:end])
			if len([]rune(name)) >= 3 {
				add("organization", name, 0.55)
			}
			idx = end
			if idx >= len(text) {
				break
			}
		}
	}
	seen := map[string]bool{}
	dedup := out[:0]
	for _, e := range out {
		key := e.Type + "|" + strings.ToLower(e.Name)
		if seen[key] {
			continue
		}
		seen[key] = true
		dedup = append(dedup, e)
	}
	return dedup
}

// ExtractLocations returns known locations mentioned in the text.
func ExtractLocations(text string) []string {
	lower := strings.ToLower(text)
	var out []string
	for loc := range locationSet {
		if ContainsTerm(lower, loc) {
			out = append(out, loc)
		}
	}
	sort.Strings(out)
	return out
}

// ExtractActions returns canonical action labels found in the text.
func ExtractActions(lowerText string) []string {
	seen := map[string]bool{}
	var out []string
	for word, action := range actionWords {
		if ContainsTerm(lowerText, word) && !seen[action] {
			seen[action] = true
			out = append(out, action)
		}
	}
	sort.Strings(out)
	return out
}

// RegionForMetadata maps source metadata/language to a coarse region.
func regionForMetadata(meta map[string]any, lang string) string {
	if meta != nil {
		for _, key := range []string{"source_country", "country", "region"} {
			if v, ok := meta[key].(string); ok && strings.TrimSpace(v) != "" {
				if code := regionForCountry(v); code != "" {
					return code
				}
			}
		}
	}
	if lang == "zh" {
		return "CN"
	}
	return ""
}

func regionForCountry(v string) string {
	v = strings.ToLower(strings.TrimSpace(v))
	switch {
	case strings.Contains(v, "china"):
		return "CN"
	case strings.Contains(v, "united states"), v == "us", v == "usa", strings.Contains(v, "america"):
		return "US"
	case strings.Contains(v, "united kingdom"), strings.Contains(v, "britain"), v == "uk":
		return "GB"
	case strings.Contains(v, "japan"):
		return "JP"
	case strings.Contains(v, "korea"):
		return "KR"
	case strings.Contains(v, "india"):
		return "IN"
	case strings.Contains(v, "germany"):
		return "DE"
	case strings.Contains(v, "france"):
		return "FR"
	case strings.Contains(v, "russia"):
		return "RU"
	case strings.Contains(v, "singapore"):
		return "SG"
	case strings.Contains(v, "hong kong"):
		return "HK"
	case strings.Contains(v, "taiwan"):
		return "TW"
	}
	return ""
}

func regionForLocation(loc string) string {
	if code, ok := locationSet[strings.ToLower(loc)]; ok {
		return code
	}
	if code, ok := locationSet[loc]; ok {
		return code
	}
	return ""
}

func firstLocation(locs []string) string {
	if len(locs) > 0 {
		return locs[0]
	}
	return ""
}

func sanitizeMetadata(meta map[string]any) map[string]any {
	if len(meta) == 0 {
		return map[string]any{}
	}
	out := make(map[string]any, len(meta))
	for k, v := range meta {
		switch k {
		case "cookie", "cookies", "authorization", "token", "password", "set-cookie":
			continue
		}
		out[k] = v
	}
	return out
}

func truncateRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

func dedupe(in []string) []string {
	seen := make(map[string]bool, len(in))
	out := make([]string, 0, len(in))
	for _, v := range in {
		if seen[v] {
			continue
		}
		seen[v] = true
		out = append(out, v)
	}
	return out
}

func utf8FirstRune(s string) (rune, int) {
	for _, r := range s {
		return r, len(string(r))
	}
	return 0, 0
}

func utf8LastRune(s string) (rune, int) {
	var last rune
	size := 0
	for _, r := range s {
		last = r
		size = len(string(r))
	}
	return last, size
}

var stopwords = map[string]bool{
	"the": true, "and": true, "for": true, "are": true, "but": true, "not": true,
	"you": true, "all": true, "any": true, "can": true, "has": true, "had": true,
	"was": true, "were": true, "will": true, "with": true, "this": true, "that": true,
	"from": true, "they": true, "have": true, "been": true, "their": true, "its": true,
	"about": true, "into": true, "over": true, "after": true, "before": true,
	"more": true, "than": true, "then": true, "them": true, "these": true, "those": true,
	"your": true, "our": true, "his": true, "her": true, "who": true, "what": true,
	"when": true, "where": true, "why": true, "how": true, "new": true, "says": true,
	"said": true, "one": true, "two": true, "out": true, "now": true, "just": true,
	"also": true, "via": true, "per": true, "www": true, "com": true, "http": true,
	"https": true,
}

var knownEntities = []struct {
	term      string
	canonical string
	typ       string
}{
	{"openai", "OpenAI", "organization"},
	{"anthropic", "Anthropic", "organization"},
	{"claude", "Claude", "product"},
	{"deepseek", "DeepSeek", "organization"},
	{"chatgpt", "ChatGPT", "product"},
	{"gemini", "Gemini", "product"},
	{"nvidia", "NVIDIA", "organization"},
	{"英伟达", "NVIDIA", "organization"},
	{"apple", "Apple", "organization"},
	{"苹果", "Apple", "organization"},
	{"google", "Google", "organization"},
	{"谷歌", "Google", "organization"},
	{"microsoft", "Microsoft", "organization"},
	{"微软", "Microsoft", "organization"},
	{"tesla", "Tesla", "organization"},
	{"特斯拉", "Tesla", "organization"},
	{"spacex", "SpaceX", "organization"},
	{"华为", "华为", "organization"},
	{"小米", "小米", "organization"},
	{"比亚迪", "比亚迪", "organization"},
	{"腾讯", "腾讯", "organization"},
	{"阿里", "阿里巴巴", "organization"},
	{"阿里巴巴", "阿里巴巴", "organization"},
	{"字节跳动", "字节跳动", "organization"},
	{"蚂蚁", "蚂蚁集团", "organization"},
	{"百度", "百度", "organization"},
	{"美团", "美团", "organization"},
	{"京东", "京东", "organization"},
	{"宁德时代", "宁德时代", "organization"},
	{"中芯国际", "中芯国际", "organization"},
	{"台积电", "台积电", "organization"},
	{"a股", "A股", "topic"},
	{"创业板", "创业板", "topic"},
	{"港股", "港股", "topic"},
	{"美股", "美股", "topic"},
	{"中概股", "中概股", "topic"},
	{"美联储", "美联储", "organization"},
	{"央行", "中国人民银行", "organization"},
	{"人民银行", "中国人民银行", "organization"},
	{"证监会", "证监会", "organization"},
	{"商务部", "商务部", "organization"},
	{"医保局", "医保局", "organization"},
	{"大额存单", "大额存单", "topic"},
	{"三只松鼠", "三只松鼠", "organization"},
	{"广州车展", "广州车展", "topic"},
	{"人形机器人", "人形机器人", "topic"},
	{"自动驾驶", "自动驾驶", "topic"},
	{"新能源汽车", "新能源汽车", "topic"},
	{"俄乌", "俄乌冲突", "topic"},
	{"加沙", "加沙局势", "topic"},
}

var stopBigrams = map[string]bool{
	"的了": true, "我们": true, "他们": true, "这个": true, "那个": true,
	"一个": true, "以及": true, "但是": true, "因为": true, "所以": true,
	"可以": true, "没有": true, "已经": true, "将会": true, "正在": true,
	"今天": true, "今日": true, "最新": true, "消息": true, "回应": true,
	"热搜": true, "曝光": true, "网友": true, "官方": true, "报道": true,
	"视频": true, "刚刚": true, "突发": true, "如何": true, "什么": true,
	"自己": true, "可能": true, "表示": true, "认为": true, "出现": true,
	"进行": true, "开始": true, "成为": true, "目前": true, "相关": true,
	"关于": true, "其中": true, "同时": true, "此外": true, "据悉": true,
	"显示": true, "数据": true, "百度": true, "微博": true, "抖音": true,
}
