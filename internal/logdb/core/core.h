#ifndef WHITEROOM_CORE_H
#define WHITEROOM_CORE_H

#include <stddef.h>
#include <stdint.h>

/* The C side of the core. Core.C_API and its children (ada/src/core-c_api*.ads) declare the same names, structs and
 * codes. */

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


/*
 * An op of a record body. The code is 1 put, 2 delete, 3 inline object, 4 file object, 5 event. What the code does not
 * use is 0. key_off, value_off and hash_off are positions in the body (for the encoder, in the bytes that it writes); a
 * delete and a file object have no value, so value_off is 0 (Go's valueOff). See wr_ops_next and wr_op_put.
 */
typedef struct {
	uint64_t table;
	uint64_t key_off;
	uint64_t key_len;
	uint64_t value_off;
	uint64_t value_len;
	uint64_t hash_off;
	uint64_t size;
	uint64_t number;
	uint64_t seq;
	uint32_t code;
	uint32_t reserved;
} wr_op;

/* The five counts that end a base. */
typedef struct {
	uint64_t parts;
	uint64_t keys;
	uint64_t objects;
	uint64_t events;
	uint64_t next_event;
} wr_counts;

/*
 * What a record body says before its ops: typ is 1 commit, 2 base, 3 base-end. part is that of a base; counts that of a
 * base-end; op_count is the number of ops of a commit or a base, which start at ops_first.
 */
typedef struct {
	uint64_t seq;
	uint64_t part;
	wr_counts counts;
	uint64_t op_count;
	uint64_t ops_first;
	uint32_t typ;
	uint32_t reserved;
} wr_body_info;

/* The state of the walk over the ops of a body; the caller keeps it, and does not change it. */
typedef struct {
	uint64_t pos;
	uint64_t left;
	uint64_t len;
	uint64_t check;
} wr_ops_cursor;


/* The three numbers that start the body of a checkpoint. */
typedef struct {
	uint64_t next_event;
	uint64_t events;
	uint64_t tables;
} wr_ckp_head;

/* The state of the walk over the body of a checkpoint; the caller keeps it, and does not change it. */
typedef struct {
	uint64_t pos;
	uint64_t tables_left;
	uint64_t keys_left;
	uint64_t objects_left;
	uint64_t prev_table;
	uint64_t prev_key_off;
	uint64_t prev_key_len;
	uint64_t viol_key_off;
	uint64_t viol_key_len;
	uint64_t viol_prev_off;
	uint64_t viol_prev_len;
	uint64_t prev_hash_off;
	uint64_t next_event;
	uint64_t events;
	uint64_t len;
	uint64_t check;
	uint32_t section;
	uint32_t has_prev_key;
	uint32_t viol;
	uint32_t has_prev_hash;
} wr_ckp_cursor;

/* The kinds of wr_ckp_item. */
#define WR_ITEM_TABLE 1
#define WR_ITEM_ENTRY 2
#define WR_ITEM_OBJECT 3
#define WR_ITEM_OBJECTS 4

/* The placements of an object (WR_ITEM_OBJECT). */
#define WR_PLACE_INLINE 1
#define WR_PLACE_FILE 2

/*
 * What the walk yields. kind is a WR_ITEM_*: WR_ITEM_TABLE has id and count (its keys), WR_ITEM_ENTRY the key and the
 * value (by position in the body and length), WR_ITEM_OBJECTS count (the number of the objects), WR_ITEM_OBJECT
 * hash_off and the placement (a WR_PLACE_*: WR_PLACE_INLINE by seg, off and size, WR_PLACE_FILE by size).
 */
typedef struct {
	uint64_t id;
	uint64_t count;
	uint64_t key_off;
	uint64_t key_len;
	uint64_t val_off;
	uint64_t val_len;
	uint64_t hash_off;
	uint64_t seg;
	uint64_t off;
	uint64_t size;
	uint32_t kind;
	uint32_t placement;
} wr_ckp_item;

/* The codes of wr_abi. */
#define WR_ABI_PARAMS 1
#define WR_ABI_FAILURE 2
#define WR_ABI_SEG_HEADER 3
#define WR_ABI_HEAD_SLOT 4
#define WR_ABI_CKP_HEADER 5
#define WR_ABI_REASONS 6 /* the number of reasons, not a size */
#define WR_ABI_OP 7
#define WR_ABI_BODY_INFO 8
#define WR_ABI_OPS_CURSOR 9
#define WR_ABI_COUNTS 10
#define WR_ABI_CKP_HEAD 11
#define WR_ABI_CKP_CURSOR 12
#define WR_ABI_CKP_ITEM 13
#define WR_ABI_SEG_NAME 14
#define WR_ABI_DECIDE 15
#define WR_ABI_DECIDE_EVENT 16
#define WR_ABI_SALVAGE 17
#define WR_ABI_SALVAGE_SEGMENT 18
#define WR_ABI_SALVAGE_EVENT 19
#define WR_ABI_WRITER 20
#define WR_ABI_INSTR 21
#define WR_ABI_OPEN_IN 22
#define WR_ABI_COMMIT_IN 23
#define WR_ABI_DIR_ENTRY 24
#define WR_ABI_ADOPT_IN 25
#define WR_ABI_INSTR_KINDS 26 /* the number of kinds, roles, writes and points, not sizes */
#define WR_ABI_ROLES 27
#define WR_ABI_WHATS 28
#define WR_ABI_POINTS 29
#define WR_ABI_CHECKPOINT 30
#define WR_ABI_COMPACT 31
#define WR_ABI_COMPACT_IN 32
#define WR_ABI_OFFER 33

