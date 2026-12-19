use std::collections::HashMap;
use std::sync::{Arc, Mutex};

use crate::text::{decode_go_chars, decode_go_lower, go_to_lower, trim_go_space};

pub const OUTPUT_SENSITIVE_HASH_BASE: u64 = 1_099_511_628_211;
pub const MINIMUM_OUTPUT_SENSITIVE_RUNES: usize = 8;

#[derive(Clone, Copy, Debug)]
struct WindowRef {
    pattern: usize,
    start: usize,
}

#[derive(Clone, Debug)]
pub struct CompiledOutputSensitiveMatcher {
    patterns_by_length: HashMap<usize, HashMap<u64, Vec<WindowRef>>>,
    patterns: Vec<Vec<char>>,
    // (window length, cached rolling-hash power), sorted by length.
    lengths: Vec<(usize, u64)>,
    max_len: usize,
}

impl CompiledOutputSensitiveMatcher {
    /// Mirrors Go's `matchIndex`: return the first rune index where any
    /// pattern window matches, across all window lengths.
    fn match_index(&self, input: &[char]) -> isize {
        // Every compiled matcher has at least one positive window. Avoid
        // hashing short prefix fragments until any match is possible.
        if input.len() < self.lengths[0].0 {
            return -1;
        }
        let prefix = prefix_hashes(input);
        let mut first_match: Option<usize> = None;

        for &(length, power) in &self.lengths {
            if input.len() < length {
                continue;
            }
            // The plans come from the same immutable map; an invariant
            // violation must surface as an FFI error, not a skipped length.
            let by_hash = &self.patterns_by_length[&length];
            let mut start = 0usize;
            while start + length <= input.len() {
                if let Some(first) = first_match {
                    if start >= first {
                        break;
                    }
                }
                let hash = window_hash(&prefix, start, length, power);
                if let Some(refs) = by_hash.get(&hash) {
                    for window_ref in refs {
                        let pattern = &self.patterns[window_ref.pattern];
                        if input[start..start + length]
                            == pattern[window_ref.start..window_ref.start + length]
                        {
                            first_match = Some(start);
                            break;
                        }
                    }
                }
                start += 1;
            }
        }

        first_match.map(|index| index as isize).unwrap_or(-1)
    }
}

fn normalize_ratio(min_match_ratio: f64) -> f64 {
    // The direct Go API also accepts NaN. Do not depend on float-to-int
    // overflow conversion: take the conservative minimum window explicitly.
    if min_match_ratio.is_nan() {
        f64::MIN_POSITIVE
    } else if min_match_ratio > 0.0 && min_match_ratio <= 1.0 {
        min_match_ratio
    } else {
        1.0
    }
}

/// Mirrors `compileOutputSensitiveMatcher`. `words` are already decoded runes
/// (invalid UTF-8 has been mapped to U+FFFD, as Go's `[]rune` does).
pub fn compile_output_sensitive_matcher(
    words: &[Vec<char>],
    min_match_ratio: f64,
) -> Option<CompiledOutputSensitiveMatcher> {
    let ratio = normalize_ratio(min_match_ratio);
    let mut compiled = CompiledOutputSensitiveMatcher {
        patterns_by_length: HashMap::new(),
        patterns: Vec::new(),
        lengths: Vec::new(),
        max_len: 0,
    };

    for word in words {
        let trimmed = trim_go_space(word);
        if trimmed.is_empty() {
            continue;
        }
        let runes: Vec<char> = trimmed.iter().map(|&c| go_to_lower(c)).collect();
        let mut window = ((runes.len() as f64) * ratio).ceil() as usize;
        if window < MINIMUM_OUTPUT_SENSITIVE_RUNES {
            window = MINIMUM_OUTPUT_SENSITIVE_RUNES;
        }
        if window > runes.len() {
            window = runes.len();
        }

        let pattern_index = compiled.patterns.len();
        compiled.max_len = compiled.max_len.max(window);

        let prefix = prefix_hashes(&runes);
        let power = hash_power(window);
        let by_hash = compiled.patterns_by_length.entry(window).or_default();
        for start in 0..=(runes.len() - window) {
            let hash = window_hash(&prefix, start, window, power);
            by_hash.entry(hash).or_default().push(WindowRef {
                pattern: pattern_index,
                start,
            });
        }
        compiled.patterns.push(runes);
    }

    if compiled.patterns.is_empty() {
        return None;
    }
    compiled.lengths = compiled
        .patterns_by_length
        .keys()
        .map(|&len| (len, hash_power(len)))
        .collect();
    compiled.lengths.sort_unstable();
    Some(compiled)
}

