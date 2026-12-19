use std::panic::{catch_unwind, AssertUnwindSafe};
use std::ptr;
use std::slice;

use tiktoken_rs::cl100k_base_singleton;

use crate::sensitive::{matcher_for_patterns, OutputSensitiveMatcher};
use crate::tokenizer::{count_token_bytes, encoding_for_model};

/// Caller guarantees that `ptr` points to at least `len` readable bytes for
/// the duration of the FFI call. A zero length is allowed with a null pointer.
unsafe fn input_bytes<'a>(ptr: *const u8, len: usize) -> Option<&'a [u8]> {
    if len == 0 {
        return Some(&[]);
    }
    if ptr.is_null() || len > isize::MAX as usize {
        return None;
    }
    Some(slice::from_raw_parts(ptr, len))
}

// Borrow the input only for this call. Cache hits must not allocate a copy
// of every pattern; the cache takes its own bytes on a miss.
fn parse_patterns(bytes: &[u8]) -> Option<Vec<&[u8]>> {
    if bytes.len() < 4 {
        return None;
    }
    let count = u32::from_le_bytes(bytes[0..4].try_into().ok()?) as usize;
    let remaining = bytes.len() - 4;
    if count > remaining / 4 {
        return None;
    }

    let mut patterns = Vec::new();
    patterns.try_reserve_exact(count).ok()?;
    let mut offset = 4usize;
    for _ in 0..count {
        if bytes.len() - offset < 4 {
            return None;
        }
        let len = u32::from_le_bytes(bytes[offset..offset + 4].try_into().ok()?) as usize;
        offset += 4;
        if bytes.len() - offset < len {
            return None;
        }
        patterns.push(&bytes[offset..offset + len]);
        offset += len;
    }
    if offset != bytes.len() {
        return None;
    }
    Some(patterns)
}

#[no_mangle]
pub extern "C" fn nexus_tokenizer_init() -> i32 {
    match catch_unwind(AssertUnwindSafe(|| {
        // Match the Go startup path, which initializes the default cl100k
        // encoder before the first request.
        let _ = cl100k_base_singleton();
        0
    })) {
        Ok(code) => code,
        Err(_) => -1,
    }
}

/// Count tokens for `text` using the encoder selected for `model`.
///
/// Returns the count (0 for empty text), or -1 on invalid lengths, missing
/// buffers or a caught engine failure. Malformed bytes are counted as Go runes.
/// Nonempty buffers must be readable and remain valid throughout the call.
#[no_mangle]
pub unsafe extern "C" fn nexus_token_count(
    model_ptr: *const u8,
    model_len: usize,
    text_ptr: *const u8,
    text_len: usize,
) -> i64 {
    let result = catch_unwind(AssertUnwindSafe(|| -> i64 {
        let text_bytes = match unsafe { input_bytes(text_ptr, text_len) } {
            Some(bytes) => bytes,
            None => return -1,
        };
        if text_bytes.is_empty() {
            return 0;
        }
        let model_bytes = match unsafe { input_bytes(model_ptr, model_len) } {
            Some(bytes) => bytes,
            None => return -1,
        };
        // Model selection uses ASCII names/prefixes. Invalid bytes cannot be
        // part of such a prefix, but a valid leading model family still wins.
        let model = String::from_utf8_lossy(model_bytes);
        i64::try_from(count_token_bytes(encoding_for_model(&model), text_bytes)).unwrap_or(-1)
    }));
    result.unwrap_or(-1)
}

/// Create a stream handle from a u32 LE count followed by (u32 LE byte
/// length, raw bytes) pairs. Returns 1 for ready, 0 for a valid but empty
/// configuration, or -1 on failure. Only a ready result transfers ownership.
#[no_mangle]
pub unsafe extern "C" fn nexus_sensitive_matcher_new(
    patterns_ptr: *const u8,
    patterns_len: usize,
    min_match_ratio: f64,
    out: *mut *mut OutputSensitiveMatcher,
) -> i32 {
    if out.is_null() {
        return -1;
    }
    // The caller provides a writable output slot, disjoint from the input.
    unsafe { out.write(ptr::null_mut()) };
    let result = catch_unwind(AssertUnwindSafe(|| {
        let Some(bytes) = (unsafe { input_bytes(patterns_ptr, patterns_len) }) else {
            return -1;
        };
        let Some(patterns) = parse_patterns(bytes) else {
            return -1;
        };
        let Some(compiled) = matcher_for_patterns(&patterns, min_match_ratio) else {
            return 0;
        };
        let handle = Box::into_raw(Box::new(OutputSensitiveMatcher::new(compiled)));
        unsafe { out.write(handle) };
        1
    }));
    result.unwrap_or(-1)
}

