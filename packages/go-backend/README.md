# Experimental Go backend

`scriptc build input.ts --emit=go -o main.go` uses the existing ScriptC
TypeScript checker and lowering, then emits Go from the typed IR. The
`--backend=go` shorthand selects the same artifact. The default executable
backend is unchanged. This experiment emits source only; it does not select a
Go toolchain or link an executable.

The currently tested subset includes scalar arithmetic (including typed
binary16 rounding, truncation and square root), scalar control flow,
plain typed records with scalar fields, scalar tagged unions, canonical sparse
scalar array indices,
validated dense nested-array cursors over unaliased rows and plain record slots,
non-escaping dense scalar forEach with a proven fresh source,
and typed Math.min/max spread of at most 256 concrete numbers from a
proved fresh/closed dense array (not general sparse or dynamic iterables),
number/string Map and
Set keys, live collection cursors, dense scalar Set seeds from an adjacent
fresh literal or a known fresh literal return, and bounded statement
Array.push without intervening mutation or reentry. Native scalar
Array.reverse keeps the same array, mutating all aliases and mirroring
holes without replacing them with present undefined. Bounded fresh array
spreads may select between dense literals and append directly into one
result without allocating a temporary array for either branch. The
branch and element effects keep JavaScript evaluation order. Scalar
tagged-union truthiness covers numbers (including NaN and -0), booleans,
text, null and undefined. A statically closed local dense seed can
also spread its previously evaluated values under an exact single-use
proof. Unproved live/sparse spread sources are not admitted.
Arrays can hold scalar tagged unions and read them through a state-1
guard. Scalar union retyping preserves the member payload and changes
only its tag. A compiler-generated narrowing helper can be omitted
only when its sole use is proved by the matching pure truthiness
guard. Fresh spread results can prove shallow density for a matching
for-of cursor without assuming anything about deeper elements. A fresh
dense numeric array can grow during that live cursor only when each
scalar append advances a finite integer chain toward a fixed threshold.
The output retains the loop's live length check; aliasing, holes,
non-progressing growth and unproved capacity are refused.
A closed dense scalar map with a pure typed callback preserves the
cached-length visit order and produces an ordinary fresh result array.
Pure filters and chains of pure maps keep that order. Closed nested
literals may be mapped when the callback only reads a row’s length.
Closed scalar sources can also feed guarded forEach loops and fused
length counts, without omitting callback effects. A single map call
may append once per original index to its own unaliased numeric
literal source (at most 500,000 initial entries); it still reads only
the length captured at entry. Bounded immediate map/filter results
remain mutable, including a following proven push. Other callback
effects, aliasing, and unproved undefined elements are outside this
lane. Fresh mapped or filtered numeric and text arrays can join with a
literal separator when the callback's output and total UTF-16 length
are bounded. Number joins use JavaScript Number-to-String, so negative
zero joins as "0"; console inspection still prints "-0". Typed
`Array.from({ length }, mapper)` keeps the original callback effects,
undefined argument and index when the finite length has a proven upper
bound of 256 after flooring and clamping at zero. A fresh numeric or
bounded text result can join with a literal separator. Unknown lengths
and mapper-less dynamic Array.from are outside this lane.
A closed mapped text result can also use the plain console path
when all callback outputs are proven percent-free. The pinned
optional number and Boolean formatters also use the plain path without
changing `-0`, `NaN`, or `undefined` spellings. Sparse reversal
visits stored slots, not the logical length. Arbitrary seed iterables
and potentially overflowing Array.push are not admitted. The
tested subset also includes closures over scalar
cells, caught scalar exceptions, plain Errors with
name, message and identity, UTF-16 text indexing, ranges, forward and
reverse search, whitespace trimming, surrogate checks and repair, and plain
classes with direct methods. Plain optional record parameters represent
undefined with a nil pointer, keeping object identity and field writes.
Narrowing such a value requires a matching guard over an unreassigned
parameter or a directly initialized local constant, neither boxed nor
captured. An immutable module binding is also supported when its sole
assignment is proven in a once-entered initializer before the matching
tag guard. A module const closure is usable when its exact initialization
dominates every read; a potentially early read remains refused rather
than silently changing JavaScript's temporal dead zone.
Reassigned, captured and unguarded references do not gain these proofs. A typed Map with string or number keys can hold plain records
or arrays of primitive scalar values; get and iteration preserve aliases.
A scalar Map value may include undefined. Get yields the same undefined
for stored undefined and absence, while membership and deletion still
use key presence and iteration receives the actual stored value.
Typed Map iteration also accepts a closed two-arm plain-record union
with distinct string-literal tags, no discriminator writes and proven
tag guards for reads. Its payload references are preserved; Get with
an additional undefined arm and unchecked casts remain unsupported.
Optional record scalar fields and scalar-array lengths can be read with
the receiver evaluated once. Typed array references keep sparse slots
and canonical writes. A closed Map of fresh dense numeric literals can
append and join guarded array aliases when every append is finite and
the alias cannot escape. This proof caps the maximum at 256 entries;
unknown growth and unbounded joins remain unsupported. General array growth, optional-element Map arrays
and unguarded narrowing remain outside this lane. Plain classes can store a
typed string- or number-keyed Map with scalar or plain-record values if
the constructor first initializes each such field with a fresh empty
Map. Methods and later replacement preserve alias identity. Borrowed or
late initialization and class inheritance are not included. Immutable
scalar Map bindings may be captured after a proven fresh local
initializer; closure creation before initialization and rebinding remain
outside this lane. A concrete, once-initialized class instance can expose
a percent-free constructor label to plain console logging when no later
write can change it. Real format strings stay outside that proof.
The complete pinned upstream Map reference corpus case is exercised by
the source CLI regression suite. Required plain-record fields can hold
native string or number Sets. Field assignment preserves
aliasing, and Set equality compares object identity independently of
SameValueZero membership. Error stack, options and subclasses are outside
this subset. The Go runtime does not depend on a JavaScript engine.
Typed POSIX and Win32 path.parse produce a fresh five-field record with
UTF-16 spelling, without filesystem access. Typed path.format consumes a
record with all five plain string fields, including parsed records. Dynamic
property cases and general optional object fields are not included.
The unsupported surface includes the upstream dynamic tier, general
`any`/`unknown` object semantics, class inheritance and prototype mutation, general regular expressions,
general async control flow and most Node host APIs. Nonthrowing queueMicrotask
callbacks, typed scalar or void Promise fulfillment (including ignored
values and the observable undefined payload), and straight-line async
awaits share one FIFO after synchronous entry. A standalone await can
discard a typed native promise result (including void) or a supported
non-Promise scalar. The scalar path evaluates the operand before yielding
once, without allocating an unused promise. Synchronous if/else branches
may run between suspensions or complete early with a typed return. A
terminal explicit return await can complete
with the result of a typed native scalar or void promise. An async
function with no suspension returns an already-fulfilled native Promise
after its nonthrowing synchronous body. Suspension in branches, implicit
promise adoption, and potentially rejecting operands are outside this lane.
A standalone await also accepts the exact Promise<void> | undefined
union, where an absent value takes one ordinary microtask hop rather
than materializing a promise. A present native promise parks normally
until fulfillment. A bound await of the exact Promise<T> | undefined
union, for string, number or boolean T, preserves the tagged T | undefined
result. One native scalar suspension can be lowered inside a typed string
concatenation or scalar union wrap, including a single text console argument.
For a suffix-side await, prior text must be a literal; subsequent
operands still execute on resumption. Multiple unsequenced suspensions,
general equality and other union arms remain unsupported.
A closed, immutable async producer can throw a plain Error after one
native void await if its only observer is the immediate terminal try/catch
with a single typed awaited text expression. The Go output schedules the
producer and catch on the same FIFO and passes the original Error payload.
The rejected Promise does not escape; this lane does not implement general
rejection, finally across a suspension, or unhandled-rejection events.
A counted async for loop may have a plain numeric counter, synchronous
condition and update, and one mandatory native void Promise await per
iteration. Before/after steps remain synchronous, and resumption queues
the next iteration without accumulating stack frames. Captured counters,
loop jumps, and branch-dependent suspension are not admitted.
Plain typed records can carry the narrow optional (number) callback
whose result is a native void promise or undefined. Optional invocation
skips arguments when the callback is absent. A separate presence bit
distinguishes omission and deletion from an explicitly undefined member.
Receiver-dependent callbacks, throwing callbacks, and mutable boxed
callback captures remain outside this lane.
Primitive dynamic console inspection is available when caught exceptions
cannot cross into the Go dynamic representation; arbitrary object and
Error inspection are not included. For a direct primitive
`Promise.reject(reason).catch(handler)` with no captured state, a
nonthrowing void handler schedules one recovery reaction; the reason's
evaluation stays synchronous. A bound primitive reason can be inspected
through the matching typed console projection, but arbitrary uses of
the catch binding are not provided. The original rejected Promise cannot escape
in this form, and the returned Promise fulfills with undefined after the
handler. A direct nonempty Promise.all literal of native void promises
can wait for all inputs when the frontend proves the values array is
unread. Explicitly typed Promise<number[]>, Promise<boolean[]> and
Promise<string[]> from nonempty native literal inputs preserve input
order and expose one shared result array to reactions. Both lanes queue
one reaction per input. Inferred tuples, observed arrays of void values,
general iterables, Promise.all rejections and thenable assimilation remain
outside this subset. A nonempty literal Promise.race of one native
scalar payload type or void settles on the first queued fulfillment
reaction. General rejection, thenables and dynamic input lists are not
supported by this lane. A direct nonthrowing executor with only a scalar
or void resolve binding runs synchronously, can resolve later through
an admitted callback, and cannot settle twice. Reject, executor throws,
and promise/thenable adoption do not enter that constructor lane.
Reused or unhandled rejection is not provided. The initial
timer lane accepts global one-shot setTimeout with a discarded handle,
literal 0/1 ms delay, and a known nonthrowing zero-argument callback. It
drains microtasks between callbacks; general timer and I/O ordering,
cancellation and setInterval are not provided. Timing is not a wall-clock
guarantee (see the [pinned Node timer documentation](https://nodejs.org/download/release/v24.22.1/docs/api/timers.html#settimeoutcallback-delay-args)).
A separate process.nextTick queue supports known nonthrowing callbacks
for explicit .mts and .cts entry files, including Node's different initial
ESM/CommonJS queue order and normal tick-first timer checkpoints. The Go
backend does not guess the bootstrap mode of an ordinary .ts entry. See the
[pinned Node process documentation](https://nodejs.org/download/release/v24.22.1/docs/api/process.html#when-to-use-queuemicrotask-vs-processnexttick).
The lexical [node:path subset](https://nodejs.org/download/release/v24.22.1/docs/api/path.html#pathwin32)
covers basename, dirname, extname, isAbsolute, normalize, and typed direct
variadic join for POSIX and Win32. These calls do not consult the working
directory or filesystem. Resolve, relative, and general spread join remain
unsupported.
Typed string existsSync follows links and answers false on path errors.
General Buffer and URL path dispatch is not included.
Typed string readFileSync supports literal UTF-8, ASCII, Latin-1/binary,
UTF-16LE/UCS-2, hex, base64 and base64url encodings in a local bindingless
catch. Hex is lowercase; base64 is padded and base64url is unpadded.
The optional hex and base64 packages only link when selected. ASCII masks
the high bit; UTF-16LE preserves code units, including a BOM or lone
surrogate, and drops a final odd byte. Observable file-error objects,
dynamic encodings, Buffer results, and other file operations remain
unsupported. The backend rejects unsupported IR rather than falling back
to another runtime. This is not a replacement for
the upstream compiler or a general TypeScript compatibility claim. Numeric
exponentiation uses ECMAScript special values and Go’s finite approximation;
arbitrary finite powers need not be bit-identical to Node. Typed optional
scalar nullish fallback evaluates its right side only for null or undefined;
mixed-result unions remain outside that lane. Optional chaining over one
scalar plus null/undefined snapshots its receiver once and skips member
operands for either nullish value. Mixed payloads, dynamic receivers, and
void calls remain outside that lane. Typed Math
abs, floor, ceil, round, sign, fround, clz32 and imul implement ECMAScript
numeric rounding, signed zeros, and wrapping. Nested bitwise expressions over
a small tree of numeric literals or plain reads keep intermediate 32-bit values
without changing signed shifts or effectful operand order. Unimplemented
transcendentals still produce diagnostics. Typed numeric
String.fromCharCode accepts bounded direct packs and proved dense,
non-escaping numeric array spreads. String.fromCodePoint accepts
bounded direct packs of literals and expressions proved to have valid
integer code-point ranges. General spreads and runtime
RangeError behavior remain outside that lane. Typed string repeat
uses a statically bounded count and, for multiple copies, a proved
UTF-16 output length. Zero repeats still evaluate the receiver. Typed string
padStart/padEnd accept statically bounded numeric literal widths and
primitive text fills. They preserve UTF-16 truncation, optional space fill,
and argument order; unknown or oversized widths are explicitly refused.
Typed string parseFloat and Number.parseFloat scan the ECMAScript decimal
prefix and preserve binary64 rounding and signed zero. Typed string
parseInt and Number.parseInt accept a numeric radix or the default; the
exact radixes round once, and the other radixes follow the pinned Node
chunked approximation (which can differ between architectures). General
ToString coercion is not provided by these lanes.
Typed string replace supports the first literal string match and the
ECMAScript replacement tokens when a small UTF-16 result bound is proven.
Regex and callback replacements, replaceAll, and unbounded results
are not admitted. Surrogate matches follow Node's code-unit behavior.
A direct unflagged RegExp literal with a single text sequence, optional
absolute start/end anchors, and supported escapes may call .test on typed
text. It lowers to UTF-16 text operations without linking a regex engine.
Pattern objects stored in variables, flags, captures, and character
classes remain unsupported.
Primitive JSON.stringify covers numbers, booleans, null, and text whose
UTF-16 expansion can be statically bounded. It preserves well-formed JSON
escaping of lone surrogate units without HTML escaping. Unbounded text,
composite objects and replacers remain outside this lane. Primitive
multi-argument console.log joins operands only when the first operand is
not a format string or is proven percent-free. Indexed optional text
from an immutable percent-free literal array may use this plain path,
including out-of-bounds undefined. The original argument snapshots remain
ordered, and arrays that may gain format text are refused. Runtime
substitution is still unsupported. Typed one-argument array indexOf/includes handle
number, boolean, text, and supported reference needles; their equality
distinguishes their treatment of NaN. The official scalar search loops
also cover computed starting positions, lastIndexOf, and numeric arrays
with an undefined needle, including empty slots. Numeric array presence
queries accept computed keys and distinguish holes from present undefined;
value loads still require a present-slot proof. A canonical zero-based,
unit-step loop can also read immutable, previously initialized scalar
literals at that cursor, including a companion literal at least as long
as the loop bound. Mutation, aliasing and unproved bounds still refuse. Fresh scalar array literals
can use Array.join with a literal separator (including the comma default)
when the compiler bounds the result size. This preserves evaluation and
holes or undefined as empty fields without allocating the temporary JS
array. A returned text array may also join if its size and UTF-16 units
are bounded by literal arguments and pure branches. A module-level name
can hold that result only with one dominating initializer and no
observations except length and supported joins. General mutable receivers,
dynamic separators, and reentrant coercions remain outside this lane.

A small regression lane includes the unmodified upstream `101-arithmetic.ts`,
`300-if-else.ts`, `301-while.ts`, `303-break-continue.ts`, `305-truthiness.ts`,
`2937-bitwise-hot-loop.ts`,
`2973-integer-bitwise-arithmetic.ts`, `5321-integer-closed-arithmetic-loops.ts`,
`402-string-functions.ts`, `403-void-and-params.ts`, `404-rc-stress.ts`,
`511-array-indexof-includes.ts`, `1521-string-trim-pad-static.ts`,
`2997-math-integer-float.ts`, `3020-string-last-index-position.ts`, and
`1427-fromcharcode-lastindexof.ts`, `1421-number-parse-strings.ts` and
`1522-parseint-static.ts` programs. They compare Go output with
Node locally and are configured in the develop workflow. This selection
is not the full upstream dual-run corpus.

Build the workspace compiler first, then run the integration test from the
repository root with Go on PATH:

```sh
pnpm install --frozen-lockfile
pnpm --filter @scriptc/compiler build
pnpm vitest run packages/go-backend/test
(cd packages/go-runtime && go test ./...)
```

To link the example locally, put the generated source in a Go module and add
the local runtime with a `replace` directive, as the integration test does.
The test builds the executable with no CGO or dependency downloads and runs
the same TypeScript input with Node.js to compare the observable result.

The upstream experimental Dual-Run API also exercises the Go backend, through
the test-only `dual-run-compiler.mjs` adapter. It builds the requested TypeScript
with the normal Go source lane and links it without dependency downloads.
The plain-program regression compares the two raw streams and exit status in
addition to Dual-Run's normalized result; a build refusal is not a pass.

## Release gates

Passing the develop workflow is a regression signal, not a completion claim.
Keep the upstream revision, IR version, toolchains, and feature coverage
explicit for every comparable result.

| Area                  | Release evidence still required                                                                                                                                                          |
| --------------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Typed language        | An enumerated applicable upstream Dual-Run set; every entry matches Node output, errors and exit status. Refusals are tracked separately from passes.                                    |
| Node compatibility    | A declared API matrix, including rejection, timer/I/O order, and error shapes where supported. Do not infer host parity from language fixtures.                                          |
| Binary size and speed | Compare LLVM+C, Go and Node on the same behavior and target. Report uncompressed binary sizes, CPU and memory independently. Optional backend packages must stay out of unused binaries. |
| Platforms             | Cross-builds verify linking, not execution. Test native runtime behavior on each platform for which parity is claimed.                                                                   |
