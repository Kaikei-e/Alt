//! Converter from OpenTelemetry protocol to internal domain models

use std::collections::HashMap;
use std::sync::Arc;

use opentelemetry_proto::tonic::{
    collector::{logs::v1::ExportLogsServiceRequest, trace::v1::ExportTraceServiceRequest},
    common::v1::{AnyValue, KeyValue, any_value},
    logs::v1::LogRecord,
};

use crate::domain::{
    OTelLog, OTelTrace, SpanEvent, SpanKind, SpanLink, StatusCode, is_sensitive_name, redact_text,
};

const MAX_VALUE_NESTING_DEPTH: usize = 16;
const MAX_DEPTH_MARKER: &str = "[MAX_DEPTH]";
const REDACTED: &str = "[REDACTED]";

/// Convert OTLP log request to internal log structures
#[must_use]
pub fn convert_log_records(request: &ExportLogsServiceRequest) -> Vec<OTelLog> {
    let mut logs = Vec::new();

    for resource_logs in &request.resource_logs {
        let resource = resource_logs.resource.as_ref();
        // Shared across every log record under this resource/scope - `Arc`
        // so `convert_single_log` clones a refcount, not the whole map, per
        // record (a resource commonly fans out into thousands of records).
        let resource_attrs: Arc<HashMap<String, String>> =
            Arc::new(resource.map_or_default(|r| convert_attributes(&r.attributes)));
        let resource_schema_url = resource_logs.schema_url.clone();

        for scope_logs in &resource_logs.scope_logs {
            let scope = scope_logs.scope.as_ref();
            let scope_name = scope.map_or_default(|s| s.name.clone());
            let scope_version = scope.map_or_default(|s| s.version.clone());
            let scope_attrs: Arc<HashMap<String, String>> =
                Arc::new(scope.map_or_default(|s| convert_attributes(&s.attributes)));
            let scope_schema_url = scope_logs.schema_url.clone();

            for log_record in &scope_logs.log_records {
                let log = convert_single_log(
                    log_record,
                    &resource_attrs,
                    &resource_schema_url,
                    &scope_name,
                    &scope_version,
                    &scope_attrs,
                    &scope_schema_url,
                );
                logs.push(log);
            }
        }
    }

    logs
}

fn convert_single_log(
    record: &LogRecord,
    resource_attrs: &Arc<HashMap<String, String>>,
    resource_schema_url: &str,
    scope_name: &str,
    scope_version: &str,
    scope_attrs: &Arc<HashMap<String, String>>,
    scope_schema_url: &str,
) -> OTelLog {
    let log_attrs = convert_attributes(&record.attributes);

    // Protocol fields first, then fallback to attributes (for otelslog bridge compatibility)
    let trace_id = if record.trace_id.is_empty() || record.trace_id.iter().all(|&b| b == 0) {
        log_attrs
            .get("trace_id")
            .cloned()
            .unwrap_or_else(|| "0".repeat(32))
    } else {
        encode_trace_id(&record.trace_id)
    };

    let span_id = if record.span_id.is_empty() || record.span_id.iter().all(|&b| b == 0) {
        log_attrs
            .get("span_id")
            .cloned()
            .unwrap_or_else(|| "0".repeat(16))
    } else {
        encode_span_id(&record.span_id)
    };

    let service_name = resource_attrs
        .get("service.name")
        .cloned()
        .unwrap_or_else(|| "unknown".to_string());

    OTelLog {
        timestamp: record.time_unix_nano,
        observed_timestamp: record.observed_time_unix_nano,
        trace_id,
        span_id,
        trace_flags: u8::try_from(record.flags).unwrap_or(u8::MAX),
        severity_text: record.severity_text.clone(),
        severity_number: u8::try_from(record.severity_number).unwrap_or(u8::MAX),
        body: redact_text(&extract_body(record.body.as_ref())).into_owned(),
        resource_schema_url: resource_schema_url.to_string(),
        resource_attributes: resource_attrs.clone(),
        scope_schema_url: scope_schema_url.to_string(),
        scope_name: scope_name.to_string(),
        scope_version: scope_version.to_string(),
        scope_attributes: scope_attrs.clone(),
        log_attributes: log_attrs,
        service_name,
    }
}

