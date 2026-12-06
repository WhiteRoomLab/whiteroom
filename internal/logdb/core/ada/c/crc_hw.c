/* Hardware CRC-32C for large buffers (docs 3.6). The only C in the core; it is outside the proof.
 * No static data and no startup code: the CPU is asked on every call, which is why the caller uses it for big buffers. */
#include <stddef.h>
#include <stdint.h>

#if defined(__x86_64__)
#include <cpuid.h>
#include <nmmintrin.h>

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

int wr_crc32c_hw(uint32_t init, const uint8_t *p, size_t n, uint32_t *out)
{
	unsigned int a, b, c, d;

	if (p == NULL || out == NULL) {
		return 0;
	}
	/* Leaf 1 exists on every x86-64 CPU. */
	__cpuid(1, a, b, c, d);
	if ((c & bit_SSE4_2) == 0) {
		return 0;
	}
	*out = ~crc32c_sse42(~init, p, n);
	return 1;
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
#endif
