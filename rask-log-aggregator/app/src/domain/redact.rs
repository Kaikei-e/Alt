use std::borrow::Cow;
use std::sync::LazyLock;

use regex::{Captures, Regex};

use super::enriched_log::EnrichedLogEntry;

pub(crate) const REDACTED: &str = "[REDACTED]";

/// Compiled regex patterns used to strip credentials from ingested logs and
/// traces before they are logged or exported.
#[derive(Debug, Clone)]
pub struct RedactionPatterns {
    url_userinfo: Regex,
    query_param: Regex,
    bare_key_value: Regex,
    cookie_header: Regex,
    token_header: Regex,
    json_container_key: Regex,
    json_string_pair: Regex,
}

static DEFAULT_PATTERNS: LazyLock<RedactionPatterns> = LazyLock::new(|| match compile_patterns() {
    Ok(patterns) => patterns,
    Err(err) => panic!("built-in redaction regex literals must compile: {err}"),
});

/// Compile every secret-redaction regex.
///
/// # Errors
///
/// Returns [`regex::Error`] if any built-in pattern fails to compile.
pub fn compile_patterns() -> Result<RedactionPatterns, regex::Error> {
    Ok(RedactionPatterns {
        url_userinfo: Regex::new(r#"([A-Za-z][A-Za-z0-9+.\-]*://)[^\s/@"'?#]*:[^\s/@"'?#]*@"#)?,
        query_param: Regex::new(
            r#"([?&;])([A-Za-z0-9_.\-]+)=("(?:[^"\\]|\\.)*"|'(?:[^'\\]|\\.)*'|[^&\s"'#]*)"#,
        )?,
        bare_key_value: Regex::new(
            r#"(^|[\s,])([A-Za-z0-9_.\-]+)=("(?:[^"\\]|\\.)*"|'(?:[^'\\]|\\.)*'|[^\s,&;"'#]+)"#,
        )?,
        // Cookie headers hold `name=value; name=value` pairs, so the value runs to the
        // end of the line or the next unescaped quote.
        cookie_header: Regex::new(r#"(?i)\b(set-cookie|cookie)(\s*[:=]\s*)(?:[^\r\n"\\]|\\.)*"#)?,
        // Single-credential headers: an optional auth scheme plus one token.
        token_header: Regex::new(
            r#"(?i)\b((?:proxy-)?authorization\s*[:=]\s*(?:(?:bearer|basic|digest|token|negotiate)\s+)?|x-[a-z0-9-]*-(?:token|secret|key)\s*[:=]\s*)(?:[^\s,;"\\]|\\.)+"#,
        )?,
        json_container_key: Regex::new(r#""([A-Za-z0-9_.\-]+)"\s*:\s*[\[{]"#)?,
        json_string_pair: Regex::new(r#""([A-Za-z0-9_.\-]+)"(\s*:\s*)"(?:[^"\\]|\\.)*""#)?,
    })
}

/// Returns `true` when `name` denotes a credential-bearing field or attribute.
#[must_use]
pub fn is_sensitive_name(name: &str) -> bool {
    const EXACT: &[&str] = &[
        "authorization",
        "proxy_authorization",
        "cookie",
        "set_cookie",
        "token",
        "secret",
        "password",
        "passwd",
        "pwd",
        "apikey",
        "api_key",
        "session",
        "session_id",
        "credential",
        "credentials",
        "secret_key",
        "private_key",
        "access_key",
    ];
    const SUFFIXES: &[&str] = &[
        "_token",
        "_secret",
        "_password",
        "_passwd",
        "_api_key",
        "_apikey",
        "_credential",
        "_credentials",
        "_secret_key",
        "_private_key",
        "_access_key",
    ];
    let normalized = name.to_ascii_lowercase().replace('-', "_");
    EXACT.contains(&normalized.as_str())
        || SUFFIXES.iter().any(|suffix| normalized.ends_with(suffix))
        || (normalized.starts_with("x_")
            && (normalized.contains("token")
                || normalized.contains("secret")
                || normalized.ends_with("_key")))
}

fn is_sensitive_query_name(name: &str) -> bool {
    let lower = name.to_ascii_lowercase();
    is_sensitive_name(&lower)
        || matches!(
            lower.as_str(),
            "auth" | "key" | "sig" | "signature" | "code" | "sid"
        )
}

/// Index just past the bracket pair opened at `open`; the end of the text when unbalanced.
fn container_end(text: &str, open: usize) -> usize {
    let bytes = text.as_bytes();
    let mut depth = 0usize;
    let mut in_string = false;
    let mut i = open;
    while let Some(&byte) = bytes.get(i) {
        match byte {
            b'\\' if in_string => i += 1,
            b'"' => in_string = !in_string,
            b'[' | b'{' if !in_string => depth += 1,
            b']' | b'}' if !in_string => {
                depth = depth.saturating_sub(1);
                if depth == 0 {
                    return i + 1;
                }
            }
            _ => {}
        }
        i += 1;
    }
    bytes.len()
}

fn redact_json_containers<'a>(input: &'a str, json_container_key: &Regex) -> Cow<'a, str> {
    let mut out = String::new();
    let mut copied = 0;
    let mut pos = 0;
    while let Some(captures) = json_container_key.captures_at(input, pos) {
        let Some(whole) = captures.get(0) else {
            break;
        };
        let Some(key) = captures.get(1).map(|m| m.as_str()) else {
            pos = whole.end();
            continue;
        };
        if is_sensitive_name(key) {
            let end = container_end(input, whole.end().saturating_sub(1));
            if let Some(prefix) = input.get(copied..whole.start()) {
                out.push_str(prefix);
            }
            out.push('"');
            out.push_str(key);
            out.push_str("\":\"");
            out.push_str(REDACTED);
            out.push('"');
            copied = end;
            pos = end;
        } else {
            pos = whole.end();
        }
    }
    if copied == 0 {
        return Cow::Borrowed(input);
    }
    if let Some(tail) = input.get(copied..) {
        out.push_str(tail);
    }
    Cow::Owned(out)
}

fn capture_str<'a>(captures: &'a Captures<'a>, index: usize) -> &'a str {
    captures.get(index).map_or("", |m| m.as_str())
}

/// Masks sensitive credentials inside free-form log or attribute text using the
/// process-wide compiled pattern set.
#[must_use]
pub fn redact_text(input: &str) -> Cow<'_, str> {
    redact_text_with(input, &DEFAULT_PATTERNS)
}

fn redact_text_with<'a>(input: &'a str, patterns: &RedactionPatterns) -> Cow<'a, str> {
    let mut text = Cow::Borrowed(input);
    if text.contains("://")
        && text.contains('@')
        && let Cow::Owned(s) = patterns
            .url_userinfo
            .replace_all(&text, format!("${{1}}{REDACTED}@"))
    {
        text = Cow::Owned(s);
    }
    if text.contains('=') {
        let replaced = patterns.query_param.replace_all(&text, |c: &Captures<'_>| {
            let name = capture_str(c, 2);
            if is_sensitive_query_name(name) {
                format!("{}{name}={REDACTED}", capture_str(c, 1))
            } else {
                capture_str(c, 0).to_string()
            }
        });
        if let Cow::Owned(s) = replaced {
            text = Cow::Owned(s);
        }
    }
    if let Cow::Owned(s) = patterns
        .cookie_header
        .replace_all(&text, format!("${{1}}${{2}}{REDACTED}"))
    {
        text = Cow::Owned(s);
    }
    if let Cow::Owned(s) = patterns
        .token_header
        .replace_all(&text, format!("${{1}}{REDACTED}"))
    {
        text = Cow::Owned(s);
    }
    if text.contains('=') {
        let replaced = patterns
            .bare_key_value
            .replace_all(&text, |c: &Captures<'_>| {
                let name = capture_str(c, 2);
                if is_sensitive_name(name) {
                    format!("{}{name}={REDACTED}", capture_str(c, 1))
                } else {
                    capture_str(c, 0).to_string()
                }
            });
        if let Cow::Owned(s) = replaced {
            text = Cow::Owned(s);
        }
    }
    if text.contains('"') {
        if let Cow::Owned(s) = redact_json_containers(&text, &patterns.json_container_key) {
            text = Cow::Owned(s);
        }
        let replaced = patterns
            .json_string_pair
            .replace_all(&text, |c: &Captures<'_>| {
                let name = capture_str(c, 1);
                if is_sensitive_name(name) {
                    format!("\"{name}\"{}\"{REDACTED}\"", capture_str(c, 2))
                } else {
                    capture_str(c, 0).to_string()
                }
            });
        if let Cow::Owned(s) = replaced {
            text = Cow::Owned(s);
        }
    }
    text
}

impl EnrichedLogEntry {
    /// Masks credentials across all free-text fields and sensitive keys in
    /// `fields` before the entry is exported.
    pub fn redact_sensitive(&mut self) {
        let patterns = &*DEFAULT_PATTERNS;
        if let Cow::Owned(redacted) = redact_text_with(&self.message, patterns) {
            self.message = redacted;
        }
        for field in [
            &mut self.path,
            &mut self.user_agent,
            &mut self.service_group,
            &mut self.method,
            &mut self.ip_address,
            &mut self.trace_id,
            &mut self.span_id,
        ] {
            if let Some(value) = field
                && let Cow::Owned(redacted) = redact_text_with(value, patterns)
            {
                *value = redacted;
            }
        }
        for (key, value) in &mut self.fields {
            if is_sensitive_name(key) {
                *value = REDACTED.to_string();
            } else if let Cow::Owned(redacted) = redact_text_with(value, patterns) {
                *value = redacted;
            }
        }
    }
}
