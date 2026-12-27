mod common;

use toml::Table;

const PLECTO_DEFAULT_MS: i64 = 30_000;

// The longest each RPC may legitimately take before its first response byte.
// BFF_STREAMING_TIMEOUT (40 min) bounds the first two; alt-backend's tag
// generation budget (two 30 s reads plus 200.5 s) bounds the third.
const SLOW_FIRST_BYTE: [(&str, i64); 3] = [
    ("/api/v2/alt.tts.v1.TTSService/SynthesizeStream", 2_400_000),
    (
        "/api/v2/alt.acolyte.v1.AcolyteService/RerunSection",
        2_400_000,
    ),
    (
        "/api/v2/alt.articles.v2.ArticleService/StreamArticleTags",
        260_500,
    ),
];

const PROMPT: [&str; 6] = [
    "/api/v2/alt.tts.v1.TTSService/",
    "/api/v2/alt.acolyte.v1.AcolyteService/GetReport",
    "/api/v2/alt.articles.v2.ArticleService/FetchArticleTags",
    "/api/v2/alt.feeds.v2.FeedService/GetFeedStats",
    "/api/v1/dashboard/overview",
    "/feeds",
];

fn first_byte_limit_ms(manifest: &Table, path: &str) -> i64 {
    let route = common::routes(manifest)
        .into_iter()
        .filter(|r| path.starts_with(common::path_prefix(r)))
        .max_by_key(|r| common::path_prefix(r).len())
        .unwrap_or_else(|| panic!("no route for {path}"));
    let upstream = manifest["upstream"]
        .as_array()
        .expect("manifest declares [[upstream]] entries")
        .iter()
        .find(|u| u["name"] == route["upstream"])
        .expect("route names a declared upstream");

    route
        .get("timeouts")
        .and_then(|t| t.get("request_timeout_ms"))
        .or_else(|| upstream.get("request_timeout_ms"))
        .map_or(PLECTO_DEFAULT_MS, |v| {
            v.as_integer().expect("request_timeout_ms is an integer")
        })
}

#[test]
fn the_edge_outwaits_every_rpc_that_is_slow_to_start_answering() {
    let manifest = common::manifest();
    let cut: Vec<_> = SLOW_FIRST_BYTE
        .iter()
        .map(|(path, budget)| (path, budget, first_byte_limit_ms(&manifest, path)))
        .filter(|(_, budget, limit)| limit <= budget)
        .collect();

    assert!(
        cut.is_empty(),
        "(path, upstream budget ms, edge limit ms): {cut:?}"
    );
}

#[test]
fn every_other_frontend_path_keeps_the_default_limit() {
    let manifest = common::manifest();

    for path in PROMPT {
        assert_eq!(
            first_byte_limit_ms(&manifest, path),
            PLECTO_DEFAULT_MS,
            "{path}"
        );
    }
}
