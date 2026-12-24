/* Included into every leptonica source: wasi-libc has no mkstemp, which leptonica's temporary-file helpers call. */
#include <errno.h>
static inline int mkstemp(char *t) { (void)t; errno = ENOSYS; return -1; }
