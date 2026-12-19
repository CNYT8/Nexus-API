use std::borrow::Cow;
use std::ops::Range;
use std::panic::{catch_unwind, AssertUnwindSafe};

use tiktoken_rs::{
    cl100k_base_singleton, o200k_base_singleton, p50k_base_singleton, p50k_edit_singleton,
    r50k_base_singleton, CoreBPE,
};
use unicode_general_category::{get_general_category, GeneralCategory};

use crate::text::go_lower_str;

pub const MAX_TOKEN_RUN_BYTES: usize = 1024;
pub const MAX_TOKEN_CHUNK_BYTES: usize = 64 * 1024;

/// The subset of tiktoken encodings reachable through the Go tokenizer's
/// `getTokenEncoder`/`tokenizer.ForModel` mapping.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum Encoding {
    Cl100kBase,
    O200kBase,
    P50kBase,
    R50kBase,
    P50kEdit,
}

impl Encoding {
    fn bpe(self) -> &'static CoreBPE {
        match self {
            Encoding::Cl100kBase => cl100k_base_singleton(),
            Encoding::O200kBase => o200k_base_singleton(),
            Encoding::P50kBase => p50k_base_singleton(),
            Encoding::R50kBase => r50k_base_singleton(),
            Encoding::P50kEdit => p50k_edit_singleton(),
        }
    }
}

/// Mirrors `service.getTokenEncoder` as of tiktoken-go/tokenizer v0.6.2.
///
/// The Go function first applies the explicit legacy/modern model rules and
/// then falls back to `tokenizer.ForModel`. Any unsupported model falls back
/// to the default cl100k encoder, so this function never fails.
pub fn encoding_for_model(model: &str) -> Encoding {
    let model = model.strip_prefix("ft:").unwrap_or(model);
    let model = if model.bytes().all(|b| b.is_ascii() && !b.is_ascii_uppercase()) {
        Cow::Borrowed(model)
    } else {
        Cow::Owned(go_lower_str(model))
    };

    let legacy = model == "gpt-4"
        || model.starts_with("gpt-4-")
        || model.starts_with("gpt-3.5")
        || model.starts_with("gpt-35");
    if legacy {
        return Encoding::Cl100kBase;
    }
    if model.starts_with("gpt-")
        || model.starts_with("chatgpt-")
        || model.starts_with("o1")
        || model.starts_with("o3")
        || model.starts_with("o4")
    {
        return Encoding::O200kBase;
    }

    // After the overrides above, only the legacy p50k/r50k names select
    // anything other than the cl100k default in tokenizer.ForModel v0.6.2.
    match model.as_ref() {
        "text-davinci-003"
        | "text-davinci-002"
        | "code-davinci-001"
        | "code-davinci-002"
        | "code-cushman-002"
        | "code-cushman-001"
        | "davinci-codex"
        | "cushman-codex" => Encoding::P50kBase,
        "text-davinci-001"
        | "text-curie-001"
        | "text-babbage-001"
        | "text-ada-001"
        | "davinci"
        | "curie"
        | "babbage"
        | "ada"
        | "text-similarity-davinci-001"
        | "text-similarity-curie-001"
        | "text-similarity-babbage-001"
        | "text-similarity-ada-001"
        | "text-search-davinci-doc-001"
        | "text-search-curie-doc-001"
        | "text-search-babbage-doc-001"
        | "text-search-ada-doc-001"
        | "code-search-babbage-code-001"
        | "code-search-ada-code-001" => Encoding::R50kBase,
        "text-davinci-edit-001" | "code-davinci-edit-001" => Encoding::P50kEdit,
        _ => Encoding::Cl100kBase,
    }
}

/// Mirrors Go's `unicode.IsLetter || unicode.IsMark` / `IsNumber` / `IsSpace`
/// run classification used to bound pathological BPE runs.
fn token_run_class(c: char) -> u8 {
    // Common ASCII text need not consult the Unicode category tables.
    match c {
        'A'..='Z' | 'a'..='z' => return 1,
        '0'..='9' => return 2,
        '\t'..='\r' | ' ' => return 3,
        '\0'..='\x7f' => return 4,
        _ => {}
    }
    match get_general_category(c) {
        GeneralCategory::UppercaseLetter
        | GeneralCategory::LowercaseLetter
        | GeneralCategory::TitlecaseLetter
        | GeneralCategory::ModifierLetter
        | GeneralCategory::OtherLetter
        | GeneralCategory::NonspacingMark
        | GeneralCategory::SpacingMark
        | GeneralCategory::EnclosingMark => 1,
        GeneralCategory::DecimalNumber
        | GeneralCategory::LetterNumber
        | GeneralCategory::OtherNumber => 2,
        _ if c.is_whitespace() => 3,
        _ => 4,
    }
}