/* *out is set to the CRC-32C of p[0..n) continued from init (hash/crc32.Update); 0 on a bad call. */
int wr_crc32c(const uint8_t *p, size_t n, uint32_t init, uint32_t *out);

/* The same in software only (slicing-by-8). wr_crc32c uses the hardware for a big buffer, if the CPU has it. */
int wr_crc32c_soft(const uint8_t *p, size_t n, uint32_t init, uint32_t *out);

/* The hardware CRC alone, in C (ada/c/crc_hw.c; SSE4.2 on x86-64, the crc32 instructions on aarch64): sets *out and
 * returns 1, or returns 0 if the CPU has none (always on other CPUs than these) or p or out is NULL. The caller checks n. */
int wr_crc32c_hw(uint32_t init, const uint8_t *p, size_t n, uint32_t *out);

/* For the tests: wr_crc32c_hw as if the CPU's feature word were word (CPUID leaf 1 ECX on x86-64; AT_HWCAP on aarch64).
 * It returns 0 (nothing done), 1 (the one-stream path) or 2 (the interleaved path); it asks the real CPU for nothing,
 * so the caller gives only words whose instructions the CPU has. */
int wr_crc32c_hw_with(uint32_t word, uint32_t init, const uint8_t *p, size_t n, uint32_t *out);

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
 * zero unless the kind is WR_KIND_OK. They check as go_codec.go does, in its order.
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


/*
 * The formats of variable length (frames, record bodies, checkpoint bodies) look at buffers of up to 2^60 bytes: a
 * longer one is a bad call. The decoders return the kind of the failure, or WR_BAD_CALL, as those above do.
 *
 * parseFrame: the frame at the start of b, a segment with the salt. *body_len is the length of the body, which starts at
 * 8, and *frame_len the length of the frame, whenever the length field is valid (also with a reason; 0 otherwise);
 * *crc is the CRC field of a frame that is valid. max_body of p is Go's maxBody.
 */
int wr_frame_parse(const uint8_t *b, size_t n, uint64_t salt, const wr_params *p, uint32_t *body_len,
	size_t *frame_len, uint32_t *crc, wr_failure *f);

/*
 * appendFrame: writes the frame of body[0..len) for a segment with the salt to out, which has room for cap bytes and
 * does not overlap the body. len must be at least 9 and at most p->max_body, and cap at least the length of the frame
 * (8 + len rounded up to a multiple of 8). *written is the length of the frame.
 */
int wr_frame_put(uint8_t *out, size_t cap, uint64_t salt, const uint8_t *body, size_t len, const wr_params *p,
	size_t *written);

/* parseBody: the whole body, ops and all. The descriptors of the ops are for wr_ops_begin and wr_ops_next. */
int wr_body_parse(const uint8_t *b, size_t n, wr_body_info *info, wr_failure *f);

/*
 * The ops of a body, one batch at a time. wr_ops_begin checks the body as far as its ops (a base-end whole) and makes the
 * cursor. wr_ops_next reads up to cap ops from the cursor into ops, and sets *got. It checks every op again, and after
 * the last, that no byte is left: the first failure is that of parseBody, after the ops that came before it, which
 * *got counts. A cursor that was not made for a body of n bytes is a bad call; the cursor with no ops left gives *got 0.
 * The read decisions (wr_decide_next) read the body of a record once, and give the descriptors of its first ops with the
 * event: the cursor is for a record that has more ops than that call had room for.
 */
int wr_ops_begin(const uint8_t *b, size_t n, wr_ops_cursor *cursor, wr_body_info *info, wr_failure *f);
int wr_ops_next(const uint8_t *b, size_t n, wr_ops_cursor *cursor, wr_op *ops, size_t cap, size_t *got, wr_failure *f);

/*
 * The encoders of record bodies write at the start of out, which has room for cap bytes. wr_body_put_start writes the
 * 9 bytes of the type and the sequence number (appendBodyStart); wr_base_end_put the five counts that follow it
 * (appendBaseEnd). wr_op_size gives the length of the encoding of op, which sets the code, the table, the size, the
 * number and the sequence number, and the lengths of the key and of the value; wr_op_put writes it (appendOps), from
 * the key, the value and the hash (32 bytes), as the code uses them, and sets the places of the key, the value and the
 * hash in op, from the start of out. The stretches that are given must not overlap out. *written is the length.
 */