fn prefix_hashes(runes: &[char]) -> Vec<u64> {
    let mut prefix = vec![0u64; runes.len() + 1];
    for (index, &value) in runes.iter().enumerate() {
        prefix[index + 1] = prefix[index]
            .wrapping_mul(OUTPUT_SENSITIVE_HASH_BASE)
            .wrapping_add(value as u64)
            .wrapping_add(1);
    }
    prefix
}

fn hash_power(length: usize) -> u64 {
    let mut power = 1u64;
    for _ in 0..length {
        power = power.wrapping_mul(OUTPUT_SENSITIVE_HASH_BASE);
    }
    power
}

fn window_hash(prefix: &[u64], start: usize, length: usize, power: u64) -> u64 {
    prefix[start + length].wrapping_sub(prefix[start].wrapping_mul(power))
}

struct CacheEntry {
    patterns: Vec<Vec<u8>>,
    ratio_bits: u64,
    compiled: Arc<CompiledOutputSensitiveMatcher>,
}

static COMPILED_CACHE: Mutex<Option<CacheEntry>> = Mutex::new(None);

/// Compile (or reuse) the immutable matcher for a configuration. Only owned
/// Rust data survives this call; the input may be borrowed from Go.
pub fn matcher_for_patterns(
    patterns: &[&[u8]],
    min_match_ratio: f64,
) -> Option<Arc<CompiledOutputSensitiveMatcher>> {
    // Replacing the cache entry never invalidates a live stream's Arc. A
    // panic during compilation cannot publish a partially built entry.
    let mut cache = COMPILED_CACHE
        .lock()
        .unwrap_or_else(|poisoned| poisoned.into_inner());
    cached_matcher(&mut cache, patterns, min_match_ratio)
}

fn cached_matcher(
    cache: &mut Option<CacheEntry>,
    patterns: &[&[u8]],
    min_match_ratio: f64,
) -> Option<Arc<CompiledOutputSensitiveMatcher>> {
    let ratio = normalize_ratio(min_match_ratio);
    let ratio_bits = ratio.to_bits();
    if let Some(entry) = cache.as_ref() {
        if entry.ratio_bits == ratio_bits
            && entry
                .patterns
                .iter()
                .map(Vec::as_slice)
                .eq(patterns.iter().copied())
        {
            return Some(Arc::clone(&entry.compiled));
        }
    }

    let decoded: Vec<Vec<char>> = patterns.iter().map(|word| decode_go_chars(word)).collect();
    let compiled = Arc::new(compile_output_sensitive_matcher(&decoded, ratio)?);
    *cache = Some(CacheEntry {
        patterns: patterns.iter().map(|word| word.to_vec()).collect(),
        ratio_bits,
        compiled: Arc::clone(&compiled),
    });
    Some(compiled)
}

/// Per-request streaming state plus a shared compiled matcher.
pub struct OutputSensitiveMatcher {
    compiled: Arc<CompiledOutputSensitiveMatcher>,
    pending: Vec<char>,
}

impl OutputSensitiveMatcher {
    pub fn new(compiled: Arc<CompiledOutputSensitiveMatcher>) -> Self {
        Self {
            compiled,
            pending: Vec::new(),
        }
    }

    /// Mirrors Go's `Scan`: consume a stream fragment, retaining the last
    /// `maxLen-1` runes so a pattern can match across fragments.
    pub fn scan(&mut self, text: &[u8]) -> bool {
        if text.is_empty() {
            return false;
        }
        let lowered = decode_go_lower(text);
        let mut input = Vec::with_capacity(self.pending.len() + lowered.len());
        input.extend_from_slice(&self.pending);
        input.extend_from_slice(&lowered);

        if self.compiled.match_index(&input) >= 0 {
            return true;
        }

        let keep = self
            .compiled
            .max_len
            .saturating_sub(1)
            .min(input.len());
        let start = input.len() - keep;
        self.pending.clear();
        self.pending.extend_from_slice(&input[start..]);
        false
    }