/// Select the original Go byte boundaries, not boundaries in a transcoded string.
fn count_chunks(
    runes: impl Iterator<Item = (usize, char)>,
    len: usize,
    mut count: impl FnMut(Range<usize>) -> usize,
) -> usize {
    let (mut total, mut start, mut run_start, mut run_class) = (0, 0, 0, 0);
    for (i, r) in runes {
        let class = token_run_class(r);
        if class != run_class {
            run_class = class;
            run_start = i;
        }
        if i - start >= MAX_TOKEN_CHUNK_BYTES || (class != 2 && i - run_start >= MAX_TOKEN_RUN_BYTES) {
            total += count(start..i);
            start = i;
            run_start = i;
        }
    }
    total + count(start..len)
}

fn count_ordinary(bpe: &CoreBPE, chunk: &str) -> usize {
    // Keep the billing safety net local to the failing chunk. The other chunks
    // of the same request still get their normal token counts.
    catch_unwind(AssertUnwindSafe(|| bpe.encode_ordinary(chunk).len()))
        .unwrap_or_else(|_| chunk.chars().count())
}

pub fn count_tokens(encoding: Encoding, text: &str) -> usize {
    if text.is_empty() {
        return 0;
    }
    let bpe = encoding.bpe();
    count_chunks(text.char_indices(), text.len(), |range| count_ordinary(bpe, &text[range]))
}