int wr_body_put_start(uint8_t *out, size_t cap, uint32_t typ, uint64_t seq, size_t *written);
int wr_base_end_put(uint8_t *out, size_t cap, const wr_counts *e, size_t *written);
int wr_op_size(const wr_op *op, size_t *size);
int wr_op_put(uint8_t *out, size_t cap, wr_op *op, const uint8_t *key, size_t klen, const uint8_t *value, size_t vlen,
	const uint8_t *hash, size_t hlen, size_t *written);


/*
 * The body of a checkpoint (the bytes after the header of 64 bytes; decodeCheckpoint), one batch of elements at a time.
 * wr_ckp_begin reads the next event, the events and the tables; wr_ckp_next reads up to cap elements into items, and sets
 * *got and *done (1 after the last element, when the body has been checked to its end). It checks, in the order of
 * decodeCheckpoint: the numbers of the tables (in order, not 0, with keys), the keys of a table (in order: checked
 * when the table has been read), the hashes of the objects (in order), the places of the objects (a segment up to
 * seg_max, which is that of the header, an offset at or after 72, and a size up to p->max_body) and the counts of the
 * events. A cursor that was not made for a body of n bytes is a bad call.
 */
int wr_ckp_begin(const uint8_t *b, size_t n, wr_ckp_cursor *cursor, wr_ckp_head *h, wr_failure *f);
int wr_ckp_next(const uint8_t *b, size_t n, uint64_t seg_max, const wr_params *p, wr_ckp_cursor *cursor, wr_ckp_item *items,
	size_t cap, size_t *got, uint32_t *done, wr_failure *f);

/*
 * The writers of the elements of a checkpoint body (writeCheckpoint) write at the start of out, which has room for cap
 * bytes (at most 30 for the head, 20 for a table, 21 and the key and the value for an entry, 64 for an object),
 * and set *written. The key, the value and the hash (32 bytes) must not overlap out. The number of the objects is
 * written by wr_uvarint_put.
 */
int wr_ckp_head_put(uint8_t *out, size_t cap, const wr_ckp_head *h, size_t *written);
int wr_ckp_table_put(uint8_t *out, size_t cap, uint32_t id, uint64_t count, size_t *written);
int wr_ckp_entry_put(uint8_t *out, size_t cap, const uint8_t *key, size_t klen, const uint8_t *value, size_t vlen,
	size_t *written);
int wr_ckp_object_put(uint8_t *out, size_t cap, const uint8_t *hash, size_t hlen, uint32_t placement, uint64_t seg,
	uint64_t off, uint64_t size, size_t *written);


/*
 * The read decisions of go_decide.go (decide) as a step protocol. Go lists log/ and passes the segments, sorted by
 * (gen, index), both from 1; the checkpoint (NULL if there is none or it is damaged); and, with every call, the bytes
 * that the last event of the kind WR_EV_READ asked for. The core keeps no pointer: wr_decide holds scalars, and a call
 * that is not given the inputs that the context was made for, or bytes that are not those asked for, is a bad call
 * (WR_BAD_CALL): the whole event
 * struct is zeroed (the kind 0, and every field 0, read_to and cut too), and the context is as it was (wr_decide_begin
 * zeroes the context). absent is 1 only for the read of the first 64 bytes of segment 1 (head_read), with len 0: the
 * file is missing, or shrank while it was read (io.ErrUnexpectedEOF); a shorter file passes the bytes that it has.
 */
typedef struct {
	uint64_t gen;
	uint64_t index;
} wr_seg_name;

typedef struct {
	uint64_t w[48];
} wr_decide;

/* The kinds of event, in the order of Core.Decisions.Event_Kind (0 and 9 are not returned). */
#define WR_EV_READ 1
#define WR_EV_GENERATION 2
#define WR_EV_FROM_CHECKPOINT 3
#define WR_EV_RECORD 4
#define WR_EV_SEGMENT_END 5
#define WR_EV_IGNORED 6
#define WR_EV_DONE 7
#define WR_EV_FAIL 8

/* What a failure names: the file of the error. */
#define WR_PATH_NONE 0
#define WR_PATH_SEGMENT 1
#define WR_PATH_CHECKPOINT 2
#define WR_PATH_HEAD 3
#define WR_PATH_LOG 4

/* What a checkpoint came to, in an event of the kind WR_EV_DONE. */
#define WR_CKP_AS_READ 0
#define WR_CKP_USED 1
#define WR_CKP_STALE 2

/*
 * kind says which fields are set (the others are 0, read_to -1, cut -1):
 *   READ: gen, seg, read_to (read the bytes from 0 up to read_to, or to the end of the file if it is -1), head_read
 *     (only the first 64 bytes; a missing file, or one that shrank while it was read, is absent).
 *   GENERATION: gen; Go starts a state for it that has no record.
 *   FROM_CHECKPOINT: gen, seg, pos, version, first_seq, salt: Go takes the state of the checkpoint, whose log ends at
 *     pos in the segment seg; it measures the segments before seg, which the error of a failure stops.
 *   RECORD: seg, pos (where the frame starts), frame_len, body_len, typ, seq, part, ends, crc: the frame is valid and
 *     follows the rules of the sequence; its body is at pos+8 in the bytes. Go applies it, and a refusal ends it.
 *   SEGMENT_END: gen, seg, pos (the end of its records), records, version, first_seq, salt.
 *   IGNORED: gen is incomplete.
 *   DONE: gen, seg (the last that was done), pos (its end), records (that RECORD handed out), cut (where the last
 *     segment has a torn tail, or -1), remove (a torn last segment, or 0), ckp.
 *   FAIL: path, gen and seg (of the segment), and fail, which has the offset of the damage.
 */
