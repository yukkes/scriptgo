# Go backend: checked scalar dynamic conversion and entry completion

The Go backend's checked dynamic scalar lane reuses the shared ScriptC IR
and its exception effect analysis. It validates primitive number, boolean
and string types without JS coercion; supports closed scalar unions with
null and/or undefined; and retains the identity of an already represented
standard Error when checking to Error. The separate upstream checked
catch rules for typed Error, TypeError and RangeError remain in force.
Dynamic typeof reports JavaScript type names, separately from the diagnostic
type names (for example, typeof null is object but a check reports got null).

A checked assertion is an intentional ScriptC language extension: Node
erases TypeScript assertions. Values satisfying the asserted type are
compared with Node normally; mismatch diagnostics, lexical rethrows, and
uncaught entry reports are compared with pinned upstream ScriptC rather than
claimed to be Node exceptions. Go receives an explicit Thrown result,
retains source evaluation order, preserves catch and finally semantics,
and reports the supported ScriptC entry payload with exit 1. A rethrow may
leave its lexical typed catch scope via the completion path, but cannot
manufacture an unrelated payload; an unimplemented operation that may
reach that catch remains an explicitly unsupported effect.

This lane does not enable structural record/array/reference casts, dynamic
dispatch or dynamic-tier functions, foreign/Node handles, or adoption and
view semantics. Origin-specific and inferred-fact failure diagnostics are
also kept outside the ordinary checked-cast lane. An unsupported backend
request does not overwrite an existing output. Stock/nonzero launcher
stack formats remain separate from byte-comparison of successful output;
this is not whole upstream differential parity.
