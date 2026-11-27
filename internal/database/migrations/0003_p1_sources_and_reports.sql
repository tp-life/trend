-- P1 data sources and report scopes.
--
-- Sources:
--   * Wikipedia Pageviews (official Wikimedia API; approved, CC0 aggregate)
--   * YouTube Data API (official API; requires an operator API key and terms review)
--   * Mastodon (public instance API; per-instance terms review required)
--   * Domestic publisher RSS/Atom feeds, one source row per publisher so that
--     authorization, schedule and health remain independently auditable.
--
-- Reports:
--   * industry topic reports and opportunity briefs can repeat in a period,
--     so the uniqueness key includes a nullable topic.

ALTER TABLE reports ADD COLUMN IF NOT EXISTS topic TEXT;

DROP INDEX IF EXISTS idx_reports_unique_period;

CREATE UNIQUE INDEX IF NOT EXISTS idx_reports_unique_period_std
  ON reports(report_type, period_start)
  WHERE period_start IS NOT NULL AND topic IS NULL;

CREATE UNIQUE INDEX IF NOT EXISTS idx_reports_unique_period_topic
  ON reports(report_type, period_start, topic)
  WHERE period_start IS NOT NULL AND topic IS NOT NULL;

INSERT INTO sources
  (code, name, access_method, terms_url, authorization_status,
   automated_access_allowed, storage_allowed, commercial_use_allowed,
   redistribution_allowed, attribution_required, rate_limit_policy,
   enabled, schedule_seconds, config, reviewer_notes, reviewed_at)
VALUES
  ('wikipedia', 'Wikipedia Pageviews', 'api', 'https://wikimedia.org/api/rest_v1/',
   'approved', true, true, NULL, false, true,
   'Wikimedia REST API; descriptive User-Agent required; one daily aggregate request per run.',
   true, 21600,
   '{"project":"zh.wikipedia","access":"all-access","limit":50}'::jsonb,
   'Official Wikimedia Pageviews API. Aggregate pageview data is CC0; article titles and URLs remain attributed to Wikipedia. Only page titles, links and view counts are stored.', now()),

  ('youtube', 'YouTube Data API', 'api', 'https://developers.google.com/youtube/terms/api-services-terms-of-service',
   'review_required', NULL, NULL, NULL, NULL, true,
   'Google API quota; videos.list costs 1 unit; requires TRENRADAR_YOUTUBE_API_KEY.',
   false, 3600,
   '{"region":"HK","maxresults":25}'::jsonb,
   'Requires a Google Cloud project, an API key and review of the YouTube API Services Terms. Region HK is the default for Chinese-language popular videos; change to TW/US/CN after reviewing availability. Descriptions are truncated; no media is downloaded.', NULL),

  ('mastodon', 'Mastodon (m.cmx.im)', 'api', 'https://m.cmx.im/about',
   'review_required', NULL, NULL, NULL, NULL, true,
   'Instance-specific public API; trends endpoint; respect instance rules and rate limits.',
   false, 1800,
   '{"instance":"https://m.cmx.im","timeline":"trends","limit":20}'::jsonb,
   'Chinese-language Mastodon instance. Review instance rules, privacy expectations and content policy before enabling. Sensitive posts are skipped; only public metadata and a short excerpt are stored.', NULL),

  ('36kr', '36氪', 'rss', NULL,
   'review_required', NULL, NULL, NULL, NULL, true,
   'Publisher RSS; poll every 30-60 minutes; conditional GET; do not bypass bot protection.',
   false, 3600,
   '{"feeds":["https://36kr.com/feed"]}'::jsonb,
   'Public RSS feed; the endpoint intermittently returns a bot challenge. Review publisher terms, copyright, attribution and rate limits before enabling. Only title, summary and link are stored.', NULL),

  ('ifanr', '爱范儿', 'rss', NULL,
   'review_required', NULL, NULL, NULL, NULL, true,
   'Publisher RSS; poll every 30 minutes; conditional GET.',
   false, 1800,
   '{"feeds":["https://www.ifanr.com/feed"]}'::jsonb,
   'Public RSS feed. Review publisher terms, copyright, attribution and rate limits before enabling. Only title, summary and link are stored.', NULL),

  ('ithome', 'IT之家', 'rss', NULL,
   'review_required', NULL, NULL, NULL, NULL, true,
   'Publisher RSS; poll every 30 minutes; conditional GET.',
   false, 1800,
   '{"feeds":["https://www.ithome.com/rss/"]}'::jsonb,
   'Public RSS feed. Review publisher terms, copyright, attribution and rate limits before enabling. Only title, summary and link are stored.', NULL),

  ('sspai', '少数派', 'rss', NULL,
   'review_required', NULL, NULL, NULL, NULL, true,
   'Publisher RSS; poll every 30 minutes; conditional GET.',
   false, 1800,
   '{"feeds":["https://sspai.com/feed"]}'::jsonb,
   'Public RSS feed. Review publisher terms, copyright, attribution and rate limits before enabling. Only title, summary and link are stored.', NULL),

  ('solidot', 'Solidot', 'rss', NULL,
   'review_required', NULL, NULL, NULL, NULL, true,
   'Publisher RSS; poll every 30 minutes; conditional GET.',
   false, 1800,
   '{"feeds":["https://www.solidot.org/index.rss"]}'::jsonb,
   'Public RSS feed. Review publisher terms, copyright, attribution and rate limits before enabling. Only title, summary and link are stored.', NULL),

  ('infoq_cn', 'InfoQ 中文', 'rss', NULL,
   'review_required', NULL, NULL, NULL, NULL, true,
   'Publisher RSS; poll every 30 minutes; conditional GET.',
   false, 1800,
   '{"feeds":["https://www.infoq.cn/feed"]}'::jsonb,
   'Public RSS feed. Review publisher terms, copyright, attribution and rate limits before enabling. Only title, summary and link are stored.', NULL),

  ('oschina', '开源中国', 'rss', NULL,
   'review_required', NULL, NULL, NULL, NULL, true,
   'Publisher RSS; poll every 30 minutes; conditional GET.',
   false, 1800,
   '{"feeds":["https://www.oschina.net/news/rss"]}'::jsonb,
   'Public RSS feed. Review publisher terms, copyright, attribution and rate limits before enabling. Only title, summary and link are stored.', NULL),

  ('tmtpost', '钛媒体', 'rss', NULL,
   'review_required', NULL, NULL, NULL, NULL, true,
   'Publisher RSS; poll every 30 minutes; conditional GET.',
   false, 1800,
   '{"feeds":["https://www.tmtpost.com/rss"]}'::jsonb,
   'Public RSS feed. Review publisher terms, copyright, attribution and rate limits before enabling. Only title, summary and link are stored.', NULL),

  ('geekpark', '极客公园', 'rss', NULL,
   'review_required', NULL, NULL, NULL, NULL, true,
   'Publisher RSS; poll every 30 minutes; conditional GET.',
   false, 1800,
   '{"feeds":["https://www.geekpark.net/rss"]}'::jsonb,
   'Public RSS feed. Review publisher terms, copyright, attribution and rate limits before enabling. Only title, summary and link are stored.', NULL),

  ('leiphone', '雷锋网', 'rss', NULL,
   'review_required', NULL, NULL, NULL, NULL, true,
   'Publisher RSS; poll every 30 minutes; conditional GET.',
   false, 1800,
   '{"feeds":["https://www.leiphone.com/feed"]}'::jsonb,
   'Public RSS feed. Review publisher terms, copyright, attribution and rate limits before enabling. Only title, summary and link are stored.', NULL),

  ('people_cn', '人民网·时政', 'rss', NULL,
   'review_required', NULL, NULL, NULL, NULL, true,
   'Official publisher RSS; poll every 30 minutes; conditional GET.',
   false, 1800,
   '{"feeds":["https://www.people.com.cn/rss/politics.xml"]}'::jsonb,
   'Official People''s Daily politics feed. Review publisher terms, copyright, attribution and rate limits before enabling. Only title, summary and link are stored.', NULL),

  ('xinhua', '新华网·时政', 'rss', NULL,
   'review_required', NULL, NULL, NULL, NULL, true,
   'Official publisher RSS; poll every 30 minutes; conditional GET.',
   false, 1800,
   '{"feeds":["https://www.xinhuanet.com/politics/news_politics.xml"]}'::jsonb,
   'Official Xinhua politics feed. Review publisher terms, copyright, attribution and rate limits before enabling. Only title, summary and link are stored.', NULL),

  ('chinanews', '中国新闻网', 'rss', NULL,
   'review_required', NULL, NULL, NULL, NULL, true,
   'Official publisher RSS; poll every 30 minutes; conditional GET.',
   false, 1800,
   '{"feeds":["https://www.chinanews.com.cn/rss/scroll-news.xml"]}'::jsonb,
   'Official China News Service rolling-news feed. Review publisher terms, copyright, attribution and rate limits before enabling. Only title, summary and link are stored.', NULL)
