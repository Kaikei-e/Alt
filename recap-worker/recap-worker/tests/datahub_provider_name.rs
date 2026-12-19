//! Pins ADR-001092: every recap-worker Pact consumer test that invokes
//! `services.datahub.v1.DataHubService` must declare provider `"alt-data-hub"`,
//! never `"alt-backend"`.

use std::collections::BTreeMap;
use std::fs;
use std::path::{Path, PathBuf};

fn collect_contract_files(dir: &Path, out: &mut Vec<PathBuf>) {
    let Ok(entries) = fs::read_dir(dir) else {
        return;
    };
    for entry in entries.flatten() {
        let path = entry.path();
        if path.is_dir() {
            collect_contract_files(&path, out);
            continue;
        }
        let Some(name) = path.file_name().and_then(|n| n.to_str()) else {
            continue;
        };
        if name.contains("contract")
            && path
                .extension()
                .is_some_and(|ext| ext.eq_ignore_ascii_case("rs"))
        {
            out.push(path);
        }
    }
}

fn collect_str_consts(src: &str) -> BTreeMap<String, String> {
    let mut consts = BTreeMap::new();
    for line in src.lines() {
        let trimmed = line.trim();
        let Some(rest) = trimmed.strip_prefix("const ") else {
            continue;
        };
        let Some((lhs, rhs)) = rest.split_once('=') else {
            continue;
        };
        let Some(name) = lhs.split(':').next().map(str::trim) else {
            continue;
        };
        let rhs = rhs.trim().trim_end_matches(';').trim();
        if let Some(val) = rhs.strip_prefix('"').and_then(|s| s.strip_suffix('"')) {
            consts.insert(name.to_string(), val.to_string());
        }
    }
    consts
}

fn resolve_arg(raw: &str, consts: &BTreeMap<String, String>) -> String {
    let trimmed = raw.trim();
    if let Some(val) = trimmed.strip_prefix('"').and_then(|s| s.strip_suffix('"')) {
        return val.to_string();
    }
    consts
        .get(trimmed)
        .cloned()
        .unwrap_or_else(|| trimmed.to_string())
}

fn extract_pact_builder_pairs(src: &str) -> Vec<(String, String)> {
    let consts = collect_str_consts(src);
    let mut pairs = Vec::new();
    let needle = "PactBuilder::new(";
    let mut rest = src;
    while let Some((_, after)) = rest.split_once(needle) {
        let Some((args, tail)) = after.split_once(')') else {
            break;
        };
        if let Some((consumer, provider)) = args.split_once(',') {
            pairs.push((
                resolve_arg(consumer, &consts),
                resolve_arg(provider, &consts),
            ));
        }
        rest = tail;
    }
    pairs
}

#[test]
fn datahub_consumer_contracts_declare_alt_data_hub_provider() {
    let clients_dir = PathBuf::from(env!("CARGO_MANIFEST_DIR")).join("src/clients");
    let mut files = Vec::new();
    collect_contract_files(&clients_dir, &mut files);
    files.sort();

    let required_procedures = [
        "/services.datahub.v1.DataHubService/ListRecapArticles",
        "/services.datahub.v1.DataHubService/BatchGetTagsByArticleIDs",
        "/services.datahub.v1.DataHubService/ListFeedsInWindow",
        "/services.datahub.v1.DataHubService/GetAllReadFeedIDs",
        "/services.datahub.v1.DataHubService/EnqueueNotification",
        "/services.datahub.v1.DataHubService/BatchGetArticlesByIDs",
    ];

    let mut wrong_providers = Vec::new();
    let mut datahub_sources = String::new();

    for file in &files {
        let src = fs::read_to_string(file).expect("contract file should be readable");
        if !src.contains("/services.datahub.v1.DataHubService/") {
            continue;
        }
        let pairs = extract_pact_builder_pairs(&src);
        assert!(
            !pairs.is_empty(),
            "expected PactBuilder::new calls in {}",
            file.display()
        );
        let mut all_data_hub = true;
        for (consumer, provider) in &pairs {
            if consumer != "recap-worker" || provider != "alt-data-hub" {
                all_data_hub = false;
                wrong_providers.push(format!(
                    "{}: PactBuilder::new({consumer:?}, {provider:?}) (want \"recap-worker\", \"alt-data-hub\")",
                    file.display()
                ));
            }
        }
        if all_data_hub {
            datahub_sources.push_str(&src);
        }
    }

    assert!(
        wrong_providers.is_empty(),
        "DataHubService contract tests must declare provider \"alt-data-hub\" (ADR-001092):\n  {}",
        wrong_providers.join("\n  ")
    );

    for proc_path in required_procedures {
        assert!(
            datahub_sources.contains(proc_path),
            "expected {proc_path} to be covered under provider \"alt-data-hub\""
        );
    }
}
