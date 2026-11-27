-- Paid third-party trending-data provider alternative. SocialToAI exposes a
-- documented unified trending API for Weibo, Zhihu, Douyin and Xiaohongshu.
-- These sources are not official platform APIs; the operator must confirm that
-- the provider is authorized to redistribute the underlying platform data.
-- The connector never scrapes the platforms directly.

INSERT INTO sources
  (code, name, access_method, terms_url, authorization_status,
   automated_access_allowed, storage_allowed, commercial_use_allowed,
   redistribution_allowed, attribution_required, rate_limit_policy,
   enabled, schedule_seconds, config, reviewer_notes, reviewed_at)
VALUES
  ('weibo_socialtoai', '微博热搜（SocialToAI）', 'api', 'https://socialtoai.com/docs/api/trending/',
   'review_required', NULL, NULL, NULL, NULL, true,
   'Third-party pay-per-call; Weibo trending page costs about 2 credits per call; verify provider authorization.',
   false, 3600,
   '{"platform":"weibo","limit":50,"max_cost_credits":2}'::jsonb,
   'Third-party provider, not an official Weibo API. Requires TRENDRADAR_SOCIALTOAI_API_KEY. Confirm that SocialToAI is authorized to provide/redistribute the data and that platform terms permit this use. Only titles, links, ranks and heat are stored.', NULL),

  ('zhihu_socialtoai', '知乎热榜（SocialToAI）', 'api', 'https://socialtoai.com/docs/api/trending/',
   'review_required', NULL, NULL, NULL, NULL, true,
   'Third-party pay-per-call; Zhihu trending page costs about 2 credits per call.',
   false, 3600,
   '{"platform":"zhihu","limit":50,"max_cost_credits":2}'::jsonb,
   'Third-party provider, not the official Zhihu Data Open Platform. Requires TRENDRADAR_SOCIALTOAI_API_KEY. Verify provider authorization and platform terms before enabling. Only titles, links, ranks and heat are stored.', NULL),

  ('douyin_socialtoai', '抖音热榜（SocialToAI）', 'api', 'https://socialtoai.com/docs/api/trending/',
   'review_required', NULL, NULL, NULL, NULL, true,
   'Third-party pay-per-call; Douyin trending page costs about 2 credits per call.',
   false, 3600,
   '{"platform":"douyin","limit":50,"max_cost_credits":2}'::jsonb,
   'Third-party provider, not an official Douyin Open Platform API. Requires TRENDRADAR_SOCIALTOAI_API_KEY. Verify provider authorization and platform terms before enabling. Only titles, links, ranks and heat are stored.', NULL),

  ('xiaohongshu_socialtoai', '小红书热榜（SocialToAI）', 'api', 'https://socialtoai.com/docs/api/trending/',
   'review_required', NULL, NULL, NULL, NULL, true,
   'Third-party pay-per-call; Xiaohongshu trending page costs about 12 credits per call and returns up to 20 items.',
   false, 7200,
   '{"platform":"xiaohongshu","limit":20,"max_cost_credits":12}'::jsonb,
   'Third-party provider, not an official Xiaohongshu API. Requires TRENDRADAR_SOCIALTOAI_API_KEY. Verify provider authorization and platform terms before enabling. URLs may be unavailable; a platform search URL is used as a fallback.', NULL)
ON CONFLICT (code) DO NOTHING;

INSERT INTO audit_logs (actor, action, target_type, target_id, reason, details)
VALUES
  ('system', 'source.seed', 'source', 'weibo_socialtoai', 'third-party provider alternative; awaiting key and authorization review', '{}'),
  ('system', 'source.seed', 'source', 'zhihu_socialtoai', 'third-party provider alternative; awaiting key and authorization review', '{}'),
  ('system', 'source.seed', 'source', 'douyin_socialtoai', 'third-party provider alternative; awaiting key and authorization review', '{}'),
  ('system', 'source.seed', 'source', 'xiaohongshu_socialtoai', 'third-party provider alternative; awaiting key and authorization review', '{}');