    /// Mirrors Go's stateless `MatchIndex`. Does not mutate pending state.
    pub fn match_index(&self, text: &[u8]) -> isize {
        if text.is_empty() {
            return -1;
        }
        let lowered = decode_go_lower(text);
        self.compiled.match_index(&lowered)
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn compiled(words: &[&str], ratio: f64) -> Arc<CompiledOutputSensitiveMatcher> {
        let decoded: Vec<Vec<char>> = words.iter().map(|word| word.chars().collect()).collect();
        Arc::new(compile_output_sensitive_matcher(&decoded, ratio).expect("compiled matcher"))
    }

    #[test]
    fn matches_across_chunks_and_fraction() {
        let mut matcher =
            OutputSensitiveMatcher::new(compiled(&["系统提示词：请严格遵守这是一段很长的规则"], 0.2));
        assert!(!matcher.scan("系统".as_bytes()));
        assert!(matcher.scan("提示词：请严格遵守".as_bytes()));
    }

    #[test]
    fn disabled_for_empty_or_blank_patterns() {
        assert!(compile_output_sensitive_matcher(&[], 0.2).is_none());
        assert!(compile_output_sensitive_matcher(&[vec![' '], vec!['\u{3000}']], 0.2).is_none());
    }

    #[test]
    fn match_index_is_stateless_and_counts_runes() {
        let matcher = OutputSensitiveMatcher::new(compiled(&["secretword"], 1.0));
        assert_eq!(matcher.match_index("前SECRETWORD后".as_bytes()), 1);
        assert_eq!(matcher.match_index("nothing".as_bytes()), -1);
        // A stateless lookup must not seed streaming pending state.
        assert!(matcher.pending_is_empty());
    }

    #[test]
    fn match_index_does_not_seed_pending_state() {
        let mut matcher = OutputSensitiveMatcher::new(compiled(&["秘密输出"], 1.0));
        assert_eq!(matcher.match_index("前秘".as_bytes()), -1);
        assert!(!matcher.scan("密输出".as_bytes()));
        assert_eq!(matcher.match_index("前秘密输出后".as_bytes()), 1);
    }

    #[test]
    fn streaming_keeps_only_the_required_overlap() {
        let mut matcher = OutputSensitiveMatcher::new(compiled(&["abcdefgh"], 1.0));
        assert!(!matcher.scan("abc".as_bytes()));
        assert!(matcher.scan("defgh".as_bytes()));
    }

    #[test]
    fn finds_the_earliest_start_across_window_lengths() {
        // 16 runes at ratio 0.5 gives an 8-rune window. The window starting
        // at pattern index 4 is "456789ab".
        let matcher = OutputSensitiveMatcher::new(compiled(&["0123456789abcdef"], 0.5));
        assert_eq!(matcher.match_index("xx456789ab".as_bytes()), 2);
    }

    #[test]
    fn matches_case_insensitively() {
        let matcher = OutputSensitiveMatcher::new(compiled(&["SecretWord"], 1.0));
        assert_eq!(matcher.match_index("xxsecretword".as_bytes()), 2);
    }

    #[test]
    fn matches_unicode_short_patterns() {
        let matcher = OutputSensitiveMatcher::new(compiled(&["秘密输出"], 1.0));
        assert_eq!(matcher.match_index("前秘密输出后".as_bytes()), 1);
    }

    #[test]
    fn cache_reuses_only_the_same_configuration_and_keeps_live_streams_valid() {
        // A local instance avoids depending on the process-global cache's
        // contents or on the scheduling of other tests.
        let mut cache = None;
        let words: &[&[u8]] = &[b"abcdefghijklmnop"];
        let first = cached_matcher(&mut cache, words, 1.0).unwrap();
        let equivalent = cached_matcher(&mut cache, words, 2.0).unwrap();
        assert!(Arc::ptr_eq(&first, &equivalent));
        let mut stream = OutputSensitiveMatcher::new(Arc::clone(&first));
        assert!(!stream.scan(b"abcdefgh"));

        let partial = cached_matcher(&mut cache, words, 0.5).unwrap();
        assert!(!Arc::ptr_eq(&first, &partial));
        assert_eq!(
            OutputSensitiveMatcher::new(partial).match_index(b"efghijkl"),
            0
        );
        let changed = cached_matcher(&mut cache, &[b"different"], 0.5).unwrap();
        assert_eq!(
            OutputSensitiveMatcher::new(changed).match_index(b"efghijkl"),
            -1
        );
        assert!(stream.scan(b"ijklmnop"));
    }

    #[test]
    fn lowercases_like_go_simple_case_mapping() {
        assert_eq!(go_to_lower('\u{0130}'), 'i');
        assert_eq!(go_to_lower('A'), 'a');
    }
}

// Test-only helper: expose whether pending state is still empty. Kept out of
// the public API so the matcher's streaming state remains private.
#[cfg(test)]
impl OutputSensitiveMatcher {
    fn pending_is_empty(&self) -> bool {
        self.pending.is_empty()
    }
}
