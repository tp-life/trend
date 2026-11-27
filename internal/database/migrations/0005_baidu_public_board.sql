-- Baidu hot search is available through its public board endpoint without a
-- login, cookie, signature or API key. It is not a documented official API, so
-- it is registered as a public_web source and remains review_required until an
-- operator confirms the terms and enables it. The connector does not bypass
-- anti-bot protection.

UPDATE sources
SET access_method = 'public_web',
    terms_url = 'https://top.baidu.com/board?tab=realtime',
    authorization_status = 'review_required',
    automated_access_allowed = NULL,
    storage_allowed = NULL,
    enabled = false,
    schedule_seconds = 1800,
    config = '{"endpoint":"https://top.baidu.com/api/board","platform":"wise","tab":"realtime","limit":50}'::jsonb,
    reviewer_notes = 'Public Baidu hot-search board endpoint (no login/signature/API key). Baidu publishes no formal API for this board; operator must review Baidu terms and confirm permission before enabling. The connector does not bypass anti-bot protections.',
    updated_at = now()
WHERE code = 'baidu_hot';

INSERT INTO audit_logs (actor, action, target_type, target_id, reason, details)
VALUES ('system', 'source.authorization.update', 'source', 'baidu_hot',
        'public board connector added; awaiting operator terms review',
        '{"access_method":"public_web","requires_api_key":false}'::jsonb);
