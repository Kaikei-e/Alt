-- 開発用リッチシードデータ
-- Usage: altctl seed dev
-- Idempotent: ON CONFLICT で安全に再実行可能

BEGIN;

-- ========================================
-- Feed Links (feeds.feed_link_id の参照先)
-- ========================================
INSERT INTO feed_links (url)
VALUES
    ('https://news.ycombinator.com/rss'),
    ('https://techcrunch.com/feed/'),
    ('https://www.theverge.com/rss/index.xml'),
    ('https://feeds.arstechnica.com/arstechnica/index'),
    ('https://css-tricks.com/feed/'),
    ('https://go.dev/blog/feed.atom'),
    ('https://svelte.dev/blog/rss.xml')
ON CONFLICT (url) DO NOTHING;

-- ========================================
-- Feeds (複数フィード)
-- ========================================
INSERT INTO feeds (title, description, website_url, feed_link_id, pub_date)
SELECT payload.title, payload.description, payload.website_url, fl.id, NOW()
FROM (
    VALUES
        ('Hacker News', 'Links for the intellectually curious', 'https://news.ycombinator.com/rss'),
        ('TechCrunch', 'Startup and Technology News', 'https://techcrunch.com/feed/'),
        ('The Verge', 'Technology, Science, Art, and Culture', 'https://www.theverge.com/rss/index.xml'),
        ('Ars Technica', 'Serving the Technologist', 'https://feeds.arstechnica.com/arstechnica/index'),
        ('CSS Tricks', 'Tips, Tricks, and Techniques on using CSS', 'https://css-tricks.com/feed/'),
        ('Go Blog', 'The Go Programming Language Blog', 'https://go.dev/blog/feed.atom'),
        ('Svelte Blog', 'News from the Svelte team', 'https://svelte.dev/blog/rss.xml')
) AS payload(title, description, website_url)
JOIN feed_links fl ON fl.url = payload.website_url
ON CONFLICT (website_url) DO UPDATE
    SET title = EXCLUDED.title,
        description = EXCLUDED.description,
        feed_link_id = EXCLUDED.feed_link_id,
        pub_date = EXCLUDED.pub_date,
        updated_at = NOW();

-- ========================================
-- Articles (各フィードに複数記事)
-- ========================================
WITH feed_ids AS (
    SELECT id, website_url FROM feeds
    WHERE website_url IN (
        'https://news.ycombinator.com/rss',
        'https://techcrunch.com/feed/',
        'https://www.theverge.com/rss/index.xml',
        'https://go.dev/blog/feed.atom',
        'https://svelte.dev/blog/rss.xml'
    )
)
INSERT INTO articles (title, content, url, feed_id, user_id, created_at)
SELECT payload.title, payload.content, payload.url, f.id, '00000000-0000-0000-0000-000000000001'::UUID, payload.created_at
FROM feed_ids f
CROSS JOIN LATERAL (
    VALUES
        (
            'Understanding Go Generics in 2025',
            'A comprehensive guide to using generics effectively in Go.',
            f.website_url || '/article/go-generics-2025',
            NOW() - INTERVAL '1 hour'
        ),
        (
            'Building Scalable Microservices',
            'Best practices for microservice architecture with Docker Compose.',
            f.website_url || '/article/scalable-microservices',
            NOW() - INTERVAL '3 hours'
        ),
        (
            'The Future of Web Components',
            'How web components are evolving with new browser APIs.',
            f.website_url || '/article/web-components-future',
            NOW() - INTERVAL '1 day'
        )
) AS payload(title, content, url, created_at)
ON CONFLICT (url, user_id) DO UPDATE
    SET title = EXCLUDED.title,
        content = EXCLUDED.content,
        feed_id = EXCLUDED.feed_id,
        created_at = EXCLUDED.created_at;

COMMIT;
