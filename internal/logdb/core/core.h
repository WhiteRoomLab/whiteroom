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

/*
 * What the walk yields. kind is 1 for the head of a table (id, count: its keys), 2 for an entry (the key and the value,
 * by position in the body and length), 4 for the number of the objects (count), and 3 for an object (hash_off; the
 * placement: 1 in a record, by seg, off and size, 2 in a file, by size).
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
 * The read decisions of recover.go (decide) as a step protocol. Go lists log/ and passes the segments, sorted by
 * (gen, index), both from 1; the checkpoint (NULL if there is none or it is damaged) and the head of the writer that
 * runs beside a reader (lim; NULL for a writer); and, with every call, the bytes that the last event of the kind
 * WR_EV_READ asked for. The core keeps no pointer: wr_decide holds scalars, and a call that is not given the inputs
 * that the context was made for, or bytes that are not those asked for, is a bad call (WR_BAD_CALL): the whole event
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

int wr_decide_begin(wr_decide *d, const wr_params *p, const wr_ckp_header *ck, const wr_head_slot *lim,
	const wr_seg_name *segs, size_t nsegs);
int wr_decide_next(wr_decide *d, const wr_params *p, const wr_ckp_header *ck, const wr_head_slot *lim,
	const wr_seg_name *segs, size_t nsegs, const uint8_t *buf, size_t len, int absent, wr_decide_event *ev);

/* The size in bytes of the struct the code names, as Ada lays it out; 0 for an unknown code. */
uint64_t wr_abi(uint32_t what);

size_t wr_nop(size_t n);

/*
 * The salvage scan (salvage.go: checkpointFit, readSegment with decodeHeader, and scanBytes with findNext), which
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
#define WR_SALVAGE_SCAN 0         /* the header is read: the segment is scanned */
#define WR_SALVAGE_SCAN_RESCUED 1 /* the header was lost and its salt is rescued: the caller adds the span "bad header CRC" */
#define WR_SALVAGE_SCAN_FIRST 2   /* the first segment of a base: it gives the sequence number of the base (first_seq, q_seq) */
#define WR_SALVAGE_TORN_SEGMENT 3 /* a segment that was being begun when the writer crashed: nothing is in it */
#define WR_SALVAGE_GAP_WHOLE 4    /* the whole file cannot be read: why has the reason of its header */
#define WR_SALVAGE_VERSION 5      /* its header is of a version that is not read: the call returns WR_KIND_VERSION */

typedef struct {
	uint64_t salt;
	uint64_t first_seq;
	uint64_t q_seq; /* the sequence number that the scan has after the call (S in the base) */
	uint32_t decision;
	uint32_t reserved;
	wr_failure why;
} wr_salvage_seg;

/* The events of the scan, in the order of the kinds of Core.Salvage.Event_Kind. */
#define WR_SALVAGE_END 0       /* nothing is left in the segment */
#define WR_SALVAGE_RECORD 1    /* a frame that is a record that can be the next one */
#define WR_SALVAGE_GAP 2       /* bytes that cannot be read, up to the next record that can be the next one */
#define WR_SALVAGE_TORN 3      /* the scan ends in what Open cuts: a torn tail (the caller records it unless its cut has begun) */
#define WR_SALVAGE_GAP_TO_END 4 /* bytes that cannot be read, up to the end of the segment: the scan ends */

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

#endif
