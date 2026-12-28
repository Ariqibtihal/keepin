# Test files of the .xz reader

Made with Python 3.11's `lzma` module (liblzma) from random words of a fixed
seed, random bytes and zeros:

| File | What it holds |
| --- | --- |
| `text-crc64.xz` | 19,664 bytes of words, CRC64, a 16 KiB dictionary |
| `mixed-sha256.xz` | words, bytes that do not pack, the words again and zeros; SHA-256, a 4 KiB dictionary, lc 0, lp 2, pb 4 |
| `long.xz` | 5,023,890 bytes, more than the reader holds at once; CRC64, a 64 KiB dictionary |
| `empty-crc32.xz` | nothing, CRC32 |
| `x86-filter.xz` | the x86 filter, which is refused |
