#include <stddef.h>
#include <stdint.h>

typedef struct {
	uint8_t *ptr;
	size_t len;
} st_vrl_buf;

void *st_vrl_compile(const uint8_t *source, size_t len, st_vrl_buf *diagnostics);

int32_t st_vrl_run(const void *program, const uint8_t *logs, size_t len, st_vrl_buf *outcomes);

void st_vrl_program_free(void *program);

void st_vrl_buf_free(st_vrl_buf buf);
