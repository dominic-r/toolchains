# tip check fixtures

Each directory is one input to `tip check` in `check_test.go`. They were built once on linux/amd64 with zig 0.15.2
(the version `hermetic_cc_toolchain` 4.3.0 pins) and GCC 16.2.0, then committed. Rebuild them from an empty directory:

```bash
export ZIG_GLOBAL_CACHE_DIR=$PWD/zig-cache ZIG_LOCAL_CACHE_DIR=$PWD/zig-cache
T=path/to/tools/tip/testdata
mkdir -p $T/zig_exe $T/gcc_object $T/glibc_2.42 $T/macos_12.0 $T/zig_archive
printf 'int main(void){return 0;}\n' > main.c
printf '#define _GNU_SOURCE\n#include <pthread.h>\nint main(void){return (int)pthread_gettid_np(pthread_self());}\n' > gettid.c
printf 'int a(void){return 1;}\n' > a.c
printf 'int b(void){return 2;}\n' > b.c
zig cc -target x86_64-linux-gnu.2.41 -Os -s main.c -o $T/zig_exe/main
gcc -Os -c main.c -o $T/gcc_object/main.o
zig cc -target x86_64-linux-gnu.2.42 -Os -s gettid.c -o $T/glibc_2.42/gettid
zig cc -target x86_64-macos.12.0 -Os -c main.c -o $T/macos_12.0/main.o
zig cc -target x86_64-linux-gnu.2.41 -Os -c a.c -o a.o
zig cc -target x86_64-linux-gnu.2.41 -Os -c b.c -o b.o
zig ar rcs $T/zig_archive/libab.a a.o b.o
```

`pthread_gettid_np` is new in glibc 2.42, so `glibc_2.42/gettid` needs `GLIBC_2.42`.
