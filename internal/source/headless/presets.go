package headless

import (
	"encoding/json"
	"fmt"
)

// Preset defines default target URL, wait parameters, and an in-page JS
// extraction script for a known website.
type Preset struct {
	Name         string
	DefaultURL   string
	WaitSelector string
	WaitMS       int
	ScrollTimes  int
	Language     string
	Attribution  string
	ExtractJS    string
}

var builtInPresets = map[string]Preset{
	"weibo": {
		Name:         "weibo",
		DefaultURL:   "https://s.weibo.com/top/summary",
		WaitSelector: "#pl_top_realtimehot table tbody tr",
		WaitMS:       2500,
		ScrollTimes:  0,
		Language:     "zh",
		Attribution:  "微博热搜 (无头浏览器渲染)",
		ExtractJS: `(() => {
			const rows = Array.from(document.querySelectorAll('#pl_top_realtimehot table tbody tr, table tbody tr'));
			const out = [];
			for (const tr of rows) {
				const tdTitle = tr.querySelector('td.td-02') || tr.querySelector('td:nth-child(2)');
				if (!tdTitle) continue;
				const a = tdTitle.querySelector('a');
				if (!a) continue;
				const title = (a.innerText || a.textContent || '').trim();
				if (!title) continue;
				const href = a.getAttribute('href') || '';
				if (href.includes('javascript:void') || href.includes('band_ad') || href.includes('top_ad') || href.includes('Refer=top_ad')) continue;
				const tdRank = tr.querySelector('td.td-01');
				const rankText = tdRank ? (tdRank.innerText || '').trim() : '';
				// Skip promoted ad slots marked with a bullet dot or ad badge.
				if (rankText === '•' || rankText === '·' || tr.querySelector('.icon-txt-ad')) continue;
				const spanHeat = tdTitle.querySelector('span');
				const scoreText = spanHeat ? (spanHeat.innerText || '').trim() : '';
				const tdTag = tr.querySelector('td.td-03');
				const tag = tdTag ? (tdTag.innerText || '').trim() : '';
				if (tag === '商' || tag === '荐' || tag === '广告') continue;
				let url = '';
				try {
					url = href ? new URL(href, window.location.origin).href : '';
				} catch (_) {
					url = '';
				}
				if (!url) {
					url = 'https://s.weibo.com/weibo?q=' + encodeURIComponent('#' + title + '#');
				}
				const rank = parseInt(rankText, 10) || 0;
				const pinned = !rank && (rankText === '' || tr.querySelector('.icon-top') !== null);
				out.push({
					title,
					url,
					score_text: scoreText,
					rank: rank || (out.length + 1),
					tag,
					pinned,
					summary: scoreText ? ('微博热搜：' + title + '（热度 ' + scoreText + (tag ? ' · ' + tag : '') + '）') : ('微博热搜：' + title)
				});
			}
			return out;
		})()`,
	},
	"baidu_hot": {
		Name:         "baidu_hot",
		DefaultURL:   "https://top.baidu.com/board?tab=realtime",
		WaitSelector: `a[href*="baidu.com/s"], [class*="category-wrap"]`,
		WaitMS:       2000,
		ScrollTimes:  0,
		Language:     "zh",
		Attribution:  "百度热搜 (无头浏览器渲染)",
		ExtractJS: `(() => {
			const out = [];
			const seen = new Set();
			const pushItem = (title, url, summary, scoreText, tag, rank) => {
				title = (title || '').replace(/\s+/g, ' ').trim();
				if (!title || title.length < 2 || seen.has(title)) return;
				seen.add(title);
				if (!url) {
					url = 'https://www.baidu.com/s?wd=' + encodeURIComponent(title);
				}
				summary = (summary || '').replace(/查看更多>?\s*$/, '').trim();
				out.push({
					title,
					url,
					summary: summary || ('百度热搜：' + title),
					score_text: (scoreText || '').trim(),
					tag: (tag || '').trim(),
					rank: rank || (out.length + 1)
				});
			};

			// 1. Legacy layout: [class*="category-wrap"]
			const legacyCards = document.querySelectorAll('[class*="category-wrap"]');
			legacyCards.forEach((card, idx) => {
				const titleEl = card.querySelector('[class*="c-single-text-ellipsis"], [class*="title"]');
				const title = titleEl ? (titleEl.innerText || titleEl.textContent || '').trim() : '';
				if (!title) return;
				const descEl = card.querySelector('[class*="hot-desc"], [class*="desc"]');
				const summary = descEl ? (descEl.innerText || descEl.textContent || '').trim() : '';
				const scoreEl = card.querySelector('[class*="hot-index"]');
				const scoreText = scoreEl ? (scoreEl.innerText || scoreEl.textContent || '').trim() : '';
				const tagEl = card.querySelector('[class*="hot-tag"]');
				const tag = tagEl ? (tagEl.innerText || tagEl.textContent || '').trim() : '';
				const a = card.querySelector('a[href]');
				let url = '';
				if (a && a.getAttribute('href')) {
					try { url = new URL(a.getAttribute('href'), window.location.origin).href; } catch (_) {}
				}
				pushItem(title, url, summary, scoreText, tag, idx + 1);
			});

			// 2. Current CSS-module layout: [class*="row_"] containing a[class*="body_"] or a[href*="baidu.com/s"]
			if (out.length === 0) {
				const rows = document.querySelectorAll('[class*="row_"], [class*="list_"] > div');
				rows.forEach((row) => {
					const bodyLink = row.querySelector('a[class*="body_"]') ||
						Array.from(row.querySelectorAll('a[href*="baidu.com/s"]')).find(a => (a.innerText || '').trim().length > 1);
					if (!bodyLink) return;
					const lines = (bodyLink.innerText || '').split('\n').map(s => s.trim()).filter(Boolean);
					if (lines.length === 0) return;
					let rank = 0;
					let titleIdx = 0;
					if (/^\d+$/.test(lines[0]) && lines.length >= 2) {
						rank = parseInt(lines[0], 10) || 0;
						titleIdx = 1;
					}
					const title = lines[titleIdx] || '';
					const summary = lines.slice(titleIdx + 1).join(' ');
					const rowText = (row.innerText || '');
					const heatMatch = rowText.match(/([\d.,]+\s*[万亿]?)\s*热搜指数/) || rowText.match(/([\d.,]+\s*[万亿])/);
					const scoreText = heatMatch ? heatMatch[1] : '';
					let url = '';
					const href = bodyLink.getAttribute('href') || '';
					if (href) {
						try { url = new URL(href, window.location.origin).href; } catch (_) {}
					}
					pushItem(title, url, summary, scoreText, '', rank);
				});
			}

			// 3. Final resilient fallback: any non-empty baidu.com/s link on the board
			if (out.length === 0) {
				document.querySelectorAll('a[href*="baidu.com/s"]').forEach((a) => {
					const lines = (a.innerText || '').split('\n').map(s => s.trim()).filter(Boolean);
					if (lines.length === 0) return;
					let title = lines[0];
					let summary = lines.slice(1).join(' ');
					if (/^\d+$/.test(title) && lines.length >= 2) {
						title = lines[1];
						summary = lines.slice(2).join(' ');
					}
					let url = '';
					try { url = new URL(a.getAttribute('href'), window.location.origin).href; } catch (_) {}
					pushItem(title, url, summary, '', '', 0);
				});
			}
			return out;
		})()`,
	},
	"douyin": {
		Name:         "douyin",
		DefaultURL:   "https://www.douyin.com/hot",
		WaitSelector: `a[href*="/hot/"], [class*="hot-item"], ul li`,
		WaitMS:       3500,
		ScrollTimes:  1,
		Language:     "zh",
		Attribution:  "抖音热榜 (无头浏览器渲染)",
		ExtractJS: `(() => {
			const out = [];
			const seen = new Set();
			const links = document.querySelectorAll('a[href*="/hot/"], a[href*="/search/"]');
			links.forEach((a) => {
				const h3 = a.querySelector('h3, span, p');
				const title = ((h3 ? h3.innerText : a.innerText) || '').split('\n')[0].trim();
				if (!title || title.length < 3 || seen.has(title)) return;
				seen.add(title);
				let url = '';
				try { url = new URL(a.getAttribute('href'), window.location.origin).href; } catch (_) {}
				const parent = a.closest('li') || a.parentElement;
				const fullText = parent ? (parent.innerText || '') : '';
				const heatMatch = fullText.match(/([\d.,]+\s*[万亿]?)\s*热度/);
				const scoreText = heatMatch ? heatMatch[1] : '';
				out.push({
					title,
					url,
					score_text: scoreText,
					rank: out.length + 1,
					summary: scoreText ? ('抖音热榜：' + title + '（热度 ' + scoreText + '）') : ('抖音热榜：' + title)
				});
			});
			return out;
		})()`,
	},
	"36kr": {
		Name:         "36kr",
		DefaultURL:   "https://36kr.com/newsflashes",
		WaitSelector: `.newsflash-item, .kr-shadow-content, a[href*="/newsflashes/"]`,
		WaitMS:       2500,
		ScrollTimes:  1,
		Language:     "zh",
		Attribution:  "36氪快讯 (无头浏览器渲染)",
		ExtractJS: `(() => {
			const out = [];
			const seen = new Set();
			const items = document.querySelectorAll('.newsflash-item, .flow-item, .article-item-info');
			items.forEach((el) => {
				const titleEl = el.querySelector('.item-title, .article-item-title, a[href*="/newsflashes/"], a[href*="/p/"]');
				const title = titleEl ? (titleEl.innerText || titleEl.textContent || '').trim() : '';
				if (!title || seen.has(title)) return;
				seen.add(title);
				const descEl = el.querySelector('.item-desc, .article-item-description, p');
				const summary = descEl ? (descEl.innerText || descEl.textContent || '').trim() : '';
				const linkEl = (titleEl && titleEl.tagName === 'A') ? titleEl : el.querySelector('a[href]');
				let url = '';
				if (linkEl && linkEl.getAttribute('href')) {
					try { url = new URL(linkEl.getAttribute('href'), window.location.origin).href; } catch (_) {}
				}
				out.push({
					title,
					url,
					summary,
					rank: out.length + 1
				});
			});
			return out;
		})()`,
	},
}