/// Free once, after all calls borrowing this handle have returned.
#[no_mangle]
pub unsafe extern "C" fn nexus_sensitive_matcher_free(matcher: *mut OutputSensitiveMatcher) {
    if matcher.is_null() {
        return;
    }
    let _ = catch_unwind(AssertUnwindSafe(|| unsafe {
        drop(Box::from_raw(matcher));
    }));
}

/// Streaming scan. Returns 1 on a match, 0 when no match was found, and -1 on
/// invalid input or a caught panic. A match leaves pending state untouched,
/// matching the Go implementation. The caller serializes access to the handle.
#[no_mangle]
pub unsafe extern "C" fn nexus_sensitive_scan(
    matcher: *mut OutputSensitiveMatcher,
    text_ptr: *const u8,
    text_len: usize,
) -> i32 {
    if matcher.is_null() {
        return -1;
    }
    let result = catch_unwind(AssertUnwindSafe(|| -> i32 {
        let text = match unsafe { input_bytes(text_ptr, text_len) } {
            Some(bytes) => bytes,
            None => return -1,
        };
        let matcher = unsafe { &mut *matcher };
        if matcher.scan(text) {
            1
        } else {
            0
        }
    }));
    result.unwrap_or(-1)
}

/// Stateless match returning the first matching rune index, -1 for no match,
/// or -2 on failure. The caller excludes concurrent scans and frees.
#[no_mangle]
pub unsafe extern "C" fn nexus_sensitive_match_index(
    matcher: *const OutputSensitiveMatcher,
    text_ptr: *const u8,
    text_len: usize,
) -> i64 {
    if matcher.is_null() {
        return -2;
    }
    let result = catch_unwind(AssertUnwindSafe(|| -> i64 {
        let text = match unsafe { input_bytes(text_ptr, text_len) } {
            Some(bytes) => bytes,
            None => return -2,
        };
        let matcher = unsafe { &*matcher };
        matcher.match_index(text) as i64
    }));
    result.unwrap_or(-2)
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn parses_length_prefixed_patterns() {
        let mut data = Vec::new();
        data.extend_from_slice(&2u32.to_le_bytes());
        data.extend_from_slice(&3u32.to_le_bytes());
        data.extend_from_slice(b"abc");
        data.extend_from_slice(&0u32.to_le_bytes());
        assert_eq!(parse_patterns(&data), Some(vec![&b"abc"[..], &[][..]]));
    }

    #[test]
    fn sensitive_statuses_distinguish_disabled_clean_and_error() {
        // Even on failure, the constructor must clear a writable output slot.
        let mut out = ptr::NonNull::<OutputSensitiveMatcher>::dangling().as_ptr();
        unsafe {
            assert_eq!(
                nexus_sensitive_matcher_new(ptr::null(), 1, 1.0, &mut out),
                -1
            );
            assert!(out.is_null());
            let blank = b"\x01\0\0\0\x01\0\0\0 ";
            assert_eq!(
                nexus_sensitive_matcher_new(blank.as_ptr(), blank.len(), 1.0, &mut out),
                0
            );
            assert!(out.is_null());

            let word = b"\x01\0\0\0\x01\0\0\0x";
            assert_eq!(
                nexus_sensitive_matcher_new(word.as_ptr(), word.len(), 1.0, &mut out),
                1
            );
            assert!(!out.is_null());
            assert_eq!(nexus_sensitive_scan(out, ptr::null(), 1), -1);
            assert_eq!(nexus_sensitive_match_index(out, ptr::null(), 1), -2);
            assert_eq!(nexus_sensitive_scan(out, ptr::null(), 0), 0);
            assert_eq!(nexus_sensitive_match_index(out, ptr::null(), 0), -1);
            nexus_sensitive_matcher_free(out);
        }
    }

    #[test]
    fn rejects_truncated_or_trailing_pattern_data() {
        let mut data = Vec::new();
        data.extend_from_slice(&1u32.to_le_bytes());
        data.extend_from_slice(&3u32.to_le_bytes());
        data.extend_from_slice(b"abc");
        assert!(parse_patterns(&data).is_some());

        let mut truncated = data.clone();
        truncated.pop();
        assert!(parse_patterns(&truncated).is_none());

        let mut trailing = data;
        trailing.push(0);
        assert!(parse_patterns(&trailing).is_none());
    }
}
