-- Social hot-list sources (P2).
--
-- Official APIs:
--   * Weibo commercial hot-word API (C/2/search/hot_word/biz), OAuth token and
--     commercial permission required.
--   * Zhihu Data Open Platform /api/v1/content/hot_list, access secret plus
--     X-Request-Timestamp required.
--
-- Restricted:
--   * Douyin: official hot-list permission requires an approved app; no
--     verified endpoint/credentials are configured.
--   * Xiaohongshu: no official public hot-list API; licensed provider only.
--   * Baidu: top.baidu.com has no public official hot-search API; Baidu AI_REC
--     is a separate licensed recommendation product.
--
-- The restricted connector refuses to collect. No browser scraping, signature
-- bypass, cookie replay or anti-bot evasion is implemented.

INSERT INTO sources
  (code, name, access_method, terms_url, authorization_status,
   automated_access_allowed, storage_allowed, commercial_use_allowed,
   redistribution_allowed, attribution_required, rate_limit_policy,
   enabled, schedule_seconds, config, reviewer_notes, reviewed_at)
VALUES
  ('weibo', '微博热搜', 'api', 'https://open.weibo.com/wiki/C/2/search/hot_word/biz',
   'review_required', NULL, NULL, NULL, NULL, true,
   'Official commercial hot-word API; OAuth access token and hot-word permission required; observe platform quota.',
   false, 1800,
   '{"endpoint":"https://api.weibo.com/2/search/hot_word/biz.json","count":50}'::jsonb,
   'Official Weibo commercial hot-word API. Requires an access token with hot-word permission. The undocumented weibo.com AJAX endpoint and browser scraping are not used. Only hot words, rank, heat and links are stored.', NULL),

  ('zhihu', '知乎热榜', 'api', 'https://developer.zhihu.com/docs',
   'review_required', NULL, NULL, NULL, NULL, true,
   'Official Zhihu Data Open Platform; free quota is limited (about 2 hot-list calls/day before real-name verification).',
   false, 43200,
   '{"endpoint":"https://developer.zhihu.com/api/v1/content/hot_list","limit":30}'::jsonb,
   'Official Zhihu Data Open Platform hot-list API. Requires TRENRADAR_ZHIHU_ACCESS_SECRET and the X-Request-Timestamp header. Free quota is small; increase the schedule only after checking the current plan. Only titles, links and summaries are stored.', NULL),

  ('douyin', '抖音热榜', 'api', 'https://open.douyin.com/platform/resource/docs/ability/open-data/tops-data-solution/',
   'restricted', NULL, NULL, NULL, NULL, true,
   'Official hot-list access requires an approved Douyin Open Platform app and data permission.',
   false, 7200,
   '{"mode":"official_api","endpoint":"","required_permission":"hot list data"}'::jsonb,
   'Restricted. Douyin states that hot-list access is opened only to reviewed apps; no verified endpoint or credentials are configured. The connector refuses to collect; no msToken/device-signature bypass or browser scraping is used.', NULL),

  ('xiaohongshu', '小红书热榜', 'api', 'https://open.xiaohongshu.com/',
   'restricted', NULL, NULL, NULL, NULL, true,
   'No official public hot-list API. Only licensed data providers with explicit permission may be used.',
   false, 3600,
   '{"mode":"licensed_provider","endpoint":""}'::jsonb,
   'Restricted. Xiaohongshu Open Platform exposes login/authorization capabilities, not a public hot-list API. The connector refuses to collect; do not use X-Sign/X-Tt-Token bypasses or undocumented endpoints.', NULL),

  ('baidu_hot', '百度热搜', 'api', 'https://cloud.baidu.com/doc/AI_REC/s/Klsw34e0j',
   'restricted', NULL, NULL, NULL, NULL, true,
   'No public official API for top.baidu.com. Baidu AI_REC hot search is a separate licensed product.',
   false, 3600,
   '{"mode":"official_api","endpoint":"","product":"AI_REC hot search"}'::jsonb,
   'Restricted. top.baidu.com publishes a hot-search page but no public official API. Baidu AI_REC provides a licensed recommendation hot-search interface with different semantics and credentials. The connector refuses to collect; no page-interface scraping is used.', NULL)
ON CONFLICT (code) DO NOTHING;

INSERT INTO audit_logs (actor, action, target_type, target_id, reason, details)
VALUES
  ('system', 'source.seed', 'source', 'weibo', 'P2 official commercial hot-word API; awaiting token/permission review', '{}'),
  ('system', 'source.seed', 'source', 'zhihu', 'P2 official Data Open Platform hot list; awaiting access secret', '{}'),
  ('system', 'source.seed', 'source', 'douyin', 'P2 restricted: official permission/credentials required', '{}'),
  ('system', 'source.seed', 'source', 'xiaohongshu', 'P2 restricted: no official public hot-list API', '{}'),
  ('system', 'source.seed', 'source', 'baidu_hot', 'P2 restricted: no public official hot-search API', '{}');
