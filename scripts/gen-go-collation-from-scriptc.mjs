// Translate ScriptC's pinned generated collation table without consulting
// the running locale or downloading data. Generated Go constants are compact
// and can be removed by the linker when the comparison is unused.
import { readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";

const file = fileURLToPath(
  new URL("../packages/runtime/src/scr_collation_data.h", import.meta.url),
);
const src = readFileSync(file, "utf8").replace(/\/\*[\s\S]*?\*\//g, "");
const uncovered = Symbol("uncovered");

function section(name) {
  const match = src.match(
    new RegExp(
      `static const (?:ScrCollEntry|ScrCollContraction) ${name}\\[(\\d+)\\] = \\{([\\s\\S]*?)\\n\\};`,
    ),
  );
  if (!match) throw new Error(`missing source table ${name}`);
  const tokens = ("{" + match[2] + "}").match(/SCR_COLL_UNCOVERED|0x[\da-fA-F]+|\d+|[{},]|[^\s]/g);
  let i = 0;
  function value() {
    const token = tokens[i++];
    if (token === "SCR_COLL_UNCOVERED") return uncovered;
    if (/^(?:0x[\da-fA-F]+|\d+)$/.test(token ?? "")) return Number(token);
    if (token !== "{") throw new Error(`unexpected table token ${token}`);
    const result = [];
    while (tokens[i] !== "}") {
      result.push(value());
      if (tokens[i] === "}") break;
      if (tokens[i++] !== ",") throw new Error("missing comma");
    }
    i++;
    return result;
  }
  const rows = value();
  if (i !== tokens.length || Number(match[1]) !== rows.length)
    throw new Error("table length drift");
  return rows;
}

const packed = [];
const offsets = [];
function entry(row) {
  if (row === uncovered) return 0;
  const [count, elems] = row;
  if (
    !Number.isInteger(count) ||
    count < 0 ||
    count > 3 ||
    elems.length < count ||
    elems.length > 3 ||
    packed.length + 1 >= 1 << 14
  )
    throw new Error("table entry overflow " + JSON.stringify(row));
  const ref = (packed.length + 1) * 4 + count;
  for (const elem of elems.slice(0, count)) {
    const [p, s, t, c] = elem;
    if (
      elem.length !== 4 ||
      ![p, s, t, c].every(Number.isInteger) ||
      p >= 1024 ||
      s >= 256 ||
      t >= 128 ||
      c >= 128
    )
      throw new Error("weight layout drift");
    packed.push((p + s * 1024 + t * (1 << 18) + c * (1 << 25)) >>> 0);
  }
  return ref;
}
for (const row of section("scr_coll_0000")) offsets.push(entry(row));
if (offsets.length !== 0x370) throw new Error("unsupported source table block");
const extraRange = section("scr_coll_2044");
if (extraRange.length !== 1) throw new Error("unsupported extra range");
const fraction = entry(extraRange[0]);
const contractions = section("scr_coll_contractions").map(([a, b, row]) => [a, b, entry(row)]);
function data(name, values, width) {
  const bytes = Buffer.alloc(values.length * width);
  values.forEach((v, i) => bytes.writeUIntLE(v, i * width, width));
  const rows = [];
  for (let i = 0; i < bytes.length; i += 24) {
    rows.push(
      '"' +
        [...bytes.subarray(i, i + 24)]
          .map((b) => "\\x" + b.toString(16).padStart(2, "0"))
          .join("") +
        '"',
    );
  }
  return "const " + name + " = " + rows.join(" +\n\t") + "\n";
}
process.stdout.write(
  "// Code generated from ScriptC's scr_collation_data.h; DO NOT EDIT.\npackage core\n\n" +
    data("localeOffsets", offsets, 2) +
    "\n" +
    data("localeWeights", packed, 4) +
    "\n" +
    `const localeFraction = ${fraction}\n\n` +
    "var localeContractions = [...]struct{ first, second uint32; ref uint16 }{\n" +
    contractions
      .map(([a, b, ref]) => `\t{0x${a.toString(16)}, 0x${b.toString(16)}, ${ref}},\n`)
      .join("") +
    "}\n",
);
