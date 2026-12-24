// Linked into tesseract.wasm: wasi-libc has no system(), which leptonica's gnuplot and PDF helpers call.
#include <errno.h>
extern "C" int system(const char *cmd) { (void)cmd; errno = ENOSYS; return -1; }
