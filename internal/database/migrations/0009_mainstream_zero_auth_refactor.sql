-- Refactor TrendRadar to a zero-authentication mainstream news & hot-list roster.
--
-- 1. Remove all sources requiring API keys, OAuth tokens, paid third-party
--    credentials, personal login Cookies, or generating non-news noise
--    (encyclopedia bios, git repos, unstable datasets, redundant feeds).
-- 2. Clean up orphaned items, runs, jobs, and events that only belonged to the
--    removed sources so the dashboard and radar immediately reflect the new
--    mainstream news strategy.
-- 3. Upsert and enable 15 verified zero-auth mainstream China + Global news and
--    real-time hot-list sources out of the box.

-- Step 1: Delete removed sources and their dependent rows.
DELETE FROM jobs
WHERE source_id IN (
  SELECT id FROM sources WHERE code IN (
    'youtube', 'weibo_socialtoai', 'zhihu_socialtoai', 'douyin_socialtoai', 'xiaohongshu_socialtoai',
    'zhihu', 'xiaohongshu', 'wikipedia', 'github', 'gdelt', 'mastodon', 'rss',
    'people_cn', 'oschina', 'solidot', 'leiphone', 'geekpark', 'ifanr', 'sspai'
  )
);

DELETE FROM source_runs
WHERE source_id IN (
  SELECT id FROM sources WHERE code IN (
    'youtube', 'weibo_socialtoai', 'zhihu_socialtoai', 'douyin_socialtoai', 'xiaohongshu_socialtoai',
    'zhihu', 'xiaohongshu', 'wikipedia', 'github', 'gdelt', 'mastodon', 'rss',
    'people_cn', 'oschina', 'solidot', 'leiphone', 'geekpark', 'ifanr', 'sspai'
  )
);

DELETE FROM source_items
WHERE source_id IN (
  SELECT id FROM sources WHERE code IN (
    'youtube', 'weibo_socialtoai', 'zhihu_socialtoai', 'douyin_socialtoai', 'xiaohongshu_socialtoai',
    'zhihu', 'xiaohongshu', 'wikipedia', 'github', 'gdelt', 'mastodon', 'rss',
    'people_cn', 'oschina', 'solidot', 'leiphone', 'geekpark', 'ifanr', 'sspai'
  )
);

DELETE FROM sources
WHERE code IN (
  'youtube', 'weibo_socialtoai', 'zhihu_socialtoai', 'douyin_socialtoai', 'xiaohongshu_socialtoai',
  'zhihu', 'xiaohongshu', 'wikipedia', 'github', 'gdelt', 'mastodon', 'rss',
  'people_cn', 'oschina', 'solidot', 'leiphone', 'geekpark', 'ifanr', 'sspai'
);

-- Clean up events that no longer have any linked source_items after source removal.
DELETE FROM events e
WHERE NOT EXISTS (
  SELECT 1 FROM event_items ei WHERE ei.event_id = e.id
);

-- Recompute counts on any remaining events that lost partial items.
UPDATE events e
SET item_count = st.items,
    source_count = st.sources,
    updated_at = now()
FROM (
  SELECT ei.event_id,
         count(*)::int AS items,
         count(DISTINCT si.source_id)::int AS sources
  FROM event_items ei
  JOIN source_items si ON si.id = ei.source_item_id
  GROUP BY ei.event_id
) st
WHERE e.id = st.event_id
  AND (e.item_count <> st.items OR e.source_count <> st.sources);

-- Step 2: Upsert and enable the 15 curated zero-auth mainstream sources.
INSERT INTO sources
  (code, name, access_method, terms_url, authorization_status,
   automated_access_allowed, storage_allowed, attribution_required,
   enabled, schedule_seconds, schedule_type, schedule_timezone,
   config, reviewer_notes, reviewed_at, next_run_at)