/// Convert OTLP trace request to internal trace structures
#[must_use]
pub fn convert_spans(request: &ExportTraceServiceRequest) -> Vec<OTelTrace> {
    let mut traces = Vec::new();

    for resource_spans in &request.resource_spans {
        let resource = resource_spans.resource.as_ref();
        let resource_attrs = resource.map_or_default(|r| convert_attributes(&r.attributes));

        let service_name = resource_attrs
            .get("service.name")
            .cloned()
            .unwrap_or_else(|| "unknown".to_string());

        for scope_spans in &resource_spans.scope_spans {
            for span in &scope_spans.spans {
                let trace = convert_single_span(span, &resource_attrs, &service_name);
                traces.push(trace);
            }
        }
    }

    traces
}

fn convert_single_span(
    span: &opentelemetry_proto::tonic::trace::v1::Span,
    resource_attrs: &HashMap<String, String>,
    service_name: &str,
) -> OTelTrace {
    // Convert events to nested format for Grafana compatibility
    let events_nested: Vec<SpanEvent> = span
        .events
        .iter()
        .map(|e| SpanEvent {
            timestamp: e.time_unix_nano,
            name: e.name.clone(),
            attributes: convert_attributes(&e.attributes),
        })
        .collect();

    // Convert links to nested format for Grafana compatibility
    let links_nested: Vec<SpanLink> = span
        .links
        .iter()
        .map(|l| SpanLink {
            trace_id: encode_trace_id(&l.trace_id),
            span_id: encode_span_id(&l.span_id),
            trace_state: l.trace_state.clone(),
            attributes: convert_attributes(&l.attributes),
        })
        .collect();

    OTelTrace {
        timestamp: span.start_time_unix_nano,
        trace_id: encode_trace_id(&span.trace_id),
        span_id: encode_span_id(&span.span_id),
        parent_span_id: encode_span_id(&span.parent_span_id),
        trace_state: span.trace_state.clone(),
        span_name: span.name.clone(),
        span_kind: SpanKind::from(span.kind),
        service_name: service_name.to_string(),
        resource_attributes: resource_attrs.clone(),
        span_attributes: convert_attributes(&span.attributes),
        #[allow(clippy::cast_possible_wrap)]
        duration: span
            .end_time_unix_nano
            .saturating_sub(span.start_time_unix_nano) as i64,
        status_code: span
            .status
            .as_ref()
            .map_or(StatusCode::Unset, |s| StatusCode::from(s.code)),
        status_message: redact_text(&span.status.as_ref().map_or_default(|s| s.message.clone()))
            .into_owned(),
        // Nested arrays for Grafana compatibility
        events_nested,
        links_nested,
    }
}

/// Convert OTLP attributes to `HashMap`, redacting sensitive keys and values.
fn convert_attributes(attrs: &[KeyValue]) -> HashMap<String, String> {
    attrs
        .iter()
        .filter_map(|kv| {
            let value = kv.value.as_ref()?;
            let string_value = if is_sensitive_name(&kv.key) {
                REDACTED.to_string()
            } else {
                redact_text(&extract_string_value(value)?).into_owned()
            };
            Some((kv.key.clone(), string_value))
        })
        .collect()
}

fn extract_string_value(value: &AnyValue) -> Option<String> {
    extract_string_value_with_depth(value, 0)
}

fn extract_string_value_with_depth(value: &AnyValue, depth: usize) -> Option<String> {
    if depth > MAX_VALUE_NESTING_DEPTH {
        return Some(MAX_DEPTH_MARKER.to_string());
    }
    match &value.value {
        Some(any_value::Value::StringValue(s)) => Some(s.clone()),
        Some(any_value::Value::IntValue(i)) => Some(i.to_string()),
        Some(any_value::Value::DoubleValue(d)) => Some(d.to_string()),
        Some(any_value::Value::BoolValue(b)) => Some(b.to_string()),
        Some(any_value::Value::BytesValue(b)) => Some(hex::encode(b)),
        Some(any_value::Value::ArrayValue(arr)) => {
            let items: Vec<String> = arr
                .values
                .iter()
                .filter_map(|v| extract_string_value_with_depth(v, depth + 1))
                .collect();
            Some(format!("[{}]", items.join(", ")))
        }
        Some(any_value::Value::KvlistValue(kv)) => {
            let items: Vec<String> = kv
                .values
                .iter()
                .filter_map(|kv| {
                    let val = kv
                        .value
                        .as_ref()
                        .and_then(|v| extract_string_value_with_depth(v, depth + 1))?;
                    Some(format!("{}={}", kv.key, val))
                })
                .collect();
            Some(format!("{{{}}}", items.join(", ")))
        }
        // Profiling-only field; other signals must treat it as absent (OTLP spec).
        Some(any_value::Value::StringValueStrindex(_)) | None => None,
    }
}

