export type LiteralRegexTest = { text: string; start: boolean; end: boolean };

/** Classify only patterns with a single literal code-unit sequence and
 * optional absolute anchors. No RegExp state or engine is needed. */
export function literalRegexTest(pattern: string, flags: string): LiteralRegexTest | undefined {
  if (flags !== "" || pattern.length > 256) return;
  const start = pattern.startsWith("^");
  let end = false;
  let text = "";
  for (let i = start ? 1 : 0; i < pattern.length; i++) {
    const char = pattern[i]!;
    if (char === "$" && i + 1 === pattern.length) {
      end = true;
    } else if (char === "\\") {
      const next = pattern[++i];
      if (next === undefined) return;
      if ("^$\\.*+?()[]{}|/-".includes(next)) {
        text += next;
      } else if (next === "x" || next === "u") {
        const width = next === "x" ? 2 : 4;
        const digits = pattern.slice(i + 1, i + 1 + width);
        if (digits.length !== width || !/^[\da-f]+$/i.test(digits)) return;
        const code = Number.parseInt(digits, 16);
        // Do not claim parity for regex-engine-specific surrogate matching.
        if (code >= 0xd800 && code <= 0xdfff) return;
        text += String.fromCharCode(code);
        i += width;
      } else {
        const controls = new Map([
          ["t", "\t"],
          ["n", "\n"],
          ["r", "\r"],
          ["f", "\f"],
          ["v", "\v"],
        ]);
        const control = controls.get(next);
        if (control === undefined) return;
        text += control;
      }
    } else if ("^$.*+?()[]{}|".includes(char) || (char >= "\ud800" && char <= "\udfff")) {
      return;
    } else {
      text += char;
    }
  }
  return { text, start, end };
}
