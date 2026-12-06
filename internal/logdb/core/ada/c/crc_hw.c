/* Hardware CRC-32C for large buffers (docs 3.6). The only C in the core; it is outside the proof.
 * No static data and no startup code: the CPU is asked on every call, which is why the caller uses it for big buffers.
 * With PCLMULQDQ (x86-64) or PMULL (aarch64), three interleaved streams of CRC_BLOCK bytes hide the latency of the
 * crc32 instruction; the streams join by a carry-less multiply by x^(8n-33) mod P, the CRC of the product being the
 * shift by n bytes. Both architectures have the bit order and the constants of the x86-64 crc32 instruction. */
#include <stddef.h>
#include <stdint.h>

#define CRC_BLOCK 512
/* x^(8*2*CRC_BLOCK-33) mod P and x^(8*CRC_BLOCK-33) mod P, P = 0x82f63b78 reflected; source_test.go recomputes them. */
#define CRC_K1 0x170076fa
#define CRC_K2 0xdd7e3b0c

#if defined(__x86_64__)
#include <cpuid.h>
#include <nmmintrin.h>
#include <wmmintrin.h>

__attribute__((target("sse4.2")))
static uint32_t crc32c_sse42(uint32_t crc, const uint8_t *p, size_t n)
{
	uint64_t c = crc;

	for (; n >= 8; p += 8, n -= 8) {
		uint64_t v;

		__builtin_memcpy(&v, p, 8);
		c = _mm_crc32_u64(c, v);
	}
	crc = (uint32_t)c;
	for (; n > 0; p++, n--) {
		crc = _mm_crc32_u8(crc, *p);
	}
	return crc;
}

__attribute__((target("sse4.2,pclmul")))
static uint32_t crc_shift(uint32_t crc, uint32_t k)
{
	__m128i a = _mm_cvtsi32_si128((int)crc);
	__m128i b = _mm_cvtsi32_si128((int)k);

	return (uint32_t)_mm_crc32_u64(0, (uint64_t)_mm_cvtsi128_si64(_mm_clmulepi64_si128(a, b, 0)));
}

__attribute__((target("sse4.2,pclmul")))
static uint32_t crc32c_3way(uint32_t crc, const uint8_t *p, size_t n)
{
	while (n >= 3 * CRC_BLOCK) {
		uint64_t a = crc, b = 0, c = 0;
		const uint8_t *pb = p + CRC_BLOCK, *pc = p + 2 * CRC_BLOCK;

		for (size_t i = 0; i < CRC_BLOCK; i += 8) {
			uint64_t va, vb, vc;

			__builtin_memcpy(&va, p + i, 8);
			__builtin_memcpy(&vb, pb + i, 8);
			__builtin_memcpy(&vc, pc + i, 8);
			a = _mm_crc32_u64(a, va);
			b = _mm_crc32_u64(b, vb);
			c = _mm_crc32_u64(c, vc);
		}
		crc = crc_shift((uint32_t)a, CRC_K1) ^ crc_shift((uint32_t)b, CRC_K2) ^ (uint32_t)c;
		p += 3 * CRC_BLOCK;
		n -= 3 * CRC_BLOCK;
	}
	return crc32c_sse42(crc, p, n);
}

/* 0: no hardware path; 1: one stream; 2: three streams. */
static int crc_with(uint32_t ecx, uint32_t init, const uint8_t *p, size_t n, uint32_t *out)
{
	if (p == NULL || out == NULL) {
		return 0;
	}
	if ((ecx & bit_SSE4_2) == 0) {
		return 0;
	}
	if ((ecx & bit_PCLMUL) != 0) {
		*out = ~crc32c_3way(~init, p, n);
		return 2;
	}
	*out = ~crc32c_sse42(~init, p, n);
	return 1;
}

int wr_crc32c_hw(uint32_t init, const uint8_t *p, size_t n, uint32_t *out)
{
	unsigned int a, b, c, d;

	/* Leaf 1 exists on every x86-64 CPU. */
	__cpuid(1, a, b, c, d);
	return crc_with(c, init, p, n, out) != 0;
}

int wr_crc32c_hw_with(uint32_t ecx, uint32_t init, const uint8_t *p, size_t n, uint32_t *out)
{
	return crc_with(ecx, init, p, n, out);
}
#elif defined(__aarch64__)
#include <arm_acle.h>
#include <arm_neon.h>
#include <asm/hwcap.h>
#include <sys/auxv.h>

__attribute__((target("+crc")))
static uint32_t crc32c_one(uint32_t crc, const uint8_t *p, size_t n)
{
	for (; n >= 8; p += 8, n -= 8) {
		uint64_t v;

		__builtin_memcpy(&v, p, 8);
		crc = __crc32cd(crc, v);
	}
	for (; n > 0; p++, n--) {
		crc = __crc32cb(crc, *p);
	}
	return crc;
}

__attribute__((target("+crc+aes")))
static uint32_t crc_shift(uint32_t crc, uint32_t k)
{
	poly128_t m = vmull_p64((poly64_t)crc, (poly64_t)k);

	return __crc32cd(0, vgetq_lane_u64(vreinterpretq_u64_p128(m), 0));
}

__attribute__((target("+crc+aes")))
static uint32_t crc32c_3way(uint32_t crc, const uint8_t *p, size_t n)
{
	while (n >= 3 * CRC_BLOCK) {
		uint32_t a = crc, b = 0, c = 0;
		const uint8_t *pb = p + CRC_BLOCK, *pc = p + 2 * CRC_BLOCK;

		for (size_t i = 0; i < CRC_BLOCK; i += 8) {
			uint64_t va, vb, vc;

			__builtin_memcpy(&va, p + i, 8);
			__builtin_memcpy(&vb, pb + i, 8);
			__builtin_memcpy(&vc, pc + i, 8);
			a = __crc32cd(a, va);
			b = __crc32cd(b, vb);
			c = __crc32cd(c, vc);
		}
		crc = crc_shift(a, CRC_K1) ^ crc_shift(b, CRC_K2) ^ c;
		p += 3 * CRC_BLOCK;
		n -= 3 * CRC_BLOCK;
	}
	return crc32c_one(crc, p, n);
}

/* word is AT_HWCAP. 0: no hardware path; 1: one stream; 2: three streams. */
static int crc_with(uint32_t word, uint32_t init, const uint8_t *p, size_t n, uint32_t *out)
{
	if (p == NULL || out == NULL) {
		return 0;
	}
	if ((word & HWCAP_CRC32) == 0) {
		return 0;
	}
	if ((word & HWCAP_PMULL) != 0) {
		*out = ~crc32c_3way(~init, p, n);
		return 2;
	}
	*out = ~crc32c_one(~init, p, n);
	return 1;
}

int wr_crc32c_hw(uint32_t init, const uint8_t *p, size_t n, uint32_t *out)
{
	return crc_with((uint32_t)getauxval(AT_HWCAP), init, p, n, out) != 0;
}

int wr_crc32c_hw_with(uint32_t word, uint32_t init, const uint8_t *p, size_t n, uint32_t *out)
{
	return crc_with(word, init, p, n, out);
}
#else
int wr_crc32c_hw(uint32_t init, const uint8_t *p, size_t n, uint32_t *out)
{
	(void)init;
	(void)p;
	(void)n;
	(void)out;
	return 0;
}

int wr_crc32c_hw_with(uint32_t word, uint32_t init, const uint8_t *p, size_t n, uint32_t *out)
{
	(void)word;
	(void)init;
	(void)p;
	(void)n;
	(void)out;
	return 0;
}
#endif
