//! Small Unicode helpers that mirror the Go implementations used by the
//! original modules.
//!
//! Go's `strings.ToLower` applies the simple per-rune case mapping. Rust's
//! `char::to_lowercase` can return multiple code points for a few characters
//! (for example U+0130), so we take the first code point to match Go's
//! `unicode.ToLower`. The first code point is the simple mapping for the
//! characters whose full mapping expands.

pub(crate) fn go_to_lower(c: char) -> char {
    c.to_lowercase().next().unwrap_or(c)
}

pub(crate) fn go_lower_str(value: &str) -> String {
    value.chars().map(go_to_lower).collect()
}

pub(crate) fn is_go_space(c: char) -> bool {
    // Go's unicode.IsSpace and Rust's char::is_whitespace both follow the
    // Unicode White_Space property (plus the same Latin-1 controls).
    c.is_whitespace()
}

pub(crate) fn trim_go_space(chars: &[char]) -> &[char] {
    let mut start = 0;
    let mut end = chars.len();
    while start < end && is_go_space(chars[start]) {
        start += 1;
    }
    while end > start && is_go_space(chars[end - 1]) {
        end -= 1;
    }
    &chars[start..end]
}

/// Decode bytes the way Go ranges over a string: valid UTF-8 becomes its
/// runes, while each invalid byte becomes U+FFFD.
pub(crate) fn decode_go_chars(bytes: &[u8]) -> Vec<char> {
    let mut out = Vec::new();
    let mut index = 0;
    while index < bytes.len() {
        match std::str::from_utf8(&bytes[index..]) {
            Ok(valid) => {
                out.extend(valid.chars());
                break;
            }
            Err(err) => {
                let valid = err.valid_up_to();
                if valid > 0 {
                    let prefix = std::str::from_utf8(&bytes[index..index + valid])
                        .expect("from_utf8 reported a valid prefix");
                    out.extend(prefix.chars());
                    index += valid;
                } else {
                    out.push('\u{FFFD}');
                    index += 1;
                }
            }
        }
    }
    out
}

pub(crate) fn decode_go_lower(bytes: &[u8]) -> Vec<char> {
    decode_go_chars(bytes).into_iter().map(go_to_lower).collect()
}