// PresetNames returns the list of built-in zero-auth headless browser preset names.
func PresetNames() []string {
	return []string{"weibo", "baidu_hot", "douyin", "36kr", "generic"}
}

// buildGenericExtractJS builds a safe, parameterized in-page extraction script
// for arbitrary websites using operator-configured CSS selectors.
func buildGenericExtractJS(itemSel, titleSel, linkSel, summarySel, scoreSel, timeSel string) string {
	spec := map[string]string{
		"item":    itemSel,
		"title":   titleSel,
		"link":    linkSel,
		"summary": summarySel,
		"score":   scoreSel,
		"time":    timeSel,
	}
	raw, _ := json.Marshal(spec)
	return fmt.Sprintf(`(() => {
		const cfg = %s;
		const out = [];
		const seen = new Set();
		const textOf = (el) => (el ? (el.innerText || el.textContent || '').replace(/\s+/g, ' ').trim() : '');
		const resolveURL = (href) => {
			if (!href) return '';
			try { return new URL(href, window.location.href).href; } catch (_) { return ''; }
		};
		let nodes = [];
		if (cfg.item) {
			nodes = Array.from(document.querySelectorAll(cfg.item));
		} else {
			nodes = Array.from(document.querySelectorAll('article, main li, .item, h2 a, h3 a'));
		}
		for (const node of nodes) {
			const titleEl = cfg.title ? node.querySelector(cfg.title) : (node.querySelector('h1,h2,h3,h4,a') || node);
			const title = textOf(titleEl);
			if (!title || title.length < 2) continue;
			const linkEl = cfg.link ? node.querySelector(cfg.link) : (node.tagName === 'A' ? node : (titleEl && titleEl.tagName === 'A' ? titleEl : node.querySelector('a[href]')));
			const url = linkEl ? resolveURL(linkEl.getAttribute('href')) : window.location.href;
			const key = url + '|' + title;
			if (seen.has(key)) continue;
			seen.add(key);
			const summary = cfg.summary ? textOf(node.querySelector(cfg.summary)) : '';
			const scoreText = cfg.score ? textOf(node.querySelector(cfg.score)) : '';
			const timeText = cfg.time ? textOf(node.querySelector(cfg.time)) : '';
			out.push({
				title,
				url,
				summary,
				score_text: scoreText,
				published_at: timeText,
				rank: out.length + 1
			});
		}
		return out;
	})()`, string(raw))
}
