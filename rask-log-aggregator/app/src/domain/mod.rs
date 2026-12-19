mod enriched_log;
mod otel;
mod redact;

pub use enriched_log::{EnrichedLogEntry, LogLevel};
pub use otel::{OTelLog, OTelTrace, SpanEvent, SpanKind, SpanLink, StatusCode};
pub use redact::{RedactionPatterns, compile_patterns, is_sensitive_name, redact_text};