/// Go strings can contain arbitrary bytes. The previous regex codec operated
/// on Go runes: one U+FFFD per malformed byte, not per malformed sequence.
/// The common valid-UTF-8 path does not allocate a normalized input string.
pub(crate) fn count_token_bytes(encoding: Encoding, bytes: &[u8]) -> usize {
    if let Ok(text) = std::str::from_utf8(bytes) {
        return count_tokens(encoding, text);
    }
    let bpe = encoding.bpe();
    let mut offset = 0;
    let runes = bytes.utf8_chunks().flat_map(|part| {
        part.valid().chars().map(|c| (c, c.len_utf8()))
            .chain(part.invalid().iter().map(|_| (char::REPLACEMENT_CHARACTER, 1)))
    }).map(|(c, width)| {
        let i = offset;
        offset += width;
        (i, c)
    });
    count_chunks(runes, bytes.len(), |range| {
        let chunk = &bytes[range];
        let text = match std::str::from_utf8(chunk) {
            Ok(valid) => Cow::Borrowed(valid),
            Err(_) => {
                let mut s = String::with_capacity(chunk.len());
                for part in chunk.utf8_chunks() {
                    s.push_str(part.valid());
                    s.extend(part.invalid().iter().map(|_| char::REPLACEMENT_CHARACTER));
                }
                Cow::Owned(s)
            }
        };
        count_ordinary(bpe, &text)
    })
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn maps_models_like_go_tokenizer() {
        assert_eq!(encoding_for_model(""), Encoding::Cl100kBase);
        assert_eq!(encoding_for_model("gpt-4"), Encoding::Cl100kBase);
        assert_eq!(encoding_for_model("gpt-4-0613"), Encoding::Cl100kBase);
        assert_eq!(encoding_for_model("gpt-3.5-turbo"), Encoding::Cl100kBase);
        assert_eq!(encoding_for_model("gpt-35-turbo"), Encoding::Cl100kBase);
        assert_eq!(encoding_for_model("gpt-4o"), Encoding::O200kBase);
        assert_eq!(encoding_for_model("gpt-4o-2024-08-06"), Encoding::O200kBase);
        assert_eq!(encoding_for_model("gpt-4.1"), Encoding::O200kBase);
        assert_eq!(encoding_for_model("gpt-5"), Encoding::O200kBase);
        assert_eq!(encoding_for_model("chatgpt-4o-latest"), Encoding::O200kBase);
        assert_eq!(encoding_for_model("o1-preview"), Encoding::O200kBase);
        assert_eq!(encoding_for_model("o3-mini"), Encoding::O200kBase);
        assert_eq!(encoding_for_model("o4-mini"), Encoding::O200kBase);
        assert_eq!(encoding_for_model("ft:gpt-4o:org:2024"), Encoding::O200kBase);
        assert_eq!(encoding_for_model("FT:gpt-4o"), Encoding::Cl100kBase);
        assert_eq!(encoding_for_model("gpt-oss-20b"), Encoding::O200kBase);
        assert_eq!(encoding_for_model("text-embedding-ada-002"), Encoding::Cl100kBase);
        assert_eq!(encoding_for_model("text-davinci-003"), Encoding::P50kBase);
        assert_eq!(encoding_for_model("davinci"), Encoding::R50kBase);
        assert_eq!(
            encoding_for_model("text-davinci-edit-001"),
            Encoding::P50kEdit
        );
        assert_eq!(encoding_for_model("gpt2"), Encoding::Cl100kBase);
        assert_eq!(encoding_for_model("unknown-model"), Encoding::Cl100kBase);
    }

    #[test]
    fn classifies_runes_like_go_unicode_predicates() {
        assert_eq!(token_run_class('a'), 1);
        assert_eq!(token_run_class('\u{0301}'), 1); // combining mark
        assert_eq!(token_run_class('\u{2160}'), 2); // Roman numeral, Nl
        assert_eq!(token_run_class('1'), 2);
        assert_eq!(token_run_class('\t'), 3);
        assert_eq!(token_run_class('\u{3000}'), 3);
        assert_eq!(token_run_class('!'), 4);
    }

    #[test]
    fn counts_basic_tokens() {
        assert_eq!(count_tokens(Encoding::Cl100kBase, ""), 0);
        assert_eq!(count_tokens(Encoding::Cl100kBase, "hello"), 1);
        assert_eq!(count_tokens(Encoding::Cl100kBase, "hello world"), 2);
        assert_eq!(count_tokens(Encoding::O200kBase, "hello world"), 2);
    }

    #[test]
    fn counts_special_token_text_as_ordinary_text() {
        let count = count_tokens(Encoding::Cl100kBase, "<|endoftext|>");
        assert!(
            count > 1,
            "special-token text must be counted as ordinary text, got {count}"
        );
    }

    #[test]
    fn splits_long_letter_runs_at_run_limit() {
        let text = "a".repeat(MAX_TOKEN_RUN_BYTES + 1);
        let bpe = Encoding::Cl100kBase.bpe();
        let expected = bpe.encode_ordinary(&text[..MAX_TOKEN_RUN_BYTES]).len()
            + bpe.encode_ordinary(&text[MAX_TOKEN_RUN_BYTES..]).len();
        assert_eq!(count_tokens(Encoding::Cl100kBase, &text), expected);
    }

    #[test]
    fn malformed_utf8_uses_go_runes_and_original_byte_boundaries() {
        let mut text = vec![b'!'; MAX_TOKEN_RUN_BYTES - 1];
        text.extend_from_slice(b"\xe2\x82!"); // two invalid bytes, not one replacement
        let bpe = Encoding::Cl100kBase.bpe();
        let first = format!("{}\u{fffd}", "!".repeat(MAX_TOKEN_RUN_BYTES - 1));
        let expected = bpe.encode_ordinary(&first).len() + bpe.encode_ordinary("\u{fffd}!").len();
        assert_eq!(count_token_bytes(Encoding::Cl100kBase, &text), expected);
    }

    #[test]
    fn does_not_split_digit_runs_at_run_limit() {
        let text = "1".repeat(MAX_TOKEN_RUN_BYTES + 1);
        let bpe = Encoding::Cl100kBase.bpe();
        let expected = bpe.encode_ordinary(&text).len();
        assert_eq!(count_tokens(Encoding::Cl100kBase, &text), expected);
    }

    #[test]
    fn splits_all_runs_at_chunk_limit() {
        let text = "1".repeat(MAX_TOKEN_CHUNK_BYTES + 1);
        let bpe = Encoding::Cl100kBase.bpe();
        let expected = bpe.encode_ordinary(&text[..MAX_TOKEN_CHUNK_BYTES]).len()
            + bpe.encode_ordinary(&text[MAX_TOKEN_CHUNK_BYTES..]).len();
        assert_eq!(count_tokens(Encoding::Cl100kBase, &text), expected);
    }
}