typedef struct {
	uint32_t kind;
	uint32_t head_read;
	uint32_t version;
	uint32_t typ;
	uint32_t crc;
	uint32_t ckp;
	uint32_t path;
	uint32_t reserved;
	uint64_t gen;
	uint64_t seg;
	int64_t read_to;
	uint64_t first_seq;
	uint64_t salt;
	uint64_t seq;
	uint64_t part;
	wr_counts ends;
	uint64_t records;
	uint64_t remove;
	int64_t pos;
	int64_t frame_len;
	int64_t body_len;
	int64_t cut;
	wr_failure fail;
} wr_decide_event;

int wr_decide_begin(wr_decide *d, const wr_params *p, const wr_ckp_header *ck, const wr_seg_name *segs, size_t nsegs);
/*
 * ops, cap and got: when the event is WR_EV_RECORD, the core has read the body of the record once (the parse of
 * wr_body_parse), and has written the descriptors of its first min (n, cap) ops, in order, at ops, and *got is n, the
 * number of its ops, which may be more than cap (then the rest is for wr_ops_begin and wr_ops_next). For any other event
 * *got is 0, and what is at ops is not said. cap 0 gives *got and no descriptors (ops may be NULL then). The call is bad
 * (WR_BAD_CALL, and *got is 0 if it can be) if got is NULL, cap is over 2^20, ops is NULL with cap over 0, or the cap
 * descriptors (cap * sizeof (wr_op) bytes) share a byte with buf, the context, the event, got, or the inputs.
 */
int wr_decide_next(wr_decide *d, const wr_params *p, const wr_ckp_header *ck, const wr_seg_name *segs, size_t nsegs,
	const uint8_t *buf, size_t len, int absent, wr_decide_event *ev, wr_op *ops, size_t cap, size_t *got);

/* The size in bytes of the struct the code names, as Ada lays it out; 0 for an unknown code. */
uint64_t wr_abi(uint32_t what);

size_t wr_nop(size_t n);

/*
 * The salvage scan (go_salvage.go: checkpointFit, readSegment with decodeHeader, and scanBytes with findNext), which
 * decides from the bytes of the segments of one generation what a repair can read. The context is made by
 * wr_salvage_begin and kept by the caller, who does not change it; it holds scalars, no pointer. The buffers that the
 * calls are given are whole segments, up to 2^60 bytes. The calls return WR_BAD_CALL (a NULL pointer, a buffer that is
 * too long, bad params, a context that wr_salvage_begin did not make, or that wr_salvage_next is given for a buffer of
 * another length or another salt in its header: the outputs are zero then; any other number in a context is taken, and
 * read within the buffer), or the kind of the failure that stops the scan (WR_KIND_VERSION: a version that the program
 * does not read; *f or why has it, and args[0] the version), or WR_OK.
 */
typedef struct {
	uint64_t tag;
	uint64_t gen;
	uint64_t seq;
	uint64_t part;
	uint64_t ck_seq;
	uint64_t last_ev;
	uint64_t salt;
	uint64_t pos;
	uint64_t len;
	uint64_t check;
	uint32_t base;
	uint32_t use_ck;
	uint32_t last;
	uint32_t reserved;
} wr_salvage;

/* What readSegment decides from the header of a segment. */
#define WR_SALVAGE_SEG_SCAN 0         /* the header is read: the segment is scanned */
#define WR_SALVAGE_SEG_SCAN_RESCUED 1 /* the header was lost and its salt is rescued: the caller adds the span "bad
                                         header CRC" */
#define WR_SALVAGE_SEG_SCAN_FIRST 2   /* the first segment of a base: it gives the sequence number of the base
                                         (first_seq, q_seq) */
#define WR_SALVAGE_SEG_TORN_SEGMENT 3 /* a segment that was being begun when the writer crashed: nothing is in it */
#define WR_SALVAGE_SEG_GAP_WHOLE 4    /* the whole file cannot be read: why has the reason of its header */
#define WR_SALVAGE_SEG_VERSION 5      /* its header is of a version that is not read:
                                         the call returns WR_KIND_VERSION */

typedef struct {
	uint64_t salt;
	uint64_t first_seq;
	uint64_t q_seq; /* the sequence number that the scan has after the call (S in the base) */
	uint32_t decision;
	uint32_t reserved;
	wr_failure why;
} wr_salvage_seg;

