#ifndef WHITEROOM_CORE_H
#define WHITEROOM_CORE_H

#include <stddef.h>
#include <stdint.h>

/* The C side of the core. ada/src/core-c_api.ads declares the same names, structs and codes. */

#define WR_OK 0
#define WR_BAD_CALL (-1)

typedef struct {
	uint32_t current;
	uint32_t max_body;
} wr_params;

/* The codes of wr_abi. */
#define WR_ABI_PARAMS 1

/* *out is set to the CRC-32C of p[0..n) continued from init (hash/crc32.Update); 0 on a bad call. */
int wr_crc32c(const uint8_t *p, size_t n, uint32_t init, uint32_t *out);

/* *out is the oldest format version the program reads, for the current version in p. */
int wr_oldest(const wr_params *p, uint32_t *out);

/* The size in bytes of the struct the code names, as Ada lays it out; 0 for an unknown code. */
uint64_t wr_abi(uint32_t what);

size_t wr_nop(size_t n);

#endif
