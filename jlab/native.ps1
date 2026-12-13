$ErrorActionPreference='Stop'
./toolchain/ziglang/zig.exe cc -target arm-linux-gnueabi -mcpu=cortex_a7 -mfloat-abi=soft -fPIC -Oz -ffreestanding -nostdlib -Iinc "-I$env:JAVA_HOME/include" -c mic.c -o mic.o
if ($LASTEXITCODE){throw "compile"}
./toolchain/ziglang/zig.exe ld.lld -shared -soname libjlab.so -o lib/armeabi-v7a/libjlab.so mic.o libc.so -z defs
if ($LASTEXITCODE){throw "link"}



