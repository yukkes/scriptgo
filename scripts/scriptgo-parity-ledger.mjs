#!/usr/bin/env node
// Pair separately captured official collection and observations; never infer a
// denominator from a directory listing or missing/partial test report.
import { readFileSync } from "node:fs";

const [collectionPath, llvmPath, goPath, ...extra] = process.argv.slice(2);
if (!goPath || extra.length > 0) {
  throw new Error("usage: scriptgo-parity-ledger.mjs collection.json llvm.json go.json");
}
const read = (path) => JSON.parse(readFileSync(path, "utf8"));
const collection = read(collectionPath);
const baseline = read(llvmPath);
const candidate = read(goPath);
const ids = new Map();
const isDigest = (x) => typeof x === "string" && /^[a-f0-9]{64}$/.test(x);
const isCommit = (x) => typeof x === "string" && /^[a-f0-9]{40}$/.test(x);
const isText = (x) => typeof x === "string" && x.length > 0;

if (
  collection.schema !== "scriptgo-parity-collection/v1" ||
  !isCommit(collection.upstream) ||
  !isCommit(collection.candidateTree) ||
  !isDigest(collection.sliceIdentity) ||
  !isText(collection.profile) ||
  !Array.isArray(collection.cases) ||
  collection.cases.length === 0
)
  throw new Error("invalid or empty collection metadata");
for (const row of collection.cases) {
  if (!isText(row.id) || !isDigest(row.inputs) || ids.has(row.id))
    throw new Error(`invalid or ambiguous collected identity: ${row.id}`);
  if (row.outside !== undefined) {
    const { scope, reason, upstreamEvidence, alternative } = row.outside;
    if (
      !["upstream-exclusion", "llvm-invariant"].includes(scope) ||
      ![reason, upstreamEvidence, alternative].every(isText)
    )
      throw new Error(`outside row has no attributable evidence: ${row.id}`);
  }
  ids.set(row.id, row);
}

function observations(run, lane) {
  if (
    run.schema !== "scriptgo-parity-observations/v1" ||
    run.lane !== lane ||
    run.sliceIdentity !== collection.sliceIdentity ||
    run.source !== (lane === "llvm" ? collection.upstream : collection.candidateTree) ||
    !isDigest(run.receipt) ||
    !Array.isArray(run.cases)
  )
    throw new Error(`missing or non-matching ${lane} observation metadata`);
  const result = new Map();
  for (const row of run.cases) {
    if (
      !ids.has(row.id) ||
      result.has(row.id) ||
      row.inputs !== ids.get(row.id).inputs ||
      !["pass", "fail", "skip", "timeout", "unmeasured"].includes(row.status) ||
      (row.status !== "pass" && !isText(row.reason))
    )
      throw new Error(`invalid, duplicate or foreign ${lane} observation: ${row.id}`);
    result.set(row.id, row);
  }
  return result;
}
const llvm = observations(baseline, "llvm");
const go = observations(candidate, "go");
const counts = { pass: 0, fail: 0, unmeasured: 0, outside: 0 };
let upstreamPass = 0;
const rows = collection.cases.map(({ id, inputs, outside }) => {
  const left = llvm.get(id);
  const right = go.get(id);
  let status;
  let reason;
  if (outside !== undefined) {
    if (left?.status === "pass" && outside.scope !== "llvm-invariant")
      throw new Error(`an upstream pass cannot be declared excluded: ${id}`);
    status = "outside";
    reason = outside;
  } else if (left?.status !== "pass") {
    status = "unmeasured";
    reason = "upstream pass not established";
  } else {
    upstreamPass++;
    if (right?.status === "pass") {
      status = "pass";
    } else if (!right || right.status === "unmeasured") {
      status = "unmeasured";
      reason = right?.reason ?? "matching Go observation missing";
    } else {
      status = "fail";
      reason = right.reason;
    }
  }
  counts[status]++;
  return { id, inputs, status, reason, llvm: left ?? null, go: right ?? null };
});
process.stdout.write(
  JSON.stringify(
    {
      schema: "scriptgo-parity-ledger/v1",
      upstream: collection.upstream,
      candidateTree: collection.candidateTree,
      profile: collection.profile,
      sliceIdentity: collection.sliceIdentity,
      collectedRows: rows.length,
      upstreamPass,
      counts,
      receipts: { llvm: baseline.receipt, go: candidate.receipt },
      rows,
    },
    null,
    2,
  ) + "\n",
);
