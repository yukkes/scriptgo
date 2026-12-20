# Default Unicode casing in the Go backend

The typed primitive-string path implements the locale-independent
`String.prototype.toUpperCase()` and `String.prototype.toLowerCase()`.
It does not handle locale-specific methods, boxed receivers, prototype
dispatch, or implicit coercion. It does not change the default LLVM backend.
There is no dependency on the executing Go version's Unicode tables.

- The Go runtime works on its immutable big-endian UTF-16 representation.
  It joins valid surrogate pairs for table lookup, preserves isolated units,
  and copies untouched ranges without converting through host UTF-8.
- The full default mappings can produce two or three code points. Lowercase
  additionally implements Unicode Final_Sigma over original input, skipping
  case-ignorable points before looking for the nearest cased point. Lookaround
  runs are disjoint except for adjacent sigma boundaries so work stays linear.
- The default-case functions reference constant packed tables, never
  `init()`, cgo, or ICU. Upper-only programs do not reference lower or its
  contextual tables. The linker test checks actual stripped data and unstripped
  symbols in case-free, upper-only, and lower-only builds.

## Data source and reproducibility

The input is the vendored QuickJS `libunicode` in upstream ScriptC
`b018082e86cff76289138177031ac017014d9160`. The extractor pins the exact
four source/header SHA-256 values. It reads the public `lre_case_conv`,
`lre_is_cased`, and `lre_is_case_ignorable` operations from those sources;
no source is fetched, and the C extractor is not part of the product build.
The generated Unicode data notice is preserved in
`packages/go-runtime/core/text_case_data.LICENSE`; the extraction-time
QuickJS sources retain their own MIT notices in the vendored directory.

On a POSIX build host with Python 3 and a C compiler:

```sh
python3 scripts/gen-scriptgo-default-case.py --check --node /path/to/node-v24.22.1
```

Omit `--check` to regenerate the two tracked output files. Omit `--node` for
a vendored-source-only reproducibility check. The optional oracle requires
Node 24.22.1 with Unicode 17.0, compares every Unicode scalar and yields 10,494
nontrivial rows: scalar upper/lower mappings and Cased/Case_Ignorable
memberships. The runtime's own test decodes its compressed data and checks
the very same row SHA-256. Final_Sigma, isolated UTF-16 units, expansion,
and operand evaluation order have separate execution tests. This verifies
the default casing lane, not locale-specific behavior or whole upstream
ScriptC parity.
