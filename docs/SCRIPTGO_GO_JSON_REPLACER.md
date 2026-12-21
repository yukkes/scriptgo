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

## Closed typed records parsed from JSON

The Go backend supports direct checked projections from string-valued
`JSON.parse(input)` into finite optional-field records with scalar fields
and supported nested records. A syntactically known input may be projected
at compile time; a runtime string uses the same typed field and source
layout contract. The backend does not coerce a value to the asserted type.
Malformed JSON and type mismatches use the explicit ScriptC exception path.

The native fields are separate from the source object's own-key layout.
Unknown own properties retain their original JSON values; a parsed object
does not reorder declared fields merely because the native struct has a
different field declaration order. A later typed write reads and updates the
native field without losing the source object's key position. An absent
optional field is not the same as an own `undefined` value, even though
plain JSON serialization omits both. Newly inserted string keys append;
array-index keys retain JavaScript enumeration order.

This route does not add revivers, prototype/accessor lookup, recursive or
index-signature typed projection, or general boxed JS JSON values.

## Closed recursive JSON values

A separate checked lane handles recursive JSON data carried by a union of
primitive values, its own dense/sparse arrays, and index-only records of
that same union. It shares the parsed-record own-key layout and retains
numeric-key order and object identity without reference counting. It
accepts checked `JSON.parse` into that index-only record, its own-key
snapshot, and plain JSON stringification (including a literal indent).
Symbols disappear from objects and become null in arrays; a BigInt observed
by the serializer raises the ordinary catchable TypeError.

This lane does not introduce BigInt arithmetic, symbol-keyed properties,
graph replacers or an arbitrary escape into dynamic JS values.