/* The events of the scan, in the order of the kinds of Core.Salvage.Event_Kind. */
#define WR_SALVAGE_EV_END 0        /* nothing is left in the segment */
#define WR_SALVAGE_EV_RECORD 1     /* a frame that is a record that can be the next one */
#define WR_SALVAGE_EV_GAP 2        /* bytes that cannot be read, up to the next record that can be the next one */
#define WR_SALVAGE_EV_TORN 3       /* the scan ends in what Open cuts: a torn tail (the caller records it unless its
                                      cut has begun) */
#define WR_SALVAGE_EV_GAP_TO_END 4 /* bytes that cannot be read, up to the end of the segment: the scan ends */

/*
 * What the scan found. off is where the record or the damage starts in the segment; len is the length of the frame of a
 * record, or the number of bytes that cannot be read (a TORN event has none). A RECORD has pad (the bytes of padding of
 * a frame whose padding is not all zero), crc (that of its frame), body_len (its body is at off + 8), typ, seq, part,
 * counts, op_count, ev_lo and ev_hi (the lowest and the highest event number in it, or 0), lost (records are missing
 * before it; then lost_first and lost_last are their sequence numbers, 0 if not known) and was_base (it came in the
 * base). A GAP, a GAP_TO_END and a TORN have why, the reason of the damage at off. q_seq, q_part, q_base and last_ev are
 * the order of the records and the last event number after the step.
 */
typedef struct {
	uint64_t off;
	uint64_t len;
	uint64_t pad;
	uint64_t seq;
	uint64_t part;
	wr_counts counts;
	uint64_t op_count;
	uint64_t lost_first;
	uint64_t lost_last;
	uint64_t ev_lo;
	uint64_t ev_hi;
	uint64_t q_seq;
	uint64_t q_part;
	uint64_t last_ev;
	uint32_t body_len;
	uint32_t crc;
	uint32_t kind;
	uint32_t typ;
	uint32_t lost;
	uint32_t was_base;
	uint32_t q_base;
	uint32_t reserved;
	wr_failure why;
} wr_salvage_event;

/* Begins the scan of generation gen, with the checkpoint (use_ck 1) whose record has the sequence number ck_seq. */
int wr_salvage_begin(wr_salvage *c, uint64_t gen, uint32_t use_ck, uint64_t ck_seq);

/*
 * checkpointFit for the checkpoint ck, of the generation ck->gen: *use is 1 if it is used, and, if its record is in the
 * log, *frame_len is the length of its frame. present is 0 if the segment ck->seg is not in the log, and b is the
 * segment otherwise. A header of a version that is not read gives WR_KIND_VERSION.
 */
int wr_salvage_fit(uint32_t present, const uint8_t *b, size_t n, const wr_params *p, const wr_ckp_header *ck, uint32_t *use,
	size_t *frame_len, wr_failure *f);

/*
 * What readSegment decides from the header of the segment at index, whose bytes are b: scan it (the context then scans b
 * from the end of its header), or not. last is 1 for the last segment of the generation. A header of a version that
 * is not read gives WR_KIND_VERSION, with seg->why.
 */
int wr_salvage_segment(wr_salvage *c, const uint8_t *b, size_t n, const wr_params *p, uint64_t index, uint32_t last,
	wr_salvage_seg *seg);

/* The next event of the scan of the segment b, which wr_salvage_segment made the context for. */
int wr_salvage_next(wr_salvage *c, const uint8_t *b, size_t n, const wr_params *p, wr_salvage_event *ev);

/*
 * The write order (Core.Write_Order): the core returns the next instruction of the engine's writes (go_write.go commit
 * and apply, segment.go, Close's head), Go does what it says and answers with the outcome, and the context that the
 * core fills in is all that is kept between two calls. The core names no file: it names roles and numbers (the object i
 * of the commit, the directory of objects/ with a byte, the current segment, the new segment by gen, seg and first_seq,
 * the temporary file of a segment, log/, the engine's directory, head); Go keeps the names, the salts and the bytes.
 * wr_writer holds scalars and no pointer; the calls return WR_BAD_CALL (a NULL pointer, a length or a number out of its
 * range, or that contradict each other (has_records, end_off and cut), a context that the core did not write for these
 * params, one that the call cannot use, inputs that differ from those of the commit that the context is in, a table
 * that is not one: the instruction is zero then, and the context is as it was; wr_write_open zeroes it) or WR_OK.
 */
typedef struct {
	uint64_t w[64];
} wr_writer;

/* The kinds of instruction, in the order of Core.Write_Model.Instr_Kind. */
#define WR_I_NONE 0
#define WR_I_CREATE 1     /* makes the file of role (an object: index; a segment: gen, seg, first_seq) */
#define WR_I_WRITE 2      /* what, at off, size bytes (size 0: all of the object's header and data) */
#define WR_I_SYNC 3
#define WR_I_CLOSE 4
#define WR_I_RENAME 5     /* the temporary file of role to its name: an object's, or the current segment's */
#define WR_I_REMOVE 6
#define WR_I_TRUNCATE 7  /* the segment to off */
#define WR_I_MKDIR 8      /* the directory of objects/ with the byte index (Go makes "exists" an OK) */
#define WR_I_SYNC_DIR 9
#define WR_I_HEAD_WRITE 10
#define WR_I_HEAD_SYNC 11
#define WR_I_POINT 12     /* Go calls the hook point; an error is the outcome WR_O_ABORTED */
#define WR_I_SWITCH 13    /* Go goes on in the segment of role: the new one, or the replacement */
#define WR_I_PUBLISH 14   /* Go publishes the state */
#define WR_I_DONE 15
#define WR_I_FAIL 16      /* the operation's first error */
#define WR_I_STOP 17      /* stopped: the last error is the cause, or the stop that came before */
#define WR_I_MARK 18      /* Go marks the checkpoint as the last one (a marker, answered WR_O_OK) */
#define WR_I_CHECKPOINT 19 /* Go writes a checkpoint of the state that it has published, in a context of its own */
#define WR_I_WANT 20      /* Go offers the next item (index says which): a compaction's, answered by an offer */

