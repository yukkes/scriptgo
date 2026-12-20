# Go typed JSON replacer lane

This backend accepts pinned ScriptC's runtime JSON.stringify IR for finite typed
records and arrays of supported scalars/plain records/arrays. The initial
property-list lane uses a literal list of string and number names (deduplicated
in list order). The function lane accepts a direct native function with key and
value parameters, no captures or observable this, and a closed scalar/result
contract. It can inspect the input's type, perform typed checks, return a
scalar/undefined or the original value, and throw normally. A replacer that
observes the holder via this or escapes its input as a general dynamic reference
continues to receive a compile-time refusal.

The original input is evaluated once before traversal. The property order and
array length are fixed at each frame's entry, but each value is read when reached.
Callbacks visit the empty-key root first; missing array positions visit as
undefined, are still visited after a shrink, and serialize as null if omitted.
Object members omitted by the callback never appear. An omitted root is
undefined, not text. A callback exception stops subsequent lookups/calls and
goes through the checked exception ABI without exposing a partial string.

Only a known own-key layout with one witnessed order is admitted. Multiple
per-instance orders, unproved key insertion, arbitrary dynamic shapes, inherited
or accessor property behavior, toJSON hooks, general callbacks observing the
holder, symbols and BigInt, and recursive/cyclic shape graphs remain outside
this typed lane. The property-list proof also fences ambiguous prototype keys.
The preexisting separate static JSON.stringify path is unchanged. JSON output
uses the existing UTF-16 quoting, numeric rules and checked size limit. The
runtime has no registration step; exact linked binaries are tested for
dead-code elimination when this implementation is unused.
