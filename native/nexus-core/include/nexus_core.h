#ifndef NEXUS_CORE_H
#define NEXUS_CORE_H

#include <stddef.h>
#include <stdint.h>

/* Borrowed byte buffers are only read during the call; NULL is OK for len 0. */
/* Preload the default vocabulary: 0 on success, -1 on error. */
int32_t nexus_tokenizer_init(void);
/* Nonnegative token count, -1 on error. */
int64_t nexus_token_count(const uint8_t *model, size_t model_len, const uint8_t *text, size_t text_len);

typedef struct NexusSensitiveMatcher NexusSensitiveMatcher;
/* Patterns: little-endian u32 count followed by (u32 byte length, bytes).
 * 1: ready (caller owns *out); 0: no nonblank patterns; -1: error. */
int32_t nexus_sensitive_matcher_new(const uint8_t *patterns, size_t patterns_len, double ratio, NexusSensitiveMatcher **out);
/* A ready handle must outlive every call. Scan needs exclusive access;
 * free exactly once, after all scans/lookups using the handle have returned. */
void nexus_sensitive_matcher_free(NexusSensitiveMatcher *matcher);
/* 1: match; 0: clean; -1: error. */
int32_t nexus_sensitive_scan(NexusSensitiveMatcher *matcher, const uint8_t *text, size_t text_len);
/* Rune offset, -1 for no match, -2 for error. Does not update stream state. */
int64_t nexus_sensitive_match_index(const NexusSensitiveMatcher *matcher, const uint8_t *text, size_t text_len);

#endif