/* The roles of the files, in the order of Core.Write_Model.Role_Kind. */
#define WR_R_NONE 0
#define WR_R_OBJ_TEMP 1   /* the temporary file of the object index of the commit */
#define WR_R_OBJ_DIR 2    /* the directory of objects/ with the byte index */
#define WR_R_OBJECTS 3
#define WR_R_CUR_SEG 4    /* the segment that the next record goes in */
#define WR_R_NEW_SEG 5    /* the segment of a rollover: gen, seg, first_seq */
#define WR_R_SEG_TEMP 6  /* the temporary file of a replacement of the current segment */
#define WR_R_TORN_SEG 7  /* the torn last segment that Open removes: gen, seg */
#define WR_R_LOG 8
#define WR_R_ROOT 9       /* the engine's directory */
#define WR_R_HEAD 10
#define WR_R_CKP_TEMP 11  /* the temporary file of a checkpoint */
#define WR_R_OTHER_SEG 12 /* a segment of another generation that a compaction removes: the index-th, the last first */
#define WR_R_GEN_SEG 13   /* a segment of the new generation of a compaction: gen, seg, first_seq */
#define WR_R_OLD_SEG 14   /* a segment of the old generation that a compaction removes: the index-th, the last first */

/* What a write writes, in the order of Core.Write_Model.What_Kind. */
#define WR_W_NONE 0
#define WR_W_OBJ_DATA 1   /* the object's header and data */
#define WR_W_SEG_HEADER 2 /* the header of the segment gen, seg, first_seq */
#define WR_W_FRAME 3      /* the frame of the record, at the end of the current segment */
#define WR_W_CKP_BODY 4   /* 64 zero bytes and the body of a checkpoint, which Go streams in as many writes as it needs */
#define WR_W_CKP_HEADER 5 /* the header of a checkpoint, at 0, size 64 */
#define WR_W_BASE_FRAME 6 /* the frame of a base record of a compaction, at off, size bytes */

/* The points of the hooks, in the order of Core.Write_Model.Point_Kind: "update:objects" and the others. */
#define WR_P_NONE 0
#define WR_P_OBJECTS 1
#define WR_P_WRITTEN 2
#define WR_P_SYNCED 3
#define WR_P_PUBLISHED 4
#define WR_P_CKP_SYNCED 5   /* "checkpoint:synced" */
#define WR_P_CKP_RENAMED 6  /* "checkpoint:renamed" */
#define WR_P_CKP_DONE 7     /* "checkpoint:done" */
#define WR_P_COMPACT_BASE 8       /* "compact:base" */
#define WR_P_COMPACT_BASE_END 9   /* "compact:base-end" */
#define WR_P_COMPACT_CHECKPOINT 10 /* "compact:checkpoint" */
#define WR_P_COMPACT_DELETE 11    /* "compact:delete" */

/* What Go answers: the I/O went well, it failed, or the hook of a point returned an error (only for a point). */
#define WR_O_OK 0
#define WR_O_FAILED 1
#define WR_O_ABORTED 2

/*
 * An instruction. ignore is 1 if Go does not look at the outcome (but answers, with WR_O_OK or WR_O_FAILED, or for a
 * point WR_O_OK or WR_O_ABORTED); count is 1 if a failed outcome is counted (a head write). A marker (SWITCH, PUBLISH)
 * is answered WR_O_OK. After DONE, FAIL or STOP no call of wr_write_next is valid.
 */
typedef struct {
	uint32_t kind;
	uint32_t role;
	uint32_t what;
	uint32_t point;
	uint32_t ignore;
	uint32_t count;
	uint64_t index;
	uint64_t gen;
	uint64_t seg;
	uint64_t first_seq;
	int64_t off;
	int64_t size;
} wr_instr;

/*
 * The segment that the next record goes in, as Open leaves it (end_off is cut if there is a cut, which the call
 * checks), and the cleanup. has_records is 1 exactly when end_off is past the 64 bytes of the header.
 */
typedef struct {
	uint64_t gen;
	uint64_t index;
	uint64_t first_seq;
	uint64_t end_off;
	int64_t cut;  /* -1: none */
	uint64_t torn; /* the index of a torn last segment to remove, or 0 */
	uint32_t version;
	uint32_t has_records;
} wr_open_in;

