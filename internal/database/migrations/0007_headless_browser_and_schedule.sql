-- Headless browser collection mode & flexible per-source scheduling.
--
-- 1. Extend sources.access_method to support 'headless_browser'.
-- 2. Add schedule_type ('interval' | 'cron' | 'daily_times'), schedule_cron,
--    schedule_times (JSON array of "HH:MM"), schedule_timezone, and optional
--    active_window_start / active_window_end ("HH:MM") so each source can be
--    scheduled flexibly from the backend UI.
-- 3. Configure incomplete/restricted domestic hot-list platforms (weibo, zhihu,
--    baidu_hot, douyin, xiaohongshu) and 36kr with headless_browser presets so
--    personal users can render full web pages via Chrome/Chromium CDP while
--    keeping stable API/RSS sources untouched and allowing per-source mode
--    switching in the UI.

DO $$
DECLARE
  cname TEXT;
BEGIN
  FOR cname IN
    SELECT con.conname
    FROM pg_constraint con
    JOIN pg_class rel ON rel.oid = con.conrelid
    WHERE rel.relname = 'sources'
      AND con.contype = 'c'
      AND pg_get_constraintdef(con.oid) LIKE '%access_method%'
  LOOP
    EXECUTE format('ALTER TABLE sources DROP CONSTRAINT %I', cname);
  END LOOP;
END $$;

ALTER TABLE sources
  ADD CONSTRAINT sources_access_method_check
  CHECK (access_method IN ('api','rss','dataset','public_web','headless_browser'));

ALTER TABLE sources
  ADD COLUMN IF NOT EXISTS schedule_type TEXT NOT NULL DEFAULT 'interval',
  ADD COLUMN IF NOT EXISTS schedule_cron TEXT,
  ADD COLUMN IF NOT EXISTS schedule_times JSONB NOT NULL DEFAULT '[]'::jsonb,
  ADD COLUMN IF NOT EXISTS schedule_timezone TEXT NOT NULL DEFAULT 'Asia/Shanghai',
  ADD COLUMN IF NOT EXISTS active_window_start TEXT,
  ADD COLUMN IF NOT EXISTS active_window_end TEXT;

DO $$
BEGIN
  IF NOT EXISTS (
    SELECT 1 FROM pg_constraint
    WHERE conname = 'sources_schedule_type_check'
  ) THEN
    ALTER TABLE sources
      ADD CONSTRAINT sources_schedule_type_check
      CHECK (schedule_type IN ('interval','cron','daily_times'));
  END IF;
END $$;

-- Switch incomplete/restricted social hot-list sources to headless_browser by
-- default with built-in site presets. Existing approved/enabled flags are
-- preserved; restricted sources become review_required so the operator can
-- approve and enable them in the web UI.
UPDATE sources
SET access_method = 'headless_browser',
    config = COALESCE(config, '{}'::jsonb) || jsonb_build_object(
      'preset', 'weibo',
      'url', 'https://s.weibo.com/top/summary',
      'wait_selector', '#pl_top_realtimehot table tbody tr',
      'wait_ms', 2500,
      'limit', 50
    ),
    reviewer_notes = '支持无头浏览器渲染微博热搜榜页面（s.weibo.com/top/summary），也可在后台切回官方 API 模式。个人使用如需完整登录态可在后台配置 Cookie 或本机 Chrome Profile。',
    updated_at = now()
WHERE code = 'weibo';

UPDATE sources
SET access_method = 'headless_browser',
    schedule_seconds = 1800,
    config = COALESCE(config, '{}'::jsonb) || jsonb_build_object(
      'preset', 'zhihu',
      'url', 'https://www.zhihu.com/billboard',
      'wait_selector', 'a.HotList-item, .HotItem, #js-initialData',
      'wait_ms', 2500,
      'limit', 50
    ),
    reviewer_notes = '支持无头浏览器渲染知乎热榜公开页（www.zhihu.com/billboard），也可在后台配置个人 Cookie/Profile 采集 www.zhihu.com/hot 或切回官方 API。',
    updated_at = now()
WHERE code = 'zhihu';

UPDATE sources
SET access_method = 'headless_browser',
    config = COALESCE(config, '{}'::jsonb) || jsonb_build_object(
      'preset', 'baidu_hot',
      'url', 'https://top.baidu.com/board?tab=realtime',
      'wait_selector', '[class*="category-wrap"]',
      'wait_ms', 2000,
      'limit', 50
    ),
    reviewer_notes = '支持无头浏览器渲染百度热搜实时榜完整页面（含摘要与热度指数），也可在后台切回 public_web JSON 面板模式。',
    updated_at = now()
WHERE code = 'baidu_hot';

UPDATE sources
SET access_method = 'headless_browser',
    authorization_status = CASE WHEN authorization_status = 'restricted' THEN 'review_required' ELSE authorization_status END,
    schedule_seconds = 3600,
    config = COALESCE(config, '{}'::jsonb) || jsonb_build_object(
      'preset', 'douyin',
      'url', 'https://www.douyin.com/hot',
      'wait_ms', 3500,
      'scroll_times', 1,
      'limit', 50
    ),
    reviewer_notes = '支持无头浏览器渲染抖音热榜公开页（www.douyin.com/hot）。如页面触发登录墙或人机验证，会明确记录 auth_required 并提示配置个人 Cookie/Profile，不做任何验证绕过。',
    updated_at = now()
WHERE code = 'douyin';

UPDATE sources
SET access_method = 'headless_browser',
    authorization_status = CASE WHEN authorization_status = 'restricted' THEN 'review_required' ELSE authorization_status END,
    schedule_seconds = 3600,
    config = COALESCE(config, '{}'::jsonb) || jsonb_build_object(
      'preset', 'xiaohongshu',
      'url', 'https://www.xiaohongshu.com/explore',
      'wait_ms', 3500,
      'scroll_times', 1,
      'limit', 30
    ),
    reviewer_notes = '支持无头浏览器渲染小红书发现页（www.xiaohongshu.com/explore）。如页面要求登录，请在后台配置个人本机 Chrome Profile 或 Cookie，不做任何验证绕过。',
    updated_at = now()
WHERE code = 'xiaohongshu';

UPDATE sources
SET access_method = 'headless_browser',
    config = COALESCE(config, '{}'::jsonb) || jsonb_build_object(
      'preset', '36kr',
      'url', 'https://36kr.com/newsflashes',
      'wait_selector', '.newsflash-item, .kr-shadow-content',
      'wait_ms', 2500,
      'scroll_times', 1,
      'limit', 40
    ),
    reviewer_notes = '默认切换为无头浏览器渲染 36氪快讯页以获取完整标题与摘要，也可在后台切回 RSS 模式。',
    updated_at = now()
WHERE code = '36kr';

INSERT INTO audit_logs (actor, action, target_type, target_id, reason, details)
VALUES
  ('system', 'migration.apply', 'system', '0007_headless_browser_and_schedule',
   'added headless_browser access method and flexible scheduling columns',
   '{"headless_defaults":["weibo","zhihu","baidu_hot","douyin","xiaohongshu","36kr"]}'::jsonb);
