-- Improve hotspot accuracy and headless browser presets.
--
-- 1. Disable Wikipedia Pageviews by default: daily top pageviews are dominated
--    by static encyclopedia person/country/concept entries rather than real-time
--    news hotspots. Operators can still re-enable it manually at any time.
-- 2. Archive existing standalone Wikipedia-only events (preserving raw
--    source_items) so encyclopedia person entries are removed from active
--    hotspots and dashboards.
-- 3. Update Baidu Hot Search headless wait_selector to match the current
--    CSS-module layout as well as legacy cards, and clarify which built-in
--    headless sources work without login vs require personal Cookie/Profile.
-- 4. Clear the legacy GitHub static query ("stars:>50 pushed:>2026-01-01") so
--    GitHub defaults to a rolling 30-day trending repository query.

UPDATE sources
SET enabled = false,
    reviewer_notes = 'Wikimedia 每日词条浏览量包含大量人物/历史/概念百科词条，非实时新闻热点，已默认关闭；如需作为百科参考信号可手动重新启用，且单来源百科词条不会直接进入热点雷达。',
    updated_at = now()
WHERE code = 'wikipedia';

UPDATE events e
SET status = 'archived',
    archived_at = COALESCE(archived_at, now()),
    updated_at = now()
WHERE e.status <> 'archived'
  AND e.source_count <= 1
  AND EXISTS (
    SELECT 1
    FROM event_items ei
    JOIN source_items si ON si.id = ei.source_item_id
    JOIN sources s ON s.id = si.source_id
    WHERE ei.event_id = e.id AND s.code = 'wikipedia'
  )
  AND NOT EXISTS (
    SELECT 1
    FROM event_items ei
    JOIN source_items si ON si.id = ei.source_item_id
    JOIN sources s ON s.id = si.source_id
    WHERE ei.event_id = e.id AND s.code <> 'wikipedia'
  );

UPDATE sources
SET config = COALESCE(config, '{}'::jsonb) || jsonb_build_object(
      'wait_selector', 'a[href*="baidu.com/s"], [class*="category-wrap"]'
    ),
    reviewer_notes = '【免登录开箱可用】无头浏览器渲染百度热搜实时榜完整页面（含摘要与热搜指数），也可在后台切回 public_web 接口模式。',
    updated_at = now()
WHERE code = 'baidu_hot' AND access_method = 'headless_browser';

UPDATE sources
SET reviewer_notes = '【免登录开箱可用】无头浏览器渲染微博热搜榜（已自动过滤商业广告位），也可在后台切回官方 API 模式。',
    updated_at = now()
WHERE code = 'weibo' AND access_method = 'headless_browser';

UPDATE sources
SET reviewer_notes = '【免登录开箱可用】无头浏览器渲染抖音热点榜公开页（www.douyin.com/hot），实时提取榜单标题与热度。',
    updated_at = now()
WHERE code = 'douyin' AND access_method = 'headless_browser';

UPDATE sources
SET reviewer_notes = '【免登录开箱可用】无头浏览器渲染 36氪快讯页获取完整标题与摘要，也可在后台切回 RSS 模式。',
    updated_at = now()
WHERE code = '36kr' AND access_method = 'headless_browser';

UPDATE sources
SET reviewer_notes = '【需个人登录态】知乎对未登录无头浏览器会触发登录/安全验证（系统不执行绕过）。如需采集请在「无头浏览器 / 采集方式」填写个人 Cookie 或本机 Chrome Profile，或切回官方开放平台 API。',
    updated_at = now()
WHERE code = 'zhihu' AND access_method = 'headless_browser';

UPDATE sources
SET reviewer_notes = '【需个人登录态】小红书发现页对未登录访问会跳转登录页（系统不执行绕过）。如需采集请在「无头浏览器 / 采集方式」填写个人 Cookie 或本机 Chrome Profile。',
    updated_at = now()
WHERE code = 'xiaohongshu' AND access_method = 'headless_browser';

UPDATE sources
SET config = (COALESCE(config, '{}'::jsonb) - 'query') || jsonb_build_object('sort', 'stars', 'per_page', 20),
    updated_at = now()
WHERE code = 'github' AND config->>'query' = 'stars:>50 pushed:>2026-01-01';

INSERT INTO audit_logs (actor, action, target_type, target_id, reason, details)
VALUES
  ('system', 'migration.apply', 'system', '0008_hotspot_quality_and_sources',
   'archive standalone wikipedia encyclopedia noise, update baidu_hot headless selector, and switch github to rolling trending query',
   '{"wikipedia_default_enabled":false}'::jsonb);