/*
 * What Go passes with every call of a commit: its object files in the order of tx.ops, the length of its frame, its
 * sequence number, the limit of a segment, and whether Go's engine has stopped. reserved is 0.
 */
typedef struct {
	uint64_t n;
	uint64_t frame_len;
	uint64_t seq;
	int64_t limit;
	uint32_t stopped;
	uint32_t reserved;
} wr_commit_in;

/*
 * The directories of a commit's object files, in the order of the first object in each: the byte of the directory
 * (objects/xx) and the index of the first object of the commit in it. At most 256 entries, each byte once; none if n
 * is 0, else the first entry has the object 0 and the others strictly later ones, all before n. reserved is 0.
 */
typedef struct {
	uint64_t first;
	uint32_t dir;
	uint32_t reserved;
} wr_dir_entry;

/*
 * What Go has of the segment that a compaction has left; the call compares it with the compaction's context. has_records is
 * 1 exactly when end_off is past the header.
 */
typedef struct {
	uint64_t gen;
	uint64_t index;
	uint64_t first_seq;
	uint64_t end_off;
	uint32_t version;
	uint32_t has_records;
} wr_adopt_in;

/* Begins Open's cleanup: [remove the torn segment] [truncate at the cut] sync the segment, sync log/, publish, head. */
int wr_write_open(wr_writer *w, const wr_params *p, const wr_open_in *in, wr_instr *ins);

/*
 * Begins a commit; w has no operation running. The core has the table of the directories, and Go passes it with every
 * call of the commit. If the context or Go has stopped, the instruction is STOP, with no I/O.
 */
int wr_write_commit(wr_writer *w, const wr_params *p, const wr_commit_in *in, const wr_dir_entry *dirs, size_t ndirs,
	wr_instr *ins);

/* Begins Close's head; stopped is 1 if Go's engine has stopped. If it or the context has, the instruction is DONE. */
int wr_write_close(wr_writer *w, const wr_params *p, int stopped, wr_instr *ins);

/*
 * The outcome of the instruction that is waiting, and the next one. in and dirs are those of the commit that w is in;
 * in is NULL and ndirs 0 in the other operations (dirs is not read then).
 */
int wr_write_next(wr_writer *w, const wr_params *p, const wr_commit_in *in, const wr_dir_entry *dirs, size_t ndirs,
	uint32_t outcome, wr_instr *ins);

/*
 * The write order of a checkpoint (Core.Ckpt_Order), a context of its own, since a checkpoint runs beside the commits: the
 * core returns the instructions of one checkpoint that Go has decided to write, in the order of checkpointLocked: create
 * the temporary file (WR_R_CKP_TEMP), write its body (WR_W_CKP_BODY), write its header at 0 (WR_W_CKP_HEADER, size 64),
 * sync, close, the point WR_P_CKP_SYNCED, rename to checkpoint, the point WR_P_CKP_RENAMED (ignore), sync the engine's
 * directory (WR_R_ROOT), WR_I_MARK (Go sets the last checkpoint), the point WR_P_CKP_DONE (ignore), DONE. Every call says
 * whether the writer has stopped (stopped, 0 or 1; it stays set in the context): after that the core asks for no write
 * or other file operation, only the close of the temporary file, the points and the mark, and ends with STOP (Go
 * returns its stop error) where Go's engine would stop; a failed instruction ends with FAIL (the first error of the
 * instructions that do not carry ignore), after the close (ignore) and the remove (ignore) of the temporary file, which
 * the stop leaves. wr_checkpoint holds scalars and no pointer. The calls return WR_BAD_CALL (a NULL pointer, a number
 * out of its range, a context that the core did not write, one that the call cannot use, an outcome that the
 * instruction cannot have: the instruction is zero then, and the context is as it was; wr_checkpoint_begin zeroes it)
 * or WR_OK. After DONE, FAIL or STOP no call of wr_checkpoint_next is valid.
 */
typedef struct {
	uint64_t w[8];
} wr_checkpoint;

/* Begins a checkpoint; stopped is 1 if the writer has stopped, which ends it with STOP and no I/O. */
int wr_checkpoint_begin(wr_checkpoint *w, int stopped, wr_instr *ins);

/* The outcome of the instruction that is waiting, and whether the writer has stopped by now: the next instruction. */
int wr_checkpoint_next(wr_checkpoint *w, uint32_t outcome, int stopped, wr_instr *ins);

