#ifndef WHITEROOM_CORE_H
#define WHITEROOM_CORE_H

#include <stddef.h>
#include <stdint.h>

/* The C side of the core. ada/src/core-c_api.ads declares the same names, structs and codes. */

#define WR_OK 0
#define WR_BAD_CALL (-1)

/* What wr_uvarint_get returns besides WR_OK and WR_BAD_CALL. */
#define WR_SHORT 1
#define WR_BAD 2

/* The kinds of failure that a decoder returns, in the order of Core.Failures.Failure_Kind (a bad call is WR_BAD_CALL). */
#define WR_KIND_OK 0
#define WR_KIND_CORRUPT 1
#define WR_KIND_VERSION 2

typedef struct {
	uint32_t current;
	uint32_t max_body;
} wr_params;

/*
 * Why a decoder refused its input. kind is a WR_KIND_*; reason is the position of the reason in
 * Core.Failures.Reason, which Go turns into the text of the CorruptError. The numbers of the text are in args:
 *   bad format version, unknown envelope: the number; bad header size: the size; the header names generation and index:
 *   args[0] and args[1]; has n bytes, want m: args[0] and args[1].
 * For a version failure, args[0] is the version that the program does not read. span_off and span_len name stretches of
 * the buffer; offset is -1 for the whole file.
 */
typedef struct {
	uint32_t kind;
	uint32_t reason;
	uint64_t args[4];
	uint64_t span_off[2];
	uint64_t span_len[2];
	int64_t offset;
} wr_failure;

typedef struct {
	uint64_t gen;
	uint64_t index;
	uint64_t first_seq;
	uint64_t salt;
	uint32_t version;
	uint32_t reserved;
} wr_seg_header;

typedef struct {
	uint64_t counter;
	uint64_t gen;
	uint64_t seg;
	uint64_t end_off;
	uint64_t seq;
	uint32_t version;
	uint32_t rec_crc;
} wr_head_slot;

typedef struct {
	uint64_t gen;
	uint64_t seq;
	uint64_t seg;
	uint64_t off;
	uint64_t body_len;
	uint32_t version;
	uint32_t rec_crc;
	uint32_t body_crc;
	uint32_t reserved;
} wr_ckp_header;

/* The codes of wr_abi. */
#define WR_ABI_PARAMS 1
#define WR_ABI_FAILURE 2
#define WR_ABI_SEG_HEADER 3
#define WR_ABI_HEAD_SLOT 4
#define WR_ABI_CKP_HEADER 5
#define WR_ABI_REASONS 6 /* the number of reasons, not a size */

/* *out is set to the CRC-32C of p[0..n) continued from init (hash/crc32.Update); 0 on a bad call. */
int wr_crc32c(const uint8_t *p, size_t n, uint32_t init, uint32_t *out);

/* *out is the oldest format version the program reads, for the current version in p. */
int wr_oldest(const wr_params *p, uint32_t *out);

/*
 * ops.go's uvarint of b[from..n): WR_OK with *len the length of the encoding, WR_SHORT with *len 0 when b ends inside
 * the encoding (also an empty one), or WR_BAD with *len the magnitude of the negative number that uvarint returns (11
 * for an eleventh byte, 10 for a tenth over 1, the length for a last byte of 0 after another). *v is the value when
 * WR_OK, and 0 otherwise. A bad call (from > n) sets both to 0.
 */
int wr_uvarint_get(const uint8_t *b, size_t n, size_t from, uint64_t *v, size_t *len);

/* Writes the encoding of v to out[0..*len) (binary.AppendUvarint); out has room for 10 bytes. */
int wr_uvarint_put(uint8_t *out, uint64_t v, size_t *len);

/*
 * The decoders of the fixed-size formats return the kind of the failure (WR_KIND_*), or WR_BAD_CALL for a NULL pointer
 * (b may be NULL if n is 0), an n of 2^62 or more, or invalid params (current 0, max_body under 9 or over 2^28); the
 * outputs are zero then, or set to zero first. *f is set for every kind (zero for WR_KIND_OK). The other outputs are
 * zero unless the kind is WR_KIND_OK. They check as format.go does, in its order.
 *
 * parseSegHeader: the header at the start of b, the content of the segment named for generation gen and index index.
 */
int wr_seg_header_parse(const uint8_t *b, size_t n, const wr_params *p, uint64_t gen, uint64_t index, wr_seg_header *h,
	wr_failure *f);

/* parseHeadSlot: slot i (0 or 1) at the start of b. */
int wr_head_slot_parse(const uint8_t *b, size_t n, const wr_params *p, uint32_t i, wr_head_slot *s, wr_failure *f);

/*
 * parseHead: the valid slot with the larger counter of the head b. *older is 1 if a slot that has the magic of the head
 * has the version before the program's; it is set also when the kind is WR_KIND_CORRUPT.
 */
int wr_head_parse(const uint8_t *b, size_t n, const wr_params *p, wr_head_slot *s, uint32_t *older, wr_failure *f);

/* parseObjHeader: *version is the version of the header at the start of b. */
int wr_obj_header_parse(const uint8_t *b, size_t n, const wr_params *p, uint32_t *version, wr_failure *f);

/* parseCkpHeader: the header at the start of b. */
int wr_ckp_header_parse(const uint8_t *b, size_t n, const wr_params *p, wr_ckp_header *h, wr_failure *f);

/* parseCheckpoint without the decoding of the body: the header, the size of the file, and the CRC of the body. */
int wr_ckp_parse(const uint8_t *b, size_t n, const wr_params *p, wr_ckp_header *h, wr_failure *f);

/*
 * The encoders write the format of the version p->current, whatever version h has; they return WR_OK, or WR_BAD_CALL for
 * a NULL pointer or invalid params. out has room for 64 bytes (the header of a segment, a slot, a checkpoint) or 16
 * (the header of an object file).
 */
int wr_seg_header_put(uint8_t *out, const wr_params *p, const wr_seg_header *h);
int wr_head_slot_put(uint8_t *out, const wr_params *p, const wr_head_slot *s);
int wr_obj_header_put(uint8_t *out, const wr_params *p);
int wr_ckp_header_put(uint8_t *out, const wr_params *p, const wr_ckp_header *h);

/* The size in bytes of the struct the code names, as Ada lays it out; 0 for an unknown code. */
uint64_t wr_abi(uint32_t what);

size_t wr_nop(size_t n);

#endif