ON CONFLICT (code) DO NOTHING;

INSERT INTO audit_logs (actor, action, target_type, target_id, reason, details)
VALUES
  ('system', 'source.seed', 'source', 'wikipedia', 'P1 official Wikimedia Pageviews API', '{}'),
  ('system', 'source.seed', 'source', 'youtube', 'P1 source awaiting operator API key and terms review', '{}'),
  ('system', 'source.seed', 'source', 'mastodon', 'P1 source awaiting per-instance review', '{}'),
  ('system', 'source.seed', 'source', '36kr', 'domestic RSS feed awaiting publisher review', '{}'),
  ('system', 'source.seed', 'source', 'ifanr', 'domestic RSS feed awaiting publisher review', '{}'),
  ('system', 'source.seed', 'source', 'ithome', 'domestic RSS feed awaiting publisher review', '{}'),
  ('system', 'source.seed', 'source', 'sspai', 'domestic RSS feed awaiting publisher review', '{}'),
  ('system', 'source.seed', 'source', 'solidot', 'domestic RSS feed awaiting publisher review', '{}'),
  ('system', 'source.seed', 'source', 'infoq_cn', 'domestic RSS feed awaiting publisher review', '{}'),
  ('system', 'source.seed', 'source', 'oschina', 'domestic RSS feed awaiting publisher review', '{}'),
  ('system', 'source.seed', 'source', 'tmtpost', 'domestic RSS feed awaiting publisher review', '{}'),
  ('system', 'source.seed', 'source', 'geekpark', 'domestic RSS feed awaiting publisher review', '{}'),
  ('system', 'source.seed', 'source', 'leiphone', 'domestic RSS feed awaiting publisher review', '{}'),
  ('system', 'source.seed', 'source', 'people_cn', 'domestic official news feed awaiting publisher review', '{}'),
  ('system', 'source.seed', 'source', 'xinhua', 'domestic official news feed awaiting publisher review', '{}'),
  ('system', 'source.seed', 'source', 'chinanews', 'domestic official news feed awaiting publisher review', '{}');