fn extract_body(body: Option<&AnyValue>) -> String {
    body.and_then(extract_string_value).unwrap_or_default()
}

/// Encode `trace_id` bytes to 32-char hex string
fn encode_trace_id(bytes: &[u8]) -> String {
    if bytes.is_empty() || bytes.iter().all(|&b| b == 0) {
        return "0".repeat(32);
    }
    // Ensure exactly 16 bytes (128 bits) -> 32 hex chars
    let mut padded = vec![0u8; 16];
    let start = 16_usize.saturating_sub(bytes.len());
    let copy_len = bytes.len().min(16);
    padded[start..start + copy_len].copy_from_slice(&bytes[..copy_len]);
    hex::encode(padded)
}

/// Encode `span_id` bytes to 16-char hex string
fn encode_span_id(bytes: &[u8]) -> String {
    if bytes.is_empty() || bytes.iter().all(|&b| b == 0) {
        return "0".repeat(16);
    }
    // Ensure exactly 8 bytes (64 bits) -> 16 hex chars
    let mut padded = vec![0u8; 8];
    let start = 8_usize.saturating_sub(bytes.len());
    let copy_len = bytes.len().min(8);
    padded[start..start + copy_len].copy_from_slice(&bytes[..copy_len]);
    hex::encode(padded)
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn test_encode_trace_id() {
        let bytes = vec![
            0x01, 0x02, 0x03, 0x04, 0x05, 0x06, 0x07, 0x08, 0x09, 0x0a, 0x0b, 0x0c, 0x0d, 0x0e,
            0x0f, 0x10,
        ];
        assert_eq!(encode_trace_id(&bytes), "0102030405060708090a0b0c0d0e0f10");
    }

    #[test]
    fn test_encode_empty_trace_id() {
        assert_eq!(encode_trace_id(&[]), "00000000000000000000000000000000");
        assert_eq!(
            encode_trace_id(&[0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0]),
            "00000000000000000000000000000000"
        );
    }

    #[test]
    fn test_encode_span_id() {
        let bytes = vec![0x01, 0x02, 0x03, 0x04, 0x05, 0x06, 0x07, 0x08];
        assert_eq!(encode_span_id(&bytes), "0102030405060708");
    }

    #[test]
    fn test_encode_empty_span_id() {
        assert_eq!(encode_span_id(&[]), "0000000000000000");
    }

    #[test]
    fn test_convert_attributes() {
        let attrs = vec![
            KeyValue {
                key: "string_key".to_string(),
                value: Some(AnyValue {
                    value: Some(any_value::Value::StringValue("hello".to_string())),
                }),
                ..Default::default()
            },
            KeyValue {
                key: "int_key".to_string(),
                value: Some(AnyValue {
                    value: Some(any_value::Value::IntValue(42)),
                }),
                ..Default::default()
            },
            KeyValue {
                key: "bool_key".to_string(),
                value: Some(AnyValue {
                    value: Some(any_value::Value::BoolValue(true)),
                }),
                ..Default::default()
            },
        ];

        let result = convert_attributes(&attrs);
        assert_eq!(result.get("string_key"), Some(&"hello".to_string()));
        assert_eq!(result.get("int_key"), Some(&"42".to_string()));
        assert_eq!(result.get("bool_key"), Some(&"true".to_string()));
    }

    #[test]
    fn test_convert_single_log_fallback_to_attributes() {
        // Empty protocol fields but valid attributes (otelslog bridge scenario)
        let record = LogRecord {
            trace_id: vec![], // empty
            span_id: vec![],  // empty
            attributes: vec![
                KeyValue {
                    key: "trace_id".to_string(),
                    value: Some(AnyValue {
                        value: Some(any_value::Value::StringValue(
                            "0102030405060708090a0b0c0d0e0f10".to_string(),
                        )),
                    }),
                    ..Default::default()
                },
                KeyValue {
                    key: "span_id".to_string(),
                    value: Some(AnyValue {
                        value: Some(any_value::Value::StringValue(
                            "0102030405060708".to_string(),
                        )),
                    }),
                    ..Default::default()
                },
            ],
            ..Default::default()
        };

        let log = convert_single_log(
            &record,
            &Arc::new(HashMap::new()),
            "",
            "",
            "",
            &Arc::new(HashMap::new()),
            "",
        );

        assert_eq!(log.trace_id, "0102030405060708090a0b0c0d0e0f10");
        assert_eq!(log.span_id, "0102030405060708");
    }

    #[test]
    fn test_convert_single_log_prefers_protocol_fields() {
        // Both protocol fields and attributes present - protocol fields should win
        let record = LogRecord {
            trace_id: vec![
                0x01, 0x02, 0x03, 0x04, 0x05, 0x06, 0x07, 0x08, 0x09, 0x0a, 0x0b, 0x0c, 0x0d, 0x0e,
                0x0f, 0x10,
            ],
            span_id: vec![0x01, 0x02, 0x03, 0x04, 0x05, 0x06, 0x07, 0x08],
            attributes: vec![KeyValue {
                key: "trace_id".to_string(),
                value: Some(AnyValue {
                    value: Some(any_value::Value::StringValue("different_trace".to_string())),
                }),
                ..Default::default()
            }],
            ..Default::default()
        };

        let log = convert_single_log(
            &record,
            &Arc::new(HashMap::new()),
            "",
            "",
            "",
            &Arc::new(HashMap::new()),
            "",
        );

        // Should use protocol fields, not attributes
        assert_eq!(log.trace_id, "0102030405060708090a0b0c0d0e0f10");
        assert_eq!(log.span_id, "0102030405060708");
    }

    #[test]
    fn test_convert_single_log_zero_protocol_fields_fallback() {
        // Protocol fields are all zeros - should fallback to attributes
        let record = LogRecord {
            trace_id: vec![0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0],
            span_id: vec![0, 0, 0, 0, 0, 0, 0, 0],
            attributes: vec![
                KeyValue {
                    key: "trace_id".to_string(),
                    value: Some(AnyValue {
                        value: Some(any_value::Value::StringValue(
                            "abcdef0123456789abcdef0123456789".to_string(),
                        )),
                    }),
                    ..Default::default()
                },
                KeyValue {
                    key: "span_id".to_string(),
                    value: Some(AnyValue {
                        value: Some(any_value::Value::StringValue(
                            "fedcba9876543210".to_string(),
                        )),
                    }),
                    ..Default::default()
                },
            ],
            ..Default::default()
        };

        let log = convert_single_log(
            &record,
            &Arc::new(HashMap::new()),
            "",
            "",
            "",
            &Arc::new(HashMap::new()),
            "",
        );

        assert_eq!(log.trace_id, "abcdef0123456789abcdef0123456789");
        assert_eq!(log.span_id, "fedcba9876543210");
    }

    #[test]
    fn test_convert_single_log_no_trace_context() {
        // Neither protocol fields nor attributes - should return zeros
        let record = LogRecord {
            trace_id: vec![],
            span_id: vec![],
            attributes: vec![],
            ..Default::default()
        };

        let log = convert_single_log(
            &record,
            &Arc::new(HashMap::new()),
            "",
            "",
            "",
            &Arc::new(HashMap::new()),
            "",
        );

        assert_eq!(log.trace_id, "00000000000000000000000000000000");
        assert_eq!(log.span_id, "0000000000000000");
    }

    fn kv_str(key: &str, value: &str) -> KeyValue {
        KeyValue {
            key: key.to_string(),
            value: Some(AnyValue {
                value: Some(any_value::Value::StringValue(value.to_string())),
            }),
            ..Default::default()
        }
    }

    #[test]
    fn test_convert_log_records_redacts_secrets_in_body_and_attributes() {
        use opentelemetry_proto::tonic::common::v1::InstrumentationScope;
        use opentelemetry_proto::tonic::logs::v1::{ResourceLogs, ScopeLogs};
        use opentelemetry_proto::tonic::resource::v1::Resource;

        let request = ExportLogsServiceRequest {
            resource_logs: vec![ResourceLogs {
                resource: Some(Resource {
                    attributes: vec![kv_str("api_key", "rk-secret-1")],
                    ..Default::default()
                }),
                scope_logs: vec![ScopeLogs {
                    scope: Some(InstrumentationScope {
                        name: "scope".to_string(),
                        attributes: vec![kv_str("x-alt-backend-token", "sk-secret-2")],
                        ..Default::default()
                    }),
                    log_records: vec![LogRecord {
                        body: Some(AnyValue {
                            value: Some(any_value::Value::StringValue(
                                "GET /cb?access_token=body-tok-3 Authorization: Bearer body-bearer-4"
                                    .to_string(),
                            )),
                        }),
                        attributes: vec![
                            kv_str("client_secret", "pw-secret-5"),
                            kv_str(
                                "url",
                                "https://alice:urlpw-6@example.test/x?token=qtok-7",
                            ),
                        ],
                        ..Default::default()
                    }],
                    ..Default::default()
                }],
                ..Default::default()
            }],
        };

        let logs = convert_log_records(&request);
        assert_eq!(logs.len(), 1);
        let log = &logs[0];
        assert!(
            !log.resource_attributes["api_key"].contains("rk-secret-1"),
            "resource attribute leaked: {:?}",
            log.resource_attributes["api_key"]
        );
        assert!(
            !log.scope_attributes["x-alt-backend-token"].contains("sk-secret-2"),
            "scope attribute leaked: {:?}",
            log.scope_attributes["x-alt-backend-token"]
        );
        for secret in ["body-tok-3", "body-bearer-4"] {
            assert!(
                !log.body.contains(secret),
                "body leaked {secret:?}: {:?}",
                log.body
            );
        }
        assert!(
            !log.log_attributes["client_secret"].contains("pw-secret-5"),
            "log attribute client_secret leaked: {:?}",
            log.log_attributes["client_secret"]
        );
        for secret in ["urlpw-6", "qtok-7"] {
            assert!(
                !log.log_attributes["url"].contains(secret),
                "log attribute url leaked {secret:?}: {:?}",
                log.log_attributes["url"]
            );
        }
    }

    #[test]
    fn test_convert_spans_redacts_secrets_in_attributes_events_links_and_status() {
        use opentelemetry_proto::tonic::resource::v1::Resource;
        use opentelemetry_proto::tonic::trace::v1::{
            ResourceSpans, ScopeSpans, Span, Status, span,
        };

        let request = ExportTraceServiceRequest {
            resource_spans: vec![ResourceSpans {
                resource: Some(Resource {
                    attributes: vec![kv_str("private_key", "sp-rk-1")],
                    ..Default::default()
                }),
                scope_spans: vec![ScopeSpans {
                    spans: vec![Span {
                        name: "req".to_string(),
                        attributes: vec![kv_str("authorization", "Bearer sp-auth-2")],
                        status: Some(Status {
                            code: 2,
                            message: "failed with client_secret=sp-pw-3".to_string(),
                        }),
                        events: vec![span::Event {
                            name: "ev".to_string(),
                            attributes: vec![kv_str("token", "sp-ev-4")],
                            ..Default::default()
                        }],
                        links: vec![span::Link {
                            attributes: vec![kv_str("secret_key", "sp-lk-5")],
                            ..Default::default()
                        }],
                        ..Default::default()
                    }],
                    ..Default::default()
                }],
                ..Default::default()
            }],
        };

        let spans = convert_spans(&request);
        assert_eq!(spans.len(), 1);
        let s = &spans[0];
        assert!(
            !s.resource_attributes["private_key"].contains("sp-rk-1"),
            "span resource attr leaked: {:?}",
            s.resource_attributes["private_key"]
        );
        assert!(
            !s.span_attributes["authorization"].contains("sp-auth-2"),
            "span attr leaked: {:?}",
            s.span_attributes["authorization"]
        );
        assert!(
            !s.status_message.contains("sp-pw-3"),
            "status_message leaked: {:?}",
            s.status_message
        );
        assert!(
            !s.events_nested[0].attributes["token"].contains("sp-ev-4"),
            "event attr leaked: {:?}",
            s.events_nested[0].attributes["token"]
        );
        assert!(
            !s.links_nested[0].attributes["secret_key"].contains("sp-lk-5"),
            "link attr leaked: {:?}",
            s.links_nested[0].attributes["secret_key"]
        );
    }

    #[test]
    fn test_extract_string_value_limits_array_nesting_depth() {
        use opentelemetry_proto::tonic::common::v1::ArrayValue;

        const DEPTH: usize = 64;
        const MAX_EXPECTED_DEPTH: usize = 32;

        let mut val = AnyValue {
            value: Some(any_value::Value::StringValue("leaf".to_string())),
        };
        for _ in 0..DEPTH {
            val = AnyValue {
                value: Some(any_value::Value::ArrayValue(ArrayValue {
                    values: vec![val],
                })),
            };
        }

        if let Some(rendered) = extract_string_value(&val) {
            let open_brackets = rendered.chars().filter(|&c| c == '[').count();
            assert!(
                open_brackets <= MAX_EXPECTED_DEPTH,
                "array nesting expanded without depth limit: {open_brackets} brackets > {MAX_EXPECTED_DEPTH}"
            );
        }
    }

    #[test]
    fn test_extract_string_value_limits_kvlist_nesting_depth() {
        use opentelemetry_proto::tonic::common::v1::KeyValueList;

        const DEPTH: usize = 64;
        const MAX_EXPECTED_DEPTH: usize = 32;

        let mut val = AnyValue {
            value: Some(any_value::Value::StringValue("leaf".to_string())),
        };
        for _ in 0..DEPTH {
            val = AnyValue {
                value: Some(any_value::Value::KvlistValue(KeyValueList {
                    values: vec![KeyValue {
                        key: "k".to_string(),
                        value: Some(val),
                        ..Default::default()
                    }],
                })),
            };
        }

        if let Some(rendered) = extract_string_value(&val) {
            let open_braces = rendered.chars().filter(|&c| c == '{').count();
            assert!(
                open_braces <= MAX_EXPECTED_DEPTH,
                "kvlist nesting expanded without depth limit: {open_braces} braces > {MAX_EXPECTED_DEPTH}"
            );
        }
    }

    // =========================================================================
    // Property-based tests
    // =========================================================================

    mod prop {
        use super::*;
        use proptest::prelude::*;

        proptest! {
            #[test]
            fn encode_trace_id_always_32_hex_chars(bytes in proptest::collection::vec(any::<u8>(), 0..32)) {
                let result = encode_trace_id(&bytes);
                prop_assert_eq!(result.len(), 32, "trace_id must be 32 hex chars");
                prop_assert!(result.chars().all(|c| c.is_ascii_hexdigit()),
                    "trace_id must be valid hex: {result}");
            }

            #[test]
            fn encode_span_id_always_16_hex_chars(bytes in proptest::collection::vec(any::<u8>(), 0..16)) {
                let result = encode_span_id(&bytes);
                prop_assert_eq!(result.len(), 16, "span_id must be 16 hex chars");
                prop_assert!(result.chars().all(|c| c.is_ascii_hexdigit()),
                    "span_id must be valid hex: {result}");
            }

            #[test]
            fn encode_trace_id_exact_16_bytes_roundtrips(bytes in proptest::collection::vec(any::<u8>(), 16..=16)) {
                let hex_str = encode_trace_id(&bytes);
                let decoded = hex::decode(&hex_str).unwrap();
                prop_assert_eq!(decoded, bytes);
            }

            #[test]
            fn encode_span_id_exact_8_bytes_roundtrips(bytes in proptest::collection::vec(any::<u8>(), 8..=8)) {
                let hex_str = encode_span_id(&bytes);
                let decoded = hex::decode(&hex_str).unwrap();
                prop_assert_eq!(decoded, bytes);
            }
        }
    }
}