/*
 * The write order of a compaction (Core.Compact_Order), a context of its own: go_compact.go's compaction (removeOthers,
 * upgradeFiles, the new generation's segments with their base frames, the end frame, the checkpoint and the head,
 * removeGeneration) and replaceSegment, as instructions. Go decides what is written and tells the core each item when
 * the core asks for it (the instruction WR_I_WANT, whose index says which: WR_WANT_*); the core orders the I/O of the
 * item (a rewritten file's create, write, sync, close and rename; a segment's create, header, sync and its frames) and
 * names the files by role and number: WR_R_OTHER_SEG and WR_R_OLD_SEG (the index-th, the last first), WR_R_OBJ_TEMP
 * (the index-th rewritten file), WR_R_OBJ_DIR (the byte), WR_R_GEN_SEG (gen, seg, first_seq) and WR_R_SEG_TEMP (gen,
 * seg, first_seq of the replaced segment). A WR_I_CHECKPOINT is the checkpoint of the new generation: Go writes it with
 * a wr_checkpoint of its own, and answers WR_O_OK or WR_O_FAILED. wr_compact holds scalars and no pointer.
 *
 * The calls return WR_BAD_CALL (a NULL pointer, a number out of its range, a context that the core did not write, an
 * outcome that the instruction cannot have, an offer that the wanted item does not take, a call after an end or at an
 * instruction that is not a want or is: the instruction is zero then, and the context is as it was; wr_compact_begin
 * zeroes it) or WR_OK. After DONE, FAIL or STOP no call is valid.
 */
typedef struct {
	uint64_t w[24];
} wr_compact;

/*
 * What a compaction starts from. old_gen is the generation that it makes the next of (1 up to 2^62 - 1); n_other the
 * segments of other generations that it removes first (up to 2^60); limit the size of a segment (any number: a frame goes
 * in a new segment if the last has a record and the frame would take it past limit); files 1
 * if objects are rewritten; replace 1 for the replacement of the empty segment seg (1 up to 2^62: then n_other is 0 and
 * files 0), else seg is 0.
 */
typedef struct {
	uint64_t old_gen;
	uint64_t first_seq;
	int64_t limit;
	uint64_t n_other;
	uint64_t seg;
	uint32_t files;
	uint32_t replace;
} wr_compact_in;

/* What a WR_I_WANT asks for (its index). */
#define WR_WANT_OBJECT 0 /* offer WR_OFFER_OBJECT (a file that Go has looked at) or WR_OFFER_OBJECTS_END, or abort */
#define WR_WANT_DIR 1    /* offer WR_OFFER_DIR: the next directory that Go looked at after the last synced one */
#define WR_WANT_FRAME 2  /* offer WR_OFFER_FRAME (the length of the next base frame), WR_OFFER_BASE_DONE, or abort */
#define WR_WANT_END 3    /* offer WR_OFFER_END_FRAME (the length of the base-end frame) */
#define WR_WANT_OLD 4    /* offer WR_OFFER_OLD (the number of segments of the old generation), or abort */

/* The kinds of offer, in the order of Core.Compact_Order.Offer_Kind. */
#define WR_OFFER_OBJECT 0      /* dir (the byte of its directory, not below the last) and rewrite (1: it is written again) */
#define WR_OFFER_OBJECTS_END 1
#define WR_OFFER_DIR 2         /* dir */
#define WR_OFFER_FRAME 3       /* len: 1 up to 2^32 */
#define WR_OFFER_BASE_DONE 4
#define WR_OFFER_END_FRAME 5   /* len: 1 up to 2^32 */
#define WR_OFFER_OLD 6         /* len: the number of segments, up to 2^60 */
#define WR_OFFER_ABORT 7       /* Go's own error: the core closes what it opened and ends with FAIL (a phase that waits is not failed) */

/*
 * An offer: the fields that the kind does not use are zero (the call refuses a number there), and reserved is 0.
 */
typedef struct {
	uint32_t kind;
	uint32_t dir;
	uint32_t rewrite;
	uint32_t reserved;
	uint64_t len;
} wr_offer;

/* Begins a compaction and returns its first instruction. */
int wr_compact_begin(wr_compact *c, const wr_compact_in *in, wr_instr *ins);

/* The outcome of the instruction that is waiting (not a want): the next instruction. */
int wr_compact_next(wr_compact *c, uint32_t outcome, wr_instr *ins);

/* The answer to the instruction WR_I_WANT that is waiting: the next instruction. */
int wr_compact_offer(wr_compact *c, const wr_offer *x, wr_instr *ins);

/*
 * The segment that a compaction has left, as the core's context of it says (wr_compact: the segment is the last one that
 * it made, the writer is switched to it, and its header and name are durable): the writer goes on in it. w has no
 * operation running; in is what Go has of the segment, and the call refuses it if it differs from the context's (gen,
 * index, first_seq, end_off), if version is not the params' current one, or if k is not at its end after the switch (a
 * replacement whose syncs of log/ and of the engine's directory did not both go well, or any compaction that did not
 * reach its switch). It refuses a compaction that the writer is already past: a compaction makes a generation after
 * old_gen, so the writer's own generation must be at most old_gen (the same context taken twice, or an earlier one after a
 * later one, is refused); the replacement of the empty segment must be of the writer's segment (its generation and
 * index), which is still of an older version and has no records (the same replacement again is refused). Stopped stays;
 * the flags of the segment are the context's, not Go's. The call returns WR_BAD_CALL (a NULL pointer, bad params, a
 * context that the core did not write, an operation running, a number out of its range) and changes neither context, or
 * WR_OK.
 */
int wr_write_adopt_compacted(wr_writer *w, const wr_params *p, const wr_compact *k, const wr_adopt_in *in);

#endif