VALUES
  -- 国内权威新闻与综合
  ('chinanews', '中国新闻网', 'rss', 'https://www.chinanews.com.cn/', 'approved',
   true, true, true, true, 900, 'interval', 'Asia/Shanghai',
   '{"feeds":["https://www.chinanews.com.cn/rss/scroll-news.xml"],"group":"cn_news"}'::jsonb,
   '国内主流权威滚动新闻源（免认证 RSS）。', now(), now()),

  ('xinhua', '新华网·时政', 'rss', 'https://www.xinhuanet.com/', 'approved',
   true, true, true, true, 1800, 'interval', 'Asia/Shanghai',
   '{"feeds":["https://www.xinhuanet.com/politics/news_politics.xml"],"group":"cn_news"}'::jsonb,
   '国内权威政经与政策新闻源（免认证 RSS）。', now(), now()),

  ('thepaper', '澎湃新闻', 'rss', 'https://www.thepaper.cn/', 'approved',
   true, true, true, true, 1200, 'interval', 'Asia/Shanghai',
   '{"feeds":["https://feedx.net/rss/thepaper.xml"],"group":"cn_news"}'::jsonb,
   '国内主流时政、社会与深度商业新闻源（免认证 RSS）。', now(), now()),

  -- 国内科技与财经商业
  ('36kr', '36氪快讯', 'headless_browser', 'https://36kr.com/newsflashes', 'approved',
   true, true, true, true, 1200, 'interval', 'Asia/Shanghai',
   '{"preset":"36kr","url":"https://36kr.com/newsflashes","wait_selector":".newsflash-item, .kr-shadow-content","wait_ms":2500,"scroll_times":1,"limit":40,"language":"zh","group":"cn_tech_finance"}'::jsonb,
   '国内科技、创投、财经与商业实时快讯（免登录无头浏览器渲染）。', now(), now()),

  ('tmtpost', '钛媒体', 'rss', 'https://www.tmtpost.com/', 'approved',
   true, true, true, true, 1800, 'interval', 'Asia/Shanghai',
   '{"feeds":["https://www.tmtpost.com/rss"],"group":"cn_tech_finance"}'::jsonb,
   '国内主流科技与财经商业深度资讯（免认证 RSS）。', now(), now()),

  ('ithome', 'IT之家', 'rss', 'https://www.ithome.com/', 'approved',
   true, true, true, true, 1200, 'interval', 'Asia/Shanghai',
   '{"feeds":["https://www.ithome.com/rss/"],"group":"cn_tech_finance"}'::jsonb,
   '国内科技、AI、消费电子与新能源汽车热点资讯（免认证 RSS，自动过滤优惠推广）。', now(), now()),

  ('infoq_cn', 'InfoQ 中文', 'rss', 'https://www.infoq.cn/', 'approved',
   true, true, true, true, 1800, 'interval', 'Asia/Shanghai',
   '{"feeds":["https://www.infoq.cn/feed"],"group":"cn_tech_finance"}'::jsonb,
   '国内软件工程、AI 架构与云计算主流技术媒体（免认证 RSS）。', now(), now()),

  -- 国内免登录实时热榜（无头浏览器）
  ('baidu_hot', '百度热搜', 'headless_browser', 'https://top.baidu.com/board?tab=realtime', 'approved',
   true, true, true, true, 1200, 'interval', 'Asia/Shanghai',
   '{"preset":"baidu_hot","url":"https://top.baidu.com/board?tab=realtime","wait_selector":"a[href*=\"baidu.com/s\"], [class*=\"category-wrap\"]","wait_ms":2000,"limit":50,"language":"zh","group":"cn_hotlist"}'::jsonb,
   '国内实时全民热搜榜，含摘要与热搜指数（免登录无头浏览器渲染）。', now(), now()),

  ('weibo', '微博热搜', 'headless_browser', 'https://s.weibo.com/top/summary', 'approved',
   true, true, true, true, 1200, 'interval', 'Asia/Shanghai',
   '{"preset":"weibo","url":"https://s.weibo.com/top/summary","wait_selector":"#pl_top_realtimehot table tbody tr","wait_ms":2500,"limit":50,"language":"zh","group":"cn_hotlist"}'::jsonb,
   '国内实时舆情与社会热搜榜，已自动过滤商业广告位（免登录无头浏览器渲染）。', now(), now()),

  ('douyin', '抖音热榜', 'headless_browser', 'https://www.douyin.com/hot', 'approved',
   true, true, true, true, 1800, 'interval', 'Asia/Shanghai',
   '{"preset":"douyin","url":"https://www.douyin.com/hot","wait_ms":3500,"scroll_times":1,"limit":50,"language":"zh","group":"cn_hotlist"}'::jsonb,
   '国内短视频实时热点风向榜（免登录无头浏览器渲染）。', now(), now()),

  -- 全球主流新闻与科技财经（零认证）
  ('bbc_world', 'BBC 国际新闻', 'rss', 'https://www.bbc.com/news/world', 'approved',
   true, true, true, true, 1800, 'interval', 'Asia/Shanghai',
   '{"feeds":["https://feeds.bbci.co.uk/news/world/rss.xml"],"group":"global_news"}'::jsonb,
   '全球主流国际要闻与地缘动态（免认证官方 RSS）。', now(), now()),

  ('bbc_tech', 'BBC 科技', 'rss', 'https://www.bbc.com/news/technology', 'approved',
   true, true, true, true, 1800, 'interval', 'Asia/Shanghai',
   '{"feeds":["https://feeds.bbci.co.uk/news/technology/rss.xml"],"group":"global_news"}'::jsonb,
   '全球主流科技与数字经济要闻（免认证官方 RSS）。', now(), now()),

  ('cnbc', 'CNBC 财经', 'rss', 'https://www.cnbc.com/', 'approved',
   true, true, true, true, 1800, 'interval', 'Asia/Shanghai',
   '{"feeds":["https://search.cnbc.com/rs/search/combinedcms/view.xml?partnerId=wrss01&id=100003114"],"group":"global_news"}'::jsonb,
   '全球金融市场、美股与宏观财经头条（免认证官方 RSS）。', now(), now()),

  ('techcrunch', 'TechCrunch', 'rss', 'https://techcrunch.com/', 'approved',
   true, true, true, true, 1800, 'interval', 'Asia/Shanghai',
   '{"feeds":["https://techcrunch.com/feed/"],"group":"global_news"}'::jsonb,
   '全球 AI、创投与硅谷科技商业主流媒体（免认证官方 RSS）。', now(), now()),

  ('hackernews', 'Hacker News', 'api', 'https://news.ycombinator.com/', 'approved',
   true, true, true, true, 1200, 'interval', 'Asia/Shanghai',
   '{"lists":["topstories"],"limit":25,"group":"global_news"}'::jsonb,
   '全球开发者与技术商业前沿讨论 Top 25（免认证官方接口）。', now(), now())

ON CONFLICT (code) DO UPDATE SET
  name = EXCLUDED.name,
  access_method = EXCLUDED.access_method,
  terms_url = EXCLUDED.terms_url,
  authorization_status = 'approved',
  automated_access_allowed = true,
  storage_allowed = true,
  enabled = true,
  schedule_seconds = EXCLUDED.schedule_seconds,
  config = EXCLUDED.config,
  reviewer_notes = EXCLUDED.reviewer_notes,
  reviewed_at = COALESCE(sources.reviewed_at, now()),
  consecutive_failures = 0,
  last_error = NULL,
  next_run_at = now(),
  updated_at = now();

INSERT INTO audit_logs (actor, action, target_type, target_id, reason, details)
VALUES
  ('system', 'migration.apply', 'system', '0009_mainstream_zero_auth_refactor',
   'removed all auth-required/noisy sources and enabled 15 zero-auth mainstream China + Global news & hot-list sources',
   '{"active_sources":["chinanews","xinhua","thepaper","36kr","tmtpost","ithome","infoq_cn","baidu_hot","weibo","douyin","bbc_world","bbc_tech","cnbc","techcrunch","hackernews"]}'::jsonb);
