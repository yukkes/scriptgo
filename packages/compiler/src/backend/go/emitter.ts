import { normalizeTotalScalarRetags } from "./total-scalar-retag.js";
import { boundedArraySinks } from "./bounded-array-sink.js";
import { arrayCardinality } from "./array-cardinality.js";
import { straightArrayFlow } from "./straight-array-flow.js";
import { goArrayFlow } from "./go-array-flow.js";
import { goTagFlow } from "./go-tag-flow.js";
import {
  type IrExpr,
  type IrModule,
  type IrStmt,
  type IrType,
  type SrcLoc,
  shapeKeyOrders,
  typeEquals,
} from "../../ir/ir.js";
import {
  everyExprChild,
  everyStmtChild,
  mapExprChildren,
  mapStmtChildren,
} from "../../ir/traverse.js";
import { completesNormally, computeMayThrow } from "../may-throw.js";
import { numericConsoleProof } from "./numeric-console-proof.js";
import {
  nativeScalarArray,
  optionalArrayTag,
  optionalPlainReferenceTag,
  optionalRecordTag,
} from "./optional-record-proof.js";
import { proveBoundedArrayFrom } from "./bounded-array-from.js";
import { proveBoundedArrayPush } from "./array-bounded-push.js";
import { proveMonotoneArrayGrowth } from "./monotone-array-growth.js";
import { proveDenseForEach } from "./array-foreach-proof.js";
import { proveImmediateArrayStateReads } from "./array-state-reads.js";
import { proveClosedArrayCallbacks } from "./checked-array-callbacks.js";
import { proveMapFunctionAdapters } from "./map-function-adapter.js";
import { proveInlineArrayMapWrites } from "./inline-array-map-writes.js";
import { proveFreshArrayMaps } from "./fresh-array-map.js";
import { proveFreshFilterAppends } from "./fresh-filter-append.js";
import { boundedJSONScalar, boundedTextUnits } from "./bounded-json-scalar.js";
import { proveBoundedNumberSpreads } from "./bounded-math-spread.js";
import { paddingHelpers, provenPad } from "./bounded-string-padding.js";
import { type DenseArrayLengthView, proveClosedScalarMaps } from "./closed-scalar-map.js";
import { closedClassLabels } from "./closed-class-label.js";
import { makeConsoleProof } from "./console-proof.js";
import { proveDenseArrayReads } from "./dense-array-reads.js";
import { proveDenseIndexedScalarReads, requiredDenseRead } from "./dense-indexed-scalar-reads.js";
import {
  immediateCatchCallee,
  immediatelyHandledRejections,
  immediateRejectionReason,
} from "./handled-rejection.js";
import { closedAwaitRejections } from "./direct-rejected-await.js";
import { initializedModuleClosures } from "./module-closure-tdz.js";
import { guardedUnionRetags } from "./guarded-union-retag.js";
import { freshArraySpread } from "./fresh-array-spread.js";
import { linearAsyncSegments } from "./linear-async.js";
import { literalRegexTest } from "./literal-regex.js";
import { boundedFreshJoin, boundedLiveTextJoin } from "./bounded-live-text-join.js";
import { immutableMapCaptures } from "./map-capture-proof.js";
import { proveTaggedRecordUnions, taggedRecordPayload } from "./tagged-record-union.js";
import { proveBoundedMapNumberArrays } from "./bounded-map-number-array.js";
import { boundedScalarJoin } from "./literal-array-join.js";
import { typedParsedPath } from "./posix-parsed-path.js";
import { isValidLiteralCodePoint, proveNonliteralCodePoints } from "./proven-code-points.js";
import { nativeExecutor, resolverCaptureProof } from "./promise-executor.js";
import { isPromiseArrayPayload, isPromiseScalar, pureThenAdapter } from "./promise-then.js";
import { proveDenseSetSeeds } from "./set-array-seed.js";
import { mapDrainProofs } from "./map-drain-proof.js";
import {
  densityPreservingSorts,
  nativeArraySorts,
  sortMayThrowMarker,
} from "./native-array-sort.js";
import { nativeArrayMaps, noOwnUndefinedArrays } from "./native-array-map.js";
import { ordinaryArraySpreads } from "./ordinary-array-spread.js";
import { denseFlatMapFlow } from "./dense-flatmap-flow.js";
import { cachedArrayHofProofs, freshArrayReservations } from "./cached-array-hof.js";
import { checkedDynamicConversion } from "./checked-dynamic.js";
import { jsonGraphPlans } from "./json-graph.js";
import { jsonKeyOrder, typedJSONPlans } from "./typed-json.js";
import {
  literalJSONProjectionPlans,
  type JSONSnapshotLiteral,
  type LiteralJSONProjection,
} from "./json-record-projection.js";
import {
  catchHasBoundRethrow,
  checkedCaughtError,
  proveBoundRethrows,
  standardErrorType,
  staticNodeThrow,
  strictValueOperands,
} from "./value-completion.js";

export class UnsupportedGoIr extends Error {
  constructor(
    feature: string,
    readonly loc: SrcLoc,
  ) {
    super(`Go source emission does not support ${feature}`);
  }
}

function numericRecordCompound(expr: IrExpr): expr is Extract<IrExpr, { kind: "seqExpr" }> {
  if (
    expr.kind !== "seqExpr" ||
    expr.type.kind !== "f64" ||
    expr.generatorDelegate ||
    expr.diverges ||
    expr.stmts.length !== 5 ||
    expr.result.kind !== "varRef"
  )
    return false;
  const [receiver, old, rhs, next, write] = expr.stmts;
  const local = (e: IrExpr, id: string) => e.kind === "varRef" && e.localId === id;
  return (
    receiver?.kind === "varDecl" &&
    receiver.localId.startsWith("%compoundReceiver.") &&
    receiver.init?.type.kind === "record" &&
    old?.kind === "varDecl" &&
    old.localId.startsWith("%compoundOld.") &&
    old.init?.kind === "recordGet" &&
    old.init.type.kind === "f64" &&
    local(old.init.obj, receiver.localId) &&
    rhs?.kind === "varDecl" &&
    rhs.localId.startsWith("%compoundRhs.") &&
    rhs.init?.type.kind === "f64" &&
    next?.kind === "varDecl" &&
    next.localId.startsWith("%compoundResult.") &&
    next.init?.kind === "bin" &&
    next.init.type.kind === "f64" &&
    local(next.init.left, old.localId) &&
    local(next.init.right, rhs.localId) &&
    write?.kind === "recordSet" &&
    write.shapeId === old.init.shapeId &&
    write.field === old.init.field &&
    local(write.obj, receiver.localId) &&
    local(write.value, next.localId) &&
    local(expr.result, next.localId)
  );
}

/** The first Go lane only accepts the static scalar subset of the pinned IR.
 * Validate and render entirely in memory before the driver writes any output. */
export function emitGoModule(mod: IrModule): string {
  mod = normalizeTotalScalarRetags(mod);
  const entryLoc = { file: mod.sourceFile, start: 0, end: 0 };
  const fail = (feature: string, loc: SrcLoc = entryLoc): never => {
    throw new UnsupportedGoIr(feature, loc);
  };
  if (mod.irVersion !== 17) fail(`IR version ${String(mod.irVersion)}`);
  if (mod.nodeIsland !== undefined) fail("Node island modules");
  if (mod.workers || mod.workerThreads) fail("worker modules");
  const jsonGraph = jsonGraphPlans(mod);
  const nativeSorts = nativeArraySorts(mod);
  const flatMap = denseFlatMapFlow(mod);
  const mapDrains = mapDrainProofs(mod);
  const ordinarySpreads = ordinaryArraySpreads(mod, mapDrains.spreads);
  const noOwnUndefined = noOwnUndefinedArrays(
    mod,
    nativeSorts,
    flatMap.deadUndefined,
    [...ordinarySpreads.values()].map((plan) => plan.element),
  );
  const nativeMaps = nativeArrayMaps(mod, noOwnUndefined);
  const freshMaps = proveFreshArrayMaps(mod, noOwnUndefined);
  const inlineMapWrites = proveInlineArrayMapWrites(mod);
  const mapAdapters = proveMapFunctionAdapters(mod, freshMaps.helpers);
  let cachedHofs: ReturnType<typeof cachedArrayHofProofs> | undefined;
  const cachedHof = () => (cachedHofs ??= cachedArrayHofProofs(mod, noOwnUndefined));
  const sortKeepsDensity = densityPreservingSorts(mod, nativeSorts);
  function isEagerDenseArray(e: IrExpr): boolean {
    if (e.kind === "arrayLit") return mapDrains.spreads.has(e);
    if (e.kind !== "call") return false;
    if (jsonGraph.keyCopies.has(e.callee)) return true;
    if (mapDrains.calls.has(e) || flatMap.returns.has(e.callee)) return true;
    if (!sortKeepsDensity(e) || !e.args[0]) return false;
    const source = e.args[0];
    if (source.kind === "arrayLit" && !source.spreads?.length && source.type.kind === "array") {
      const elem = source.type.elem;
      return (
        !source.type.optionalElements &&
        source.elems.every((x) => x.kind !== "unitLit" && typeEquals(x.type, elem))
      );
    }
    return isEagerDenseArray(source);
  }
  function mixedMapDrainSpread(e: IrExpr): boolean {
    return e.kind === "arrayLit" && (mapDrains.spreads.get(e)?.length ?? 0) > 1;
  }
  const dynamicUnions = new Map((mod.unions ?? []).map((u) => [u.id, u]));
  const checkedDynamic = (e: IrExpr) => checkedDynamicConversion(e, dynamicUnions);
  const jsonSites = typedJSONPlans(mod);
  const recordJSON = literalJSONProjectionPlans(mod);
  function noExceptionExpression(e: IrExpr): boolean {
    return (
      checkedJoin(e) === undefined &&
      !checkedPush(e) &&
      !mixedMapDrainSpread(e) &&
      !ordinarySpreads.has(e) &&
      !checkedSlice(e) &&
      !checkedJSONQuote(e) &&
      !jsonSites.has(e) &&
      !recordJSON.boxed.has(e) &&
      !recordJSON.runtime.has(e) &&
      !jsonGraph.sites.has(e) &&
      // Only the newly supported checked dynamic cast activates this lane;
      // an unrelated synthesized exception does not create new support for
      // otherwise unproved code paths.
      checkedDynamic(e) === undefined &&
      everyExprChild(e, noExceptionExpression, noExceptionStatement)
    );
  }
  function noExceptionStatement(s: IrStmt): boolean {
    return (
      s.kind !== "throw" &&
      s.kind !== "tryCatch" &&
      !(s.kind === "arraySetLength" && checkedResize(s)) &&
      everyStmtChild(s, noExceptionExpression, noExceptionStatement)
    );
  }
  // In the supported Go IR, caughtToDyn is the bridge that can expose
  // a caught Error to dyn. Other lowered dyn values are scalar/unit.
  // Do not use the small scalar inspector if such a crossing is possible.
  function plainDynamicExpression(e: IrExpr): boolean {
    return (
      e.kind !== "caughtToDyn" &&
      !(
        e.kind === "dynFrom" &&
        e.value.type.kind === "object" &&
        standardErrorType(e.value.type.className)
      ) &&
      everyExprChild(e, plainDynamicExpression, plainDynamicStatement)
    );
  }
  function plainDynamicStatement(s: IrStmt): boolean {
    return everyStmtChild(s, plainDynamicExpression, plainDynamicStatement);
  }
  let plainDynamic: boolean | undefined;
  const scalarInspectionAllowed = () =>
    (plainDynamic ??= mod.functions.every((f) => f.body.every(plainDynamicStatement)));
  function primitiveInspectorValue(e: IrExpr): IrExpr | undefined {
    if (
      e.kind === "libCall" &&
      e.fn === "insp.dynS" &&
      e.type.kind === "string" &&
      e.args.length === 2 &&
      e.args[0]?.type.kind === "dyn" &&
      e.args[1]?.kind === "numLit" &&
      scalarInspectionAllowed()
    )
      return e.args[0];
    return undefined;
  }
  let numberSpreads: ReturnType<typeof proveBoundedNumberSpreads> | undefined;
  function denseCharacterCodeSource(e: IrExpr): IrExpr | undefined {
    if (
      e.kind === "libCall" &&
      e.fn === "string.fromCharCode" &&
      (numberSpreads ??= proveBoundedNumberSpreads(mod)).has(e)
    )
      return e.args[0];
  }
  let safeCodePoints: ReturnType<typeof proveNonliteralCodePoints> | undefined;
  function provenCharacterCodes(e: IrExpr):
    | {
        values: IrExpr[];
        constant: string | undefined;
        helper: "FromCharCodes" | "FromValidCodePoints";
      }
    | undefined {
    if (
      e.kind !== "libCall" ||
      (e.fn !== "string.fromCharCode" && e.fn !== "string.fromCodePoint") ||
      e.type.kind !== "string" ||
      e.args.length !== 1
    )
      return;
    const pack = e.args[0];
    if (
      pack?.kind !== "arrayLit" ||
      pack.type.kind !== "array" ||
      pack.type.elem.kind !== "f64" ||
      pack.spreads?.length ||
      pack.elems.length > 256 ||
      pack.elems.some((value) => value.type.kind !== "f64")
    )
      return;
    const values = pack.elems;
    const literal = values.every((val) => val.kind === "numLit");
    if (e.fn === "string.fromCodePoint") {
      const helper = "FromValidCodePoints";
      if (literal) {
        if (!values.every((val) => isValidLiteralCodePoint(val.value))) return;
        return {
          values,
          constant: String.fromCodePoint(...values.map((val) => val.value)),
          helper,
        };
      }
      if (
        !values.every((val) =>
          val.kind === "numLit"
            ? isValidLiteralCodePoint(val.value)
            : (safeCodePoints ??= proveNonliteralCodePoints(mod)).has(val),
        )
      )
        return;
      return { values, constant: undefined, helper };
    }
    return {
      values,
      constant: literal ? String.fromCharCode(...values.map((val) => val.value)) : undefined,
      helper: "FromCharCodes",
    };
  }
  function boundedTextRepeat(e: IrExpr): { count: number; receiver: IrExpr } | undefined {
    if (
      e.kind !== "strIntrinsic" ||
      e.method !== "repeat" ||
      e.type.kind !== "string" ||
      e.receiver.type.kind !== "string" ||
      e.args.length !== 1 ||
      e.args[0]?.kind !== "numLit"
    )
      return;
    const count = Number.isNaN(e.args[0].value) ? 0 : Math.trunc(e.args[0].value);
    const limit = 16 * 1024 * 1024;
    if (!Number.isFinite(count) || count < 0 || count > limit) return;
    const receiver = e.receiver;
    if (count <= 1) return { count, receiver };
    const units = boundedTextUnits(receiver);
    if (units !== undefined && units <= Math.floor(limit / count))
      return { count: units === 0 ? 0 : count, receiver };
  }
  let denseIndexed: ReturnType<typeof proveDenseIndexedScalarReads> | undefined;
  let definiteSlots: ReturnType<typeof arrayCardinality> | undefined;
  const slots = () => {
    const hof = (closedMaps ??= proveClosedScalarMaps(
      mod,
      straightSlots.hofSources,
      sortArrayLengthView,
    ));
    return (definiteSlots ??= arrayCardinality(
      mod,
      hof.exactResults,
      new Set(hof.resultLimits.keys()),
      isEagerDenseArray,
    ));
  };
  let appendSinks: ReturnType<typeof boundedArraySinks> | undefined;
  const sinks = () => (appendSinks ??= boundedArraySinks(mod, slots().denseCalls));
  function scalarIndexedRead(e: IrExpr) {
    if (e.kind === "ternary" || e.kind === "seqExpr") {
      const proof = slots().proven.get(e);
      if (proof !== undefined) return proof;
    }
    if (
      (e.kind !== "toString" || e.operand.kind !== "call") &&
      (e.kind !== "seqExpr" ||
        e.stmts.length !== 1 ||
        e.stmts[0]?.kind !== "varDecl" ||
        !e.stmts[0].localId.startsWith("%propertyRecv."))
    )
      return;
    return requiredDenseRead(e, (denseIndexed ??= proveDenseIndexedScalarReads(mod)));
  }
  const typedPadding = paddingHelpers(mod);
  const rejectionHandlers = immediatelyHandledRejections(mod);
  const primitiveRejectionInspections = new Set(
    [...rejectionHandlers.values()].flatMap(({ reasonInspections }) => [...reasonInspections]),
  );
  const fulfillmentAdapters = new Map(mod.functions.map((f) => [f.name, pureThenAdapter(f)]));
  const directAwaitRejections = closedAwaitRejections(mod);
  const linearAsync = new Map(
    mod.functions.map((f) => [f.name, linearAsyncSegments(f, directAwaitRejections.get(f.name))]),
  );
  const fusedAwaitRejections = new Set(
    [...linearAsync.values()].flatMap(
      (parts) => parts?.flatMap((p) => (p.rejection ? [p.rejection.producer] : [])) ?? [],
    ),
  );
  const boundedLiveJoins = boundedLiveTextJoin(mod);
  function sortArrayLengthView(e: IrExpr): DenseArrayLengthView | undefined {
    if (e.kind === "call" && sortKeepsDensity(e) && e.args[0]) {
      const plan = nativeSorts.get(e.callee)!;
      return { source: e.args[0], fresh: plan.copy, resultLength: (size) => size };
    }
    if (
      e.kind !== "arrIntrinsic" ||
      !checkedSlice(e) ||
      e.args.some((arg) => arg.kind !== "numLit")
    )
      return;
    const start = e.args[0]?.kind === "numLit" ? e.args[0].value : 0;
    const end = e.args[1]?.kind === "numLit" ? e.args[1].value : Infinity;
    const clamp = (n: number, raw: number) => {
      const value = Number.isNaN(raw) ? 0 : Math.trunc(raw);
      return value < 0 ? Math.max(0, n + value) : Math.min(n, value);
    };
    return {
      source: e.receiver,
      fresh: true,
      resultLength: (size) => Math.max(0, clamp(size, end) - clamp(size, start)),
    };
  }
  let closedMaps: ReturnType<typeof proveClosedScalarMaps> | undefined;
  let fromBounds: ReturnType<typeof proveBoundedArrayFrom> | undefined;
  let stagedArrayFacts: ReturnType<typeof goArrayFlow> | undefined;
  const retainedArrayJoin = (e: IrExpr) =>
    (stagedArrayFacts ??= goArrayFlow(mod, (source) => {
      if (source.type.kind !== "array" || source.type.optionalElements) return;
      const kind = source.type.elem.kind;
      if (kind !== "f64" && kind !== "string") return;
      const hof = (closedMaps ??= proveClosedScalarMaps(
        mod,
        straightSlots.hofSources,
        sortArrayLengthView,
      ));
      const builtin = (fromBounds ??= proveBoundedArrayFrom(mod));
      const count = hof.resultLimits.get(source) ?? builtin.counts.get(source);
      const units =
        kind === "f64" ? 400 : (hof.resultTextLimits.get(source) ?? builtin.text.get(source));
      if (count !== undefined && units !== undefined)
        return { kind, count, units, percentFree: kind === "f64" };
    })).get(e);
  function freshJoin(e: IrExpr) {
    if (e.kind !== "arrIntrinsic" || e.method !== "join" || e.receiver.kind !== "call") return;
    const bounds = (closedMaps ??= proveClosedScalarMaps(
      mod,
      straightSlots.hofSources,
      sortArrayLengthView,
    ));
    const builtin = (fromBounds ??= proveBoundedArrayFrom(mod));
    return (
      boundedFreshJoin(e, bounds.resultLimits, bounds.resultTextLimits) ??
      boundedFreshJoin(e, builtin.counts, builtin.text)
    );
  }
  const guardedRetags = guardedUnionRetags(mod);
  const taggedRecords = proveTaggedRecordUnions(mod);
  const guardedReferences = goTagFlow(mod, taggedRecords.unions);
  const mapArrays = proveBoundedMapNumberArrays(mod, guardedReferences);
  const capturedMaps = immutableMapCaptures(mod);
  const provedModuleFunctions = initializedModuleClosures(mod);
  const straightSlots = straightArrayFlow(mod);
  for (const e of flatMap.reads) straightSlots.directReads.add(e);
  for (const [e, selected] of flatMap.projected) straightSlots.projected.set(e, selected);
  for (const [e, selected] of freshMaps.projected) straightSlots.projected.set(e, selected);
  for (const [s, selected] of flatMap.branches) straightSlots.branches.set(s, selected);
  type ArrayIntrinsic = Extract<IrExpr, { kind: "arrIntrinsic" }>;
  type ArrayResize = Extract<IrStmt, { kind: "arraySetLength" }>;
  let monotoneGrowth: ReturnType<typeof proveMonotoneArrayGrowth> | undefined;
  let boundedPushes: ReturnType<typeof proveBoundedArrayPush> | undefined;
  let setSeeds: ReturnType<typeof proveDenseSetSeeds> | undefined;
  const checkedJoins = new Map<IrExpr, string | null>();
  const checkedPushes = new Map<IrExpr, boolean>();
  const checkedResizes = new Map<IrStmt, boolean>();

  function fastJoin(e: IrExpr) {
    return (
      boundedLiveJoins.get(e) ??
      mapArrays.joins.get(e) ??
      (e.kind === "arrIntrinsic" && e.method === "join"
        ? (retainedArrayJoin(e) ?? (sinks().joins.has(e) ? e : undefined))
        : undefined) ??
      freshJoin(e)
    );
  }
  function checkedJoinShape(e: IrExpr): string | undefined {
    if (
      e.kind !== "arrIntrinsic" ||
      e.method !== "join" ||
      e.receiver.type.kind !== "array" ||
      e.type.kind !== "string" ||
      mod.prototypeOverrideArrayKinds?.length ||
      e.args.length > 1 ||
      (e.args.length === 1 && e.args[0]?.type.kind !== "string")
    )
      return;
    switch (e.receiver.type.elem.kind) {
      case "f64":
        return "JoinNumberArrayChecked";
      case "bool":
        return "JoinBooleanArrayChecked";
      case "string":
        return "JoinTextArrayChecked";
    }
  }
  function checkedJoin(e: IrExpr): string | undefined {
    const helper = checkedJoinShape(e);
    if (helper === undefined) return;
    if (!checkedJoins.has(e)) {
      checkedJoins.set(
        e,
        fastJoin(e) !== undefined || boundedScalarJoin(e) !== undefined ? null : helper,
      );
    }
    return checkedJoins.get(e) ?? undefined;
  }
  function boundedPush(e: ArrayIntrinsic): boolean {
    return (
      (boundedPushes ??= proveBoundedArrayPush(
        mod,
        (setSeeds ??= proveDenseSetSeeds(mod)),
        (candidate) =>
          (closedMaps ??= proveClosedScalarMaps(
            mod,
            straightSlots.hofSources,
            sortArrayLengthView,
          )).resultLimits.get(candidate),
      )).has(e) ||
      (monotoneGrowth ??= proveMonotoneArrayGrowth(mod)).pushes.has(e) ||
      (closedMaps ??= proveClosedScalarMaps(
        mod,
        straightSlots.hofSources,
        sortArrayLengthView,
      )).growthPushes.has(e) ||
      sinks().pushes.has(e) ||
      slots().boundedAppends.has(e) ||
      straightSlots.pushes.has(e) ||
      (fromBounds ??= proveBoundedArrayFrom(mod)).pushes.has(e) ||
      mapArrays.pushes.has(e)
    );
  }
  function checkedJSONQuote(e: IrExpr): boolean {
    return (
      e.kind === "jsonStringify" &&
      !e.circular &&
      e.indent === undefined &&
      e.type.kind === "string" &&
      e.value.type.kind === "string" &&
      !boundedJSONScalar(e)
    );
  }
  let reservations: ReadonlySet<IrStmt> | undefined;
  function capacityOnly(s: ArrayResize): boolean {
    return s.reserve === true && (reservations ??= freshArrayReservations(mod)).has(s);
  }
  function checkedSlice(e: IrExpr): boolean {
    return (
      e.kind === "arrIntrinsic" &&
      e.method === "slice" &&
      e.type.kind === "array" &&
      e.receiver.type.kind === "array" &&
      typeEquals(e.type, e.receiver.type) &&
      !mod.prototypeOverrideArrayKinds?.length &&
      e.args.length <= 2 &&
      e.args.every((arg) => arg.type.kind === "f64")
    );
  }
  function checkedPush(e: IrExpr): boolean {
    if (
      e.kind !== "arrIntrinsic" ||
      e.method !== "push" ||
      e.type.kind !== "f64" ||
      e.receiver.type.kind !== "array" ||
      mod.prototypeOverrideArrayKinds?.length
    )
      return false;
    const element = e.receiver.type.elem;
    if (
      !["f64", "bool", "string", "record", "array"].includes(element.kind) ||
      !e.args.every((arg) => typeEquals(arg.type, element))
    )
      return false;
    if (!checkedPushes.has(e)) checkedPushes.set(e, !boundedPush(e));
    return checkedPushes.get(e)!;
  }
  function isBuilder(arr: IrExpr): arr is Extract<IrExpr, { kind: "varRef" }> {
    return arr.kind === "varRef" && arr.localId.startsWith("%arrayLit.");
  }
  function builderLength(arr: IrExpr, len: IrExpr): boolean {
    return (
      isBuilder(arr) &&
      len.kind === "arrIntrinsic" &&
      len.method === "length" &&
      len.args.length === 0 &&
      len.receiver.kind === "varRef" &&
      len.receiver.localId === arr.localId
    );
  }

  function validatedResize(s: ArrayResize): boolean {
    const len = s.length;
    const constant =
      len.kind === "numLit" &&
      Number.isInteger(len.value) &&
      len.value >= 0 &&
      len.value <= 4294967295;
    const hole =
      len.kind === "bin" &&
      len.op === "+" &&
      builderLength(s.arr, len.left) &&
      len.right.kind === "numLit" &&
      len.right.value === 1;
    return (
      !s.pop &&
      !s.reserve &&
      (constant ||
        hole ||
        straightSlots.resizes.has(s) ||
        freshMaps.finishes.has(s) ||
        inlineMapWrites.finishes.has(s))
    );
  }
  function checkedResizeShape(s: ArrayResize): boolean {
    return (
      !s.pop &&
      !s.reserve &&
      s.arr.type.kind === "array" &&
      s.length.type.kind === "f64" &&
      !mod.prototypeOverrideArrayKinds?.length
    );
  }
  function checkedResize(s: ArrayResize): boolean {
    if (!checkedResizeShape(s) || validatedResize(s)) return false;
    if (!checkedResizes.has(s)) {
      const skip = (closedMaps ??= proveClosedScalarMaps(
        mod,
        straightSlots.hofSources,
        sortArrayLengthView,
      )).skipResizes.has(s);
      checkedResizes.set(s, !skip);
    }
    return checkedResizes.get(s)!;
  }

  const filterAppends = proveFreshFilterAppends(mod, noOwnUndefined);
  for (const read of filterAppends.reads) straightSlots.directReads.add(read);
  for (const read of freshMaps.reads) straightSlots.directReads.add(read);
  const checkedMapHelpers = new Set([...freshMaps.helpers].filter((name) => !nativeMaps.has(name)));
  const closedArrayCallbacks = proveClosedArrayCallbacks(
    mod,
    filterAppends.helpers,
    checkedMapHelpers,
  );
  const closedArrayCallbackTargets = new Map<IrExpr, readonly string[]>();
  for (const plan of closedArrayCallbacks.values()) {
    const exact = plan.slots.map((_, i) => [
      ...new Set([...plan.callers.values()].map((callbacks) => callbacks[i]!.fnName)),
    ]);
    for (const [use, slot] of plan.uses)
      closedArrayCallbackTargets.set(use, exact[plan.slots.indexOf(slot)]!);
  }
  const explicit =
    closedArrayCallbackTargets.size !== 0 ||
    mapAdapters.sites.size !== 0 ||
    nativeSorts.size !== 0 ||
    nativeMaps.size !== 0 ||
    mod.functions.some((f) => !f.body.every(noExceptionStatement));
  function effectExpr(e: IrExpr): IrExpr {
    if (jsonGraph.constructs.has(e) && e.kind === "libCall")
      return effectOnly(e.args, e.loc);
    const graphSite = jsonGraph.sites.get(e);
    if (graphSite !== undefined)
      return withCheckedEffect([graphSite.input], e, 1, "checked recursive JSON operation");
    if (recordJSON.parsed.has(e)) return effectOnly([], e.loc);
    const runtimeJSONProjection = recordJSON.runtime.get(e);
    if (runtimeJSONProjection !== undefined)
      return withCheckedEffect([runtimeJSONProjection.input], e, 1, "checked JSON projection");
    if (e.kind === "jsonStringify" && recordJSON.boxed.has(e))
      return withCheckedEffect([e.value], e, 2, "Invalid string length");
    const json = jsonSites.get(e);
    if (json !== undefined) {
      const projection = withCheckedEffect([json.input], e, 2, "Invalid string length");
      if (json.callback !== undefined) {
        projection.stmts.push({
          kind: "exprStmt",
          expr: {
            kind: "call",
            callee: json.callback.name,
            args: [],
            type: { kind: "dyn" },
            loc: e.loc,
          },
          loc: e.loc,
        });
      }
      return projection;
    }
    const retag =
      guardedRetags.proven.get(e) ??
      guardedReferences.selected.get(e) ??
      straightSlots.projected.get(e);
    if (retag !== undefined) return effectExpr(retag);
    const adapter = mapAdapters.sites.get(e);
    if (adapter !== undefined) {
      const projection = withCheckedEffect(
        [adapter.array, adapter.callback],
        e,
        1,
        adapter.adapter.missing,
      );
      for (const target of adapter.targets) {
        projection.stmts.push({
          kind: "exprStmt",
          expr: { kind: "call", callee: target, args: [], type: { kind: "f64" }, loc: e.loc },
          loc: e.loc,
        });
      }
      return projection;
    }

    if (e.kind === "callValue") {
      const targets = closedArrayCallbackTargets.get(e);
      if (targets !== undefined) {
        // Effect-only direct edges; the renderer retains the original
        // callback identity, argument order and checked invocation.
        return {
          kind: "seqExpr",
          stmts: [
            ...e.args.map((arg): IrStmt => ({
              kind: "exprStmt",
              expr: effectExpr(arg),
              loc: arg.loc,
            })),
            ...targets.map((callee): IrStmt => ({
              kind: "exprStmt",
              expr: { kind: "call", callee, args: [], type: { kind: "f64" }, loc: e.loc },
              loc: e.loc,
            })),
          ],
          type: { kind: "f64" },
          result: { kind: "numLit", value: 0, type: { kind: "f64" }, loc: e.loc },
          loc: e.loc,
        };
      }
    }
    if (
      e.kind === "call" &&
      (nativeSorts.has(e.callee) || nativeMaps.has(e.callee)) &&
      e.args[1]?.kind === "closure"
    ) {
      const target = e.args[1].fnName;
      return {
        kind: "seqExpr",
        stmts: [
          {
            kind: "exprStmt",
            expr: { kind: "call", callee: target, args: [], type: { kind: "f64" }, loc: e.loc },
            loc: e.loc,
          },
        ],
        result: { ...e, args: e.args.map(effectExpr) },
        type: e.type,
        loc: e.loc,
      };
    }
    if (e.kind === "jsonStringify" && checkedJSONQuote(e))
      return withCheckedEffect([e.value], e, 2, "Invalid string length");
    if (e.kind === "arrIntrinsic" && checkedSlice(e)) {
      const loc = e.loc;
      return {
        kind: "seqExpr",
        stmts: [e.receiver, ...e.args].map((item) => ({
          kind: "exprStmt",
          expr: effectExpr(item),
          loc: item.loc,
        })),
        result: {
          kind: "libCall",
          fn: "error.nodeThrow",
          args: [
            { kind: "numLit", value: 1, type: { kind: "f64" }, loc },
            { kind: "strLit", value: "", type: { kind: "string" }, loc },
            {
              kind: "strLit",
              value: "Cannot read properties of undefined (reading 'slice')",
              type: { kind: "string" },
              loc,
            },
          ],
          type: e.type,
          loc,
        },
        type: e.type,
        loc,
      };
    }
    if (e.kind === "arrayLit" && ordinarySpreads.has(e))
      return withCheckedEffect(e.elems, e, 2, "Invalid array length");
    if (e.kind === "arrayLit" && mixedMapDrainSpread(e)) {
      // Augment the Go effect graph; this synthetic RangeError is never
      // emitted directly. Runtime only returns it if the fresh builder's
      // combined length exceeds the uint32 Array length.
      const loc = e.loc;
      return {
        kind: "seqExpr",
        stmts: e.elems.map((item) => ({
          kind: "exprStmt",
          expr: effectExpr(item),
          loc: item.loc,
        })),
        result: {
          kind: "libCall",
          fn: "error.nodeThrow",
          args: [
            { kind: "numLit", value: 2, type: { kind: "f64" }, loc },
            { kind: "strLit", value: "", type: { kind: "string" }, loc },
            { kind: "strLit", value: "Invalid array length", type: { kind: "string" }, loc },
          ],
          type: e.type,
          loc,
        },
        type: e.type,
        loc,
      };
    }
    if (primitiveRejectionInspections.has(e)) {
      // The exact, primitive-only reason inspection cannot call JavaScript.
      return { kind: "strLit", value: "", type: e.type, loc: e.loc };
    }
    const index = scalarIndexedRead(e);
    if (index !== undefined) {
      if (e.kind === "toString") return { ...e, operand: index };
      return index;
    }
    if (e.kind === "toString" && e.operand.type.kind === "union") {
      const uid = e.operand.type.unionId;
      const arms = mod.unions?.find((union) => union.id === uid);
      if (
        arms &&
        !arms.discriminant &&
        arms.arms.every((arm) =>
          ["f64", "bool", "string", "undefinedT", "nullT"].includes(arm.kind),
        )
      )
        return {
          kind: "seqExpr",
          stmts: [{ kind: "exprStmt", expr: effectExpr(e.operand), loc: e.loc }],
          result: { kind: "strLit", value: "", type: e.type, loc: e.loc },
          type: e.type,
          loc: e.loc,
        };
    }
    const pad = provenPad(e, typedPadding);
    if (pad !== undefined) {
      // The narrow constant width cannot create a JS RangeError; keep
      // the receiver's and explicitly evaluated fill's own effects.
      return {
        kind: "seqExpr",
        stmts: [pad.receiver, pad.fill].map((expr) => ({
          kind: "exprStmt" as const,
          expr: effectExpr(expr),
          loc: expr.loc,
        })),
        result: { kind: "strLit", value: "", type: e.type, loc: e.loc },
        type: e.type,
        loc: e.loc,
      };
    }
    const repeat = boundedTextRepeat(e);
    if (repeat !== undefined) {
      // RangeError is excluded by the statically bounded count and length,
      // but the receiver's own evaluation can still have effects.
      return {
        kind: "seqExpr",
        stmts: [{ kind: "exprStmt", expr: effectExpr(repeat.receiver), loc: repeat.receiver.loc }],
        result: { kind: "strLit", value: "", type: e.type, loc: e.loc },
        type: e.type,
        loc: e.loc,
      };
    }
    const characterCodes = provenCharacterCodes(e);
    const denseCodes = characterCodes === undefined ? denseCharacterCodeSource(e) : undefined;
    if (characterCodes !== undefined || denseCodes !== undefined) {
      // Bounded numeric packs and proven valid code points have
      // no conversion hooks or length overflow; retain operand effects.
      return {
        kind: "seqExpr",
        stmts: (characterCodes?.values ?? [denseCodes!]).map((value) => ({
          kind: "exprStmt" as const,
          expr: effectExpr(value),
          loc: value.loc,
        })),
        result: { kind: "strLit", value: "", type: e.type, loc: e.loc },
        type: e.type,
        loc: e.loc,
      };
    }
    const liveJoin = fastJoin(e);
    if (liveJoin !== undefined)
      return {
        kind: "seqExpr",
        stmts: [
          { kind: "exprStmt", expr: effectExpr(liveJoin.receiver), loc: liveJoin.receiver.loc },
        ],
        result: { kind: "strLit", value: "", type: e.type, loc: e.loc },
        type: e.type,
        loc: e.loc,
      };
    const join = boundedScalarJoin(e);
    if (join !== undefined) {
      // The bounded fresh array has no escaping reference or conversion
      // hooks. Keep each initializer's own effects, not the generic join
      // or compiler-generated hole resize's potential range failure.
      return {
        kind: "seqExpr",
        stmts: join.parts.flatMap((p) =>
          p === null ? [] : [{ kind: "exprStmt" as const, expr: effectExpr(p), loc: p.loc }],
        ),
        result: { kind: "strLit", value: "", type: e.type, loc: e.loc },
        type: e.type,
        loc: e.loc,
      };
    }
    if (e.kind === "arrIntrinsic" && checkedPush(e)) {
      // Typed Go push preserves ordinary numeric writes at overflow and
      // raises RangeError. The shared LLVM IR models push as a static trap,
      // so seed this additional effect only in the Go projection.
      return {
        ...e,
        method: "join",
        receiver: effectExpr(e.receiver),
        args: e.args.map(effectExpr),
      };
    }
    const catcher = immediateCatchCallee(e);
    if (
      catcher !== undefined &&
      rejectionHandlers.has(catcher) &&
      (e.kind === "call" || e.kind === "callValue")
    ) {
      const reason = immediateRejectionReason(e.args[0]);
      if (reason !== undefined) {
        // The proven async adapter only enqueues the reaction when called;
        // its reason still executes eagerly with its real effects.
        return {
          kind: "call",
          callee: catcher,
          args: [effectExpr(reason)],
          type: e.type,
          loc: e.loc,
        };
      }
    }
    const inspected = primitiveInspectorValue(e);
    if (inspected !== undefined) {
      // The generic runtime inspector can reenter JS. The Go primitive
      // projection cannot; retain the operand's own effects in the graph.
      return {
        kind: "seqExpr",
        stmts: [{ kind: "exprStmt", expr: effectExpr(inspected), loc: inspected.loc }],
        result: { kind: "strLit", value: "", type: e.type, loc: e.loc },
        type: e.type,
        loc: e.loc,
      };
    }
    return mapExprChildren(e, effectExpr, effectStmt);
  }
  function withCheckedEffect(
    values: readonly IrExpr[],
    original: IrExpr,
    kind: 1 | 2,
    message: string,
  ): Extract<IrExpr, { kind: "seqExpr" }> {
    const loc = original.loc;
    return {
      kind: "seqExpr",
      stmts: values.map((expr) => ({ kind: "exprStmt", expr: effectExpr(expr), loc: expr.loc })),
      result: {
        kind: "libCall",
        fn: "error.nodeThrow",
        args: [
          { kind: "numLit", value: kind, type: { kind: "f64" }, loc },
          { kind: "strLit", value: "", type: { kind: "string" }, loc },
          { kind: "strLit", value: message, type: { kind: "string" }, loc },
        ],
        type: original.type,
        loc,
      },
      type: original.type,
      loc,
    };
  }
  function effectStmt(s: IrStmt): IrStmt {
    const selected = straightSlots.branches.get(s);
    if (selected) return { kind: "block", body: selected.map(effectStmt), loc: s.loc };
    if (s.kind === "arraySetLength" && capacityOnly(s)) {
      // ScriptC's reserve is an allocation hint, not a length write.
      // The operands still evaluate even though Go can omit that hint.
      return {
        kind: "block",
        body: [s.arr, s.length].map((expr) => ({
          kind: "exprStmt",
          expr: effectExpr(expr),
          loc: expr.loc,
        })),
        loc: s.loc,
      };
    }
    if (s.kind === "arraySetLength" && validatedResize(s)) {
      // RangeError is excluded, not the independent operand effects.
      return {
        kind: "block",
        body: [s.arr, s.length].map((expr) => ({
          kind: "exprStmt",
          expr: effectExpr(expr),
          loc: s.loc,
        })),
        loc: s.loc,
      };
    }
    if (
      s.kind === "arraySetLength" &&
      (closedMaps ??= proveClosedScalarMaps(
        mod,
        straightSlots.hofSources,
        sortArrayLengthView,
      )).skipResizes.has(s)
    ) {
      // Both operands in the matched cached-length resize are pure locals
      // or scalar arithmetic. Dense map emission omits this exact node.
      return { kind: "block", body: [], loc: s.loc };
    }
    if (
      s.kind === "tryCatch" &&
      s.finallyBody === null &&
      s.catchLocalId !== null &&
      s.catchBody?.length === 2 &&
      !s.dropFinallyErrors &&
      !s.suppressFinallyErrors
    ) {
      const [cleanup, rethrow] = s.catchBody;
      if (
        cleanup?.kind === "exprStmt" &&
        (cleanup.expr.kind === "mapIntrinsic" || cleanup.expr.kind === "setIntrinsic") &&
        cleanup.expr.method === "iterExit" &&
        cleanup.expr.receiver.kind === "varRef" &&
        cleanup.expr.args.length === 0 &&
        rethrow?.kind === "rethrow" &&
        rethrow.localId === s.catchLocalId
      ) {
        // This exact compiler-generated handler performs a nonthrowing
        // cursor release and rethrows the same value. Its propagation
        // effect is exactly that of the guarded body. Keep the real
        // handler in emission, but don't seed it as an independent throw.
        return { kind: "block", body: s.tryBody.map(effectStmt), loc: s.loc };
      }
    }
    return mapStmtChildren(s, effectExpr, effectStmt);
  }
  const effectModule = explicit
    ? {
        ...mod,
        ...(mod.globals === undefined
          ? {}
          : {
              globals: mod.globals.map((g) => {
                if (!provedModuleFunctions.has(g.id)) return g;
                const { tdz: _tdz, ...proved } = g;
                return proved;
              }),
            }),
        functions: mod.functions.map((f) => ({
          ...f,
          // The recognized adapter only registers a synchronous queue
          // operation. Its vetted callback runs in a later microtask.
          body: nativeSorts.has(f.name)
            ? [{ kind: "exprStmt" as const, expr: sortMayThrowMarker(f), loc: f.loc }]
            : nativeMaps.has(f.name)
              ? [
                  {
                    kind: "exprStmt" as const,
                    expr: withCheckedEffect(
                      [],
                      { kind: "numLit", value: 0, type: { kind: "f64" }, loc: f.loc },
                      1,
                      "Cannot read properties of undefined (reading 'map')",
                    ).result,
                    loc: f.loc,
                  },
                ]
              : fulfillmentAdapters.get(f.name) !== undefined ||
                  linearAsync.get(f.name) !== undefined ||
                  fusedAwaitRejections.has(f.name) ||
                  guardedRetags.skipped.has(f.name) ||
                  mapAdapters.skipped.has(f.name) ||
                  straightSlots.skip.has(f.name) ||
                  jsonGraph.keyCopies.has(f.name) ||
                  typedPadding.has(f.name)
                ? []
                : (rejectionHandlers.get(f.name)?.body ?? f.body).map(effectStmt),
        })),
      }
    : undefined;
  const mayThrow =
    effectModule === undefined ? new Set<string>() : computeMayThrow(effectModule).fns;
  const checkedArrayCallbacks = new Map(
    [...closedArrayCallbacks].filter(([, plan]) =>
      [...plan.callers.values()].some((callbacks) =>
        callbacks.some((callback) => mayThrow.has(callback.fnName)),
      ),
    ),
  );
  // Remove only the checked native array operations from a second proof
  // graph, not from executable IR. Other effects still require full
  // backend support; an apparent entry throw is not a success by itself.
  function nonArrayEffectExpr(e: IrExpr): IrExpr {
    const typedPushMarker =
      e.kind === "arrIntrinsic" &&
      e.method === "join" &&
      e.receiver.type.kind === "array" &&
      e.type.kind === "f64";
    if (staticNodeThrow(e) !== undefined) return effectOnly([], e.loc);
    if (e.kind === "caughtCheck" && checkedCaughtError(e) !== undefined)
      return effectOnly([e.value], e.loc);
    const checked = checkedDynamic(e);
    if (checked !== undefined) return effectOnly([checked.value], e.loc);
    if (e.kind === "arrIntrinsic" && (checkedJoinShape(e) !== undefined || typedPushMarker)) {
      return effectOnly([e.receiver, ...e.args], e.loc, e.type.kind === "string");
    }
    return mapExprChildren(e, nonArrayEffectExpr, nonArrayEffectStmt);
  }
  function effectOnly(values: readonly IrExpr[], loc: SrcLoc, stringResult = false): IrExpr {
    const result: IrExpr = stringResult
      ? { kind: "strLit", type: { kind: "string" }, loc, value: "" }
      : { kind: "numLit", type: { kind: "f64" }, loc, value: 0 };
    return {
      kind: "seqExpr",
      stmts: values.map((expr) => ({ kind: "exprStmt", expr: nonArrayEffectExpr(expr), loc })),
      result,
      type: result.type,
      loc,
    };
  }
  function typedThrowHelper(t: IrType): string | undefined {
    switch (t.kind) {
      case "f64":
        return "ThrowNumber";
      case "bool":
        return "ThrowBoolean";
      case "string":
        return "ThrowText";
      case "dyn":
        return "ThrowValue";
      case "object":
        return standardErrorType(t.className) ? "ThrowError" : undefined;
    }
  }
  const boundRethrows = proveBoundRethrows(mod);
  function nonArrayEffectStmt(s: IrStmt): IrStmt {
    if (s.kind === "rethrow" && boundRethrows.has(s)) {
      // The exceptional value has already been modeled by its producer.
      return { kind: "block", body: [], loc: s.loc };
    }
    if (
      s.kind === "tryCatch" &&
      s.catchBody !== null &&
      s.catchLocalId !== null &&
      catchHasBoundRethrow(s.catchBody, s.catchLocalId, boundRethrows)
    ) {
      // This catch can pass its input back out. Keep any unsupported
      // residual producer visible; replacing rethrow must not mask the
      // earlier unsafe operation merely because it is inside a handler.
      return {
        kind: "block",
        body: [...s.tryBody, ...s.catchBody, ...(s.finallyBody ?? [])].map(nonArrayEffectStmt),
        loc: s.loc,
      };
    }
    if (s.kind === "throw" && typedThrowHelper(s.value.type) !== undefined) {
      // Go can propagate the wrapped value unchanged. Keep effects from
      // evaluating its operand, including any unsupported conversion.
      return { kind: "exprStmt", expr: nonArrayEffectExpr(s.value), loc: s.loc };
    }
    if (s.kind === "arraySetLength" && checkedResizeShape(s)) {
      return { kind: "exprStmt", expr: effectOnly([s.arr, s.length], s.loc), loc: s.loc };
    }
    return mapStmtChildren(s, nonArrayEffectExpr, nonArrayEffectStmt);
  }
  const entryMayThrow = mayThrow.has(mod.entry);
  const residualEffects =
    effectModule !== undefined && entryMayThrow
      ? computeMayThrow(
          {
            ...effectModule,
            functions: effectModule.functions.map((f) => ({
              ...f,
              body: f.body.map(nonArrayEffectStmt),
            })),
          },
          { explain: true },
        )
      : undefined;
  if (residualEffects?.fns.has(mod.entry)) {
    // Explain the remaining exception source, not the already supported
    // checked operation that happened to appear first in the full graph.
    const why = residualEffects.why;
    const seen = new Set<string>();
    let current = mod.entry;
    let loc = entryLoc;
    let detail: string | undefined;
    while (!seen.has(current)) {
      seen.add(current);
      const reason = why?.get(current);
      if (reason === undefined) break;
      if (reason.loc !== null) loc = reason.loc;
      if (reason.kind === "seed") {
        detail = reason.what;
        break;
      }
      if (reason.kind === "indirect" && reason.target === "") {
        detail = "an indirect call that may throw";
        break;
      }
      current = reason.kind === "call" ? reason.callee : reason.target;
    }
    const message = "an exception that can escape the program entry";
    fail(detail === undefined ? message : `${message} (${detail})`, loc);
  }
  // The frontend emits built-in shape tables even for scalar programs. Reject
  // unsupported values at their use, not the mere presence of metadata.

  const records = new Map(
    (mod.records ?? []).map((shape, index) => [shape.id, { shape, name: `sgRecord${index}` }]),
  );
  const usedRecords = new Set<string>();
  const classes = new Map(
    (mod.classes ?? []).map((shape, i) => [shape.name, { shape, name: `sgClass${i}` }]),
  );
  const usedClasses = new Set<string>();
  const plainClassMetadata = new Set([
    "name",
    "jsName",
    "jsLength",
    "fields",
    "methods",
    "prototypeNames",
    "loc",
    "genericOf",
  ]);
  const initializedClassMaps = new Set<string>();
  function nativeClassMap(type: IrType): boolean {
    return (
      type.kind === "map" &&
      ["f64", "string"].includes(type.key.kind) &&
      ["f64", "bool", "string", "record"].includes(type.value.kind)
    );
  }
  function checkClassMapInitialization(name: string, loc: SrcLoc) {
    if (initializedClassMaps.has(name)) return;
    const c = classes.get(name)!;
    const fields = new Map(
      c.shape.fields.filter((f) => nativeClassMap(f.type)).map((f) => [f.name, f.type]),
    );
    if (!fields.size) return;
    const constructor = mod.functions.find((f) => f.name === `%${name}.constructor`);
    const target = constructor?.params[0];
    if (
      !constructor ||
      constructor.async ||
      constructor.generator ||
      constructor.tier ||
      constructor.returnType.kind !== "void" ||
      target?.type.kind !== "object" ||
      target.type.className !== name
    )
      return fail("a Map class field without an exact plain constructor", loc);
    const count = fields.size;
    for (const stmt of constructor.body.slice(0, count)) {
      if (
        stmt.kind !== "fieldSet" ||
        stmt.sloppy ||
        stmt.define ||
        stmt.attributesChecked ||
        stmt.className !== name ||
        stmt.obj.kind !== "varRef" ||
        stmt.obj.localId !== target.localId ||
        !typeEquals(stmt.obj.type, target.type) ||
        stmt.value.kind !== "mapNew" ||
        stmt.value.seed?.length
      )
        return fail("a Map class field not initialized before other constructor work", stmt.loc);
      const type = fields.get(stmt.field);
      if (type === undefined || !typeEquals(type, stmt.value.type))
        return fail("a Map class initializer with a different field or type", stmt.loc);
      fields.delete(stmt.field);
    }
    if (fields.size) return fail("a missing Map class field initializer", loc);
    initializedClassMaps.add(name);
  }
  function staticClass(name: string, loc: SrcLoc) {
    const c = classes.get(name) ?? fail(`undeclared class ${name}`, loc);
    if (
      Object.keys(c.shape).some((key) => !plainClassMetadata.has(key)) ||
      c.shape.fields.some(
        (field) =>
          !["f64", "bool", "string"].includes(field.type.kind) && !nativeClassMap(field.type),
      )
    )
      fail(`non-plain class ${name}`, loc);
    checkClassMapInitialization(name, loc);
    usedClasses.add(name);
    return c;
  }
  function classField(className: string, key: string, loc: SrcLoc): string {
    const c = staticClass(className, loc);
    const index = c.shape.fields.findIndex((field) => field.name === key);
    return index < 0 ? fail(`unknown class field ${key}`, loc) : `Field${index}`;
  }
  const unions = new Map(
    (mod.unions ?? []).map((def, index) => [def.id, { def, name: `sgUnion${index}` }]),
  );
  const usedUnions = new Set<string>();
  const unionEquality = new Map<string, string>();
  const dynamicUnionChecks = new Map<string, string>();
  const jsonRecordBoxers = new Map<string, string>();
  const jsonRuntimeProjectors = new Map<string, string>();
  // Native scalar or void Promise|undefined uses its typed promise pointer;
  // nil denotes exactly the undefined arm and is not a fulfilled promise.
  function optionalVoidPromiseTag(arms: readonly IrType[]): number | undefined {
    const tag = optionalNativePromiseTag(arms);
    if (tag === undefined) return;
    const arm = arms[tag];
    return arm?.kind === "promise" && arm.inner.kind === "void" ? tag : undefined;
  }
  function optionalNativePromiseTag(arms: readonly IrType[]): number | undefined {
    if (arms.length !== 2) return;
    const tag = arms.findIndex(
      (arm) => arm.kind === "promise" && (arm.inner.kind === "void" || isPromiseScalar(arm.inner)),
    );
    return tag >= 0 && arms[1 - tag]?.kind === "undefinedT" ? tag : undefined;
  }
  function nativeVoidCallback(t: IrType): boolean {
    if (
      t.kind !== "func" ||
      t.rest ||
      t.restAbi ||
      t.argumentsAll ||
      t.argumentsPresence ||
      t.params.length !== 1 ||
      t.params[0]?.kind !== "f64" ||
      t.ret.kind !== "union"
    )
      return false;
    const result = unions.get(t.ret.unionId)?.def;
    return (
      result !== undefined &&
      !result.discriminant &&
      optionalVoidPromiseTag(result.arms) !== undefined
    );
  }
  function optionalVoidCallbackTag(arms: readonly IrType[]): number | undefined {
    if (arms.length !== 2) return;
    const tag = arms.findIndex(nativeVoidCallback);
    return tag >= 0 && arms[1 - tag]?.kind === "undefinedT" ? tag : undefined;
  }
  function nullableNativeHandleTag(arms: readonly IrType[]): number | undefined {
    return (
      optionalNativePromiseTag(arms) ??
      optionalVoidCallbackTag(arms) ??
      optionalPlainReferenceTag(arms)
    );
  }
  function union(id: string, loc: SrcLoc) {
    const u = unions.get(id) ?? fail(`undeclared union ${id}`, loc);
    if (jsonGraph.union.has(id)) { usedUnions.add(id); return u; }
    if (taggedRecords.unions.has(id)) {
      usedUnions.add(id);
      for (const arm of u.def.arms) if (arm.kind === "record") record(arm.shapeId, loc);
      return u;
    }
    if (
      u.def.discriminant ||
      (nullableNativeHandleTag(u.def.arms) === undefined &&
        u.def.arms.some(
          (a) =>
            a.kind !== "f64" &&
            a.kind !== "bool" &&
            a.kind !== "string" &&
            a.kind !== "nullT" &&
            a.kind !== "undefinedT",
        ))
    )
      fail(`non-scalar union ${id}`, loc);
    usedUnions.add(id);
    const tag = optionalRecordTag(u.def.arms);
    const payload = tag === undefined ? undefined : u.def.arms[tag];
    if (payload?.kind === "record") record(payload.shapeId, loc);
    const callbackTag = optionalVoidCallbackTag(u.def.arms);
    if (callbackTag !== undefined) {
      const callback = u.def.arms[callbackTag];
      if (callback?.kind === "func" && callback.ret.kind === "union")
        usedUnions.add(callback.ret.unionId);
    }
    return u;
  }
  function taggedMapType(type: IrType): boolean {
    return type.kind === "union" && taggedRecords.unions.has(type.unionId);
  }
  function optionalScalarMapTag(type: IrType): number | undefined {
    if (type.kind !== "union") return;
    const def = unions.get(type.unionId)?.def;
    if (def?.arms.length !== 2 || def.discriminant) return;
    const miss = def.arms.findIndex((arm) => arm.kind === "undefinedT");
    if (miss >= 0 && unionField(def.arms[1 - miss]!) !== undefined) return miss;
  }
  function unionField(arm: IrType): "Number" | "Boolean" | "Text" | undefined {
    if (arm.kind === "f64") return "Number";
    if (arm.kind === "bool") return "Boolean";
    if (arm.kind === "string") return "Text";
  }
  function nativeScalarSet(type: IrType): boolean {
    return type.kind === "set" && (type.elem.kind === "string" || type.elem.kind === "f64");
  }
  const tuple = (t: IrType): boolean =>
    t.kind === "record" &&
    records.get(t.shapeId)?.shape.tuple === true &&
    records.get(t.shapeId)!.shape.fields.every((f, i) => f.name === String(i) && !f.optional);
  function record(shapeId: string, loc: SrcLoc) {
    const r = records.get(shapeId) ?? fail(`undeclared record ${shapeId}`, loc);
    const { shape } = r;
    if (usedRecords.has(shapeId)) return r;
    if (
      (shape.tuple && shape.fields.some((member, index) => member.name !== String(index))) ||
      shape.indexValue ||
      shape.freezable ||
      shape.accessorOrder ||
      (shape.orderVariants && !recordJSON.active.has(shapeId)) ||
      !shape.fields.length ||
      shape.fields.some(
        (field) =>
          field.optional ||
          (!["f64", "bool", "string", "record"].includes(field.type.kind) &&
            !nativeScalarSet(field.type) &&
            !(shape.tuple && nativeScalarArray(field.type)) &&
            callbackFieldUnion(field.type) === undefined &&
            jsonAbsentTag(shapeId, field.type) === undefined &&
            !jsonScalarUnion(shapeId, field.type)),
      )
    )
      fail(`non-scalar record ${shapeId}`, loc);
    usedRecords.add(shapeId);
    for (const field of shape.fields) {
      if (field.type.kind === "union") union(field.type.unionId, loc);
      if (field.type.kind === "record") record(field.type.shapeId, loc);
    }
    return r;
  }
  function jsonScalarUnion(shapeId: string, type: IrType): boolean {
    if (!recordJSON.active.has(shapeId) || type.kind !== "union") return false;
    const u = unions.get(type.unionId)?.def;
    return !!u && !u.discriminant && u.arms.every((arm) =>
      ["bool", "string", "f64", "nullT", "undefinedT"].includes(arm.kind));
  }
  function jsonAbsentTag(shapeId: string, type: IrType): number | undefined {
    if (type.kind !== "union" || !jsonScalarUnion(shapeId, type)) return;
    const tag = unions.get(type.unionId)!.def.arms.findIndex((arm) => arm.kind === "undefinedT");
    return tag >= 0 ? tag : undefined;
  }
  function callbackFieldUnion(type: IrType): string | undefined {
    return type.kind === "union" &&
      optionalVoidCallbackTag(unions.get(type.unionId)?.def.arms ?? []) !== undefined
      ? type.unionId
      : undefined;
  }
  function field(shapeId: string, name: string, loc: SrcLoc): string {
    const index = record(shapeId, loc).shape.fields.findIndex((f) => f.name === name);
    return index < 0 ? fail(`unknown record field ${name}`, loc) : `Field${index}`;
  }

  function collectionKeyKind(type: IrType, loc: SrcLoc): "Number" | "Text" {
    if (type.kind === "f64") return "Number";
    if (type.kind === "string") return "Text";
    return fail(`collection key outside number and string (${type.kind})`, loc);
  }
  function goType(type: IrType, loc: SrcLoc): string {
    switch (type.kind) {
      case "f64":
        return "float64";
      case "bool":
        return "bool";
      case "string":
        needsCore = true;
        return "core.Text";
      case "caught":
        needsCore = true;
        return "*core.Thrown";
      case "dyn":
        needsCore = true;
        return "core.Val";
      case "void":
        return "";
      case "record":
        if (jsonGraph.record.has(type.shapeId)) {
          needsCore = true;
          return "*core.JSONGraphObject";
        }
        return `*${record(type.shapeId, loc).name}`;
      case "bigint":
      case "symbol":
        if (jsonGraph.record.size === 0) return fail(`type ${type.kind}`,loc);
        needsCore=true;
        return "core.JSONGraph";
      case "object":
        if (standardErrorType(type.className)) {
          needsCore = true;
          return "*core.JSError";
        }
        return `*${staticClass(type.className, loc).name}`;
      case "promise":
        if (
          type.inner.kind !== "void" &&
          !isPromiseScalar(type.inner) &&
          !isPromiseArrayPayload(type.inner)
        )
          return fail("a Promise outside scalar fulfillment", loc);
        needsMicrotasks = true;
        return `*eventloop.Promise[${goType(type.inner, loc) || "struct{}"}]`;
      case "union":
        return union(type.unionId, loc).name;
      case "func": {
        if (type.rest || type.restAbi || type.argumentsAll || type.argumentsPresence)
          return fail("variadic functions or the arguments object", loc);
        const result = goType(type.ret, loc);
        return `func(${type.params.map((p) => goType(p, loc)).join(", ")})${result ? ` ${result}` : ""}`;
      }
      case "array":
        if (
          type.elem.kind === "union" &&
          nullableNativeHandleTag(union(type.elem.unionId, loc).def.arms) !== undefined &&
          optionalPlainReferenceTag(union(type.elem.unionId, loc).def.arms) === undefined
        )
          return fail("an array of optional native handles", loc);
        if (!["f64", "bool", "string", "array", "record", "union"].includes(type.elem.kind))
          return fail(`non-scalar array of ${type.elem.kind}`, loc);
        needsCore = true;
        return `*core.Array[${goType(type.elem, loc)}]`;
      case "map": {
        const kind = collectionKeyKind(type.key, loc);
        if (
          !["f64", "bool", "string", "record"].includes(type.value.kind) &&
          !nativeScalarArray(type.value) &&
          optionalScalarMapTag(type.value) === undefined &&
          !taggedMapType(type.value)
        )
          return fail(
            "a Map outside scalar, plain record or scalar array values (optional support is limited to scalars)",
            loc,
          );
        needsCore = true;
        return `*core.${kind}Map[${goType(type.value, loc)}]`;
      }
      case "set": {
        const kind = collectionKeyKind(type.elem, loc);
        needsCore = true;
        return `*core.${kind}Set`;
      }
      default:
        return fail(`type ${type.kind}`, loc);
    }
  }

  const globals = new Map((mod.globals ?? []).map((g, i) => [g.id, `sgGlobal${i}`]));
  const functions = new Map(mod.functions.map((fn, i) => [fn.name, `sgFunc${i}`]));
  const declarations = new Map(mod.functions.map((fn) => [fn.name, fn]));
  const entry = functions.get(mod.entry) ?? fail("a module without an entry function");
  const output: string[] = [];
  let needsConsole = false;
  let needsCore = false;
  let needsMicrotasks = false;
  let needsTimers = false;
  let needsTicks = false;
  // These entry suffixes explicitly select Node's bootstrap mode.
  // Do not guess the mode from an ordinary .ts file's syntax.
  const tickMode = mod.sourceFile.endsWith(".mts")
    ? "AfterESMEntry"
    : mod.sourceFile.endsWith(".cts")
      ? "AfterTurn"
      : undefined;
  let needsPosixPath = false;
  let needsWin32Path = false;
  let needsFSRead = false;
  let needsFSHex = false;
  let needsFSBase64 = false;
  let denseReads: ReadonlySet<IrExpr> | undefined;
  let numericConsole: ReturnType<typeof numericConsoleProof> | undefined;
  let forEachReads: ReadonlySet<IrExpr> | undefined;
  let stateReads: ReadonlySet<IrExpr> | undefined;
  const textSearchHelpers = new Map([
    ["indexOf", "IndexOf"],
    ["includes", "Includes"],
    ["startsWith", "StartsWith"],
    ["endsWith", "EndsWith"],
  ]);
  const fileReadTextHelpers = new Map([
    ["utf8", { family: "fsread", helper: "UTF8" }],
    ["utf-8", { family: "fsread", helper: "UTF8" }],
    ["ascii", { family: "fsread", helper: "ASCII" }],
    ["latin1", { family: "fsread", helper: "Latin1" }],
    ["binary", { family: "fsread", helper: "Latin1" }],
    ["utf16le", { family: "fsread", helper: "UTF16LE" }],
    ["utf-16le", { family: "fsread", helper: "UTF16LE" }],
    ["ucs2", { family: "fsread", helper: "UTF16LE" }],
    ["ucs-2", { family: "fsread", helper: "UTF16LE" }],
    ["hex", { family: "fshex", helper: "Read" }],
    ["base64", { family: "fsbase64", helper: "Read" }],
    ["base64url", { family: "fsbase64", helper: "ReadURL" }],
  ]);
  const pathLibraries = new Map([
    ["path.basename", { family: "pathposix", helper: "Basename", arity: 2, result: "string" }],
    ["path.dirname", { family: "pathposix", helper: "Dirname", arity: 1, result: "string" }],
    ["path.extname", { family: "pathposix", helper: "Extname", arity: 1, result: "string" }],
    ["path.isAbsolute", { family: "pathposix", helper: "IsAbsolute", arity: 1, result: "bool" }],
    ["path.normalize", { family: "pathposix", helper: "Normalize", arity: 1, result: "string" }],
    ["path.format", { family: "pathposix", helper: "Format", arity: 5, result: "string" }],
    ["path.win32Basename", { family: "pathwin32", helper: "Basename", arity: 2, result: "string" }],
    ["path.win32Dirname", { family: "pathwin32", helper: "Dirname", arity: 1, result: "string" }],
    ["path.win32Format", { family: "pathwin32", helper: "Format", arity: 5, result: "string" }],
    ["path.win32Extname", { family: "pathwin32", helper: "Extname", arity: 1, result: "string" }],
    [
      "path.win32Normalize",
      { family: "pathwin32", helper: "Normalize", arity: 1, result: "string" },
    ],
    [
      "path.win32IsAbsolute",
      { family: "pathwin32", helper: "IsAbsolute", arity: 1, result: "bool" },
    ],
  ]);
  const numericLibraries = new Map([
    ["math.abs", { helper: "Absolute", arity: 1, result: "f64" }],
    ["math.floor", { helper: "Floor", arity: 1, result: "f64" }],
    ["math.ceil", { helper: "Ceiling", arity: 1, result: "f64" }],
    ["math.round", { helper: "Round", arity: 1, result: "f64" }],
    ["math.sign", { helper: "Sign", arity: 1, result: "f64" }],
    ["math.trunc", { helper: "Truncate", arity: 1, result: "f64" }],
    ["math.sqrt", { helper: "SquareRoot", arity: 1, result: "f64" }],
    ["math.f16round", { helper: "RoundFloat16", arity: 1, result: "f64" }],
    ["math.fround", { helper: "RoundFloat32", arity: 1, result: "f64" }],
    ["math.clz32", { helper: "LeadingZeros32", arity: 1, result: "f64" }],
    ["math.imul", { helper: "MultiplyInt32", arity: 2, result: "f64" }],
    ["num.isNaN", { helper: "NumberIsNaN", arity: 1, result: "bool" }],
    ["math.max", { helper: "Maximum", arity: 2, result: "f64" }],
    ["math.min", { helper: "Minimum", arity: 2, result: "f64" }],
    ["num.sameValue", { helper: "NumberSameValue", arity: 2, result: "bool" }],
    ["number.isSafeInteger", { helper: "NumberIsSafeInteger", arity: 1, result: "bool" }],
  ]);
  const bitOperations = new Set(["&", "|", "^", "<<", ">>", ">>>"]);
  const numberHelpers = new Map<string, string>([
    ["%", "Remainder"],
    ["**", "Exponentiate"],
    ["&", "BitAnd"],
    ["|", "BitOr"],
    ["^", "BitXor"],
    ["<<", "ShiftLeft"],
    [">>", "ShiftRight"],
    [">>>", "ShiftRightUnsigned"],
  ]);
  function core(name: string, ...args: string[]): string {
    needsCore = true;
    return `core.${name}(${args.join(", ")})`;
  }
  let needsNumber = false;
  let consoleProof: ReturnType<typeof makeConsoleProof> | undefined;
  let noPercentLabels: ReadonlySet<IrExpr> | undefined;
  let resolverCells: ReturnType<typeof resolverCaptureProof> | undefined;
  for (const g of mod.globals ?? []) {
    if ((g.tdz && !provedModuleFunctions.has(g.id)) || g.initFlag !== undefined)
      fail(`TDZ global ${g.name}`, g.source?.loc);
    output.push(`var ${globals.get(g.id)} ${goType(g.type, entryLoc)}`);
  }
  for (const fn of mod.functions) {
    if (
      fusedAwaitRejections.has(fn.name) ||
      guardedRetags.skipped.has(fn.name) ||
      mapAdapters.skipped.has(fn.name) ||
      straightSlots.skip.has(fn.name)
    )
      continue;
    // Exact ordinary map helpers are called directly in evaluate(), with
    // their callback effect handled by the enclosing completion region.
    if (nativeMaps.has(fn.name)) continue;
    if (jsonGraph.keyCopies.has(fn.name)) {
      const param = fn.params[0]!;
      output.push(`func ${functions.get(fn.name)}(r ${goType(param.type,fn.loc)}) ${goType(fn.returnType,fn.loc)} { return r.Keys() }`);
      continue;
    }
    const sort = nativeSorts.get(fn.name);
    if (sort !== undefined) {
      const [receiver, comparator, key] = fn.params;
      const array = goType(receiver!.type, fn.loc);
      const elem = goType(sort.elem, fn.loc);
      const compare = goType(comparator!.type, fn.loc);
      const keyArgument = key ? `, _ ${goType(key.type, fn.loc)}` : "";
      const values = ["x", "y"].slice(0, sort.arity).join(", ");
      output.push(
        `func ${functions.get(fn.name)}(a ${array}, f ${compare}${keyArgument}) (${array}, *core.Thrown) {`,
        `	return a.SortNativeChecked(${String(sort.copy)}, func(x, y ${elem}) (float64, *core.Thrown) { return f(${values}), nil })`,
        "}",
      );
      continue;
    }
    const parsedPath = typedParsedPath(fn);
    if (parsedPath !== undefined) {
      const r = record(parsedPath.shapeId, fn.loc);
      if (
        r.shape.fields.length !== parsedPath.fields.length ||
        r.shape.fields.some((member) => member.type.kind !== "string")
      )
        fail("a ParsedPath output outside the pinned scalar record", fn.loc);
      if (parsedPath.family === "pathwin32") needsWin32Path = true;
      else needsPosixPath = true;
      needsCore = true;
      const values = parsedPath.fields.map(
        ({ name, index }) => `${field(parsedPath.shapeId, name, fn.loc)}: parts[${index}]`,
      );
      output.push(
        `func ${functions.get(fn.name)}(path core.Text) *${r.name} { parts := ${parsedPath.family}.Parse(path); return &${r.name}{${values.join(", ")}} }`,
      );
      continue;
    }
    // Verified padding helpers are exclusively inlined at supported
    // calls below. Other invocations or uses must refuse, not escape.
    if (typedPadding.has(fn.name)) continue;
    if (fn.tier === "dynamic" || fn.jsEntry) fail(`a dynamic-tier function (${fn.name})`, fn.loc);
    const adapter = fulfillmentAdapters.get(fn.name);
    if (adapter !== undefined) {
      const [source, callback] = fn.params;
      const args = `p ${goType(source!.type, fn.loc)}, callback ${goType(callback!.type, fn.loc)}`;
      const ret = goType({ kind: "promise", inner: fn.returnType }, fn.loc);
      let reaction = `eventloop.${adapter}(p, callback)`;
      if (adapter === "ThenUndefined" || adapter === "ThenUndefinedVoid") {
        const undefinedValue = core("Undefined");
        reaction =
          adapter === "ThenUndefinedVoid"
            ? `eventloop.ThenIgnoringVoid(p, func() { callback(${undefinedValue}) })`
            : `eventloop.ThenIgnoring(p, func() ${goType(fn.returnType, fn.loc)} { return callback(${undefinedValue}) })`;
      }
      output.push(`func ${functions.get(fn.name)}(${args}) ${ret} { return ${reaction} }`);
      continue;
    }
    const rejectionHandler = rejectionHandlers.get(fn.name);
    const segments = linearAsync.get(fn.name);
    if (rejectionHandler !== undefined && mayThrow.has(fn.name))
      fail("a rejection callback that may throw", fn.loc);
    if (
      fn.classCaptures?.length ||
      (fn.async && segments === undefined && rejectionHandler === undefined) ||
      fn.generator
    )
      fail(`non-scalar function ${fn.name}`, fn.loc);
    const locals = new Map(fn.locals.map((local, i) => [local.id, `sgLocal${i}`]));
    const local = (id: string, loc: SrcLoc) =>
      locals.get(id) ?? globals.get(id) ?? fail(`binding ${id}`, loc);
    const boxed = new Set(fn.locals.filter((l) => l.boxed).map((l) => l.id));
    const captureIds = new Set(fn.captures?.map((c) => c.localId));
    const slot = (id: string, loc: SrcLoc) =>
      boxed.has(id) ? `(*${local(id, loc)})` : local(id, loc);
    function cellType(id: string, loc: SrcLoc) {
      const local = fn.locals.find((l) => l.id === id) ?? fail(`unknown cell ${id}`, loc);
      const type = local.type;
      const immutableVoidCallback = !local.mutable && nativeVoidCallback(type);
      if (
        type.kind !== "f64" &&
        type.kind !== "bool" &&
        type.kind !== "string" &&
        !(type.kind === "map" && capturedMaps.get(fn.name)?.has(id)) &&
        (type.kind !== "func" ||
          (!immutableVoidCallback &&
            !(resolverCells ??= resolverCaptureProof(mod)).get(fn.name)?.has(id)))
      )
        fail(`captured value of type ${type.kind}`, loc);
      return goType(type, loc);
    }
    const captures = (fn.captures ?? []).map(
      (c) => `${local(c.localId, fn.loc)} *${cellType(c.localId, fn.loc)}`,
    );
    const checkedCallbacks = checkedArrayCallbacks.get(fn.name);
    function checkedFunctionSignature(type: Extract<IrType, { kind: "func" }>, loc: SrcLoc) {
      needsCore = true;
      const result = goType(type.ret, loc);
      const returns = result ? `(${result}, *core.Thrown)` : "*core.Thrown";
      return `func(${type.params.map((p) => goType(p, loc)).join(", ")}) ${returns}`;
    }
    const params = fn.params.map((p) => {
      const name = local(p.localId, fn.loc);
      const slot = checkedCallbacks?.slots.find((s) => s.id === p.localId);
      const type = slot ? checkedFunctionSignature(slot.signature, fn.loc) : goType(p.type, fn.loc);
      return `${boxed.has(p.localId) ? `${name}Input` : name} ${type}`;
    });
    const paramIds = new Set(fn.params.map((p) => p.localId));
    const result = goType(fn.returnType, fn.loc);
    const throws = mayThrow.has(fn.name);
    if (throws) needsCore = true;
    const regions: number[] = [];
    const discardsHostError: boolean[] = [];
    type Target = {
      kind: "loop" | "switch" | "block";
      label: string;
      names: readonly string[];
      namedJump: boolean;
      breakTag: number;
      continueTag: number;
      exits: Set<"break" | "continue">;
    };
    const targets: Target[] = [];
    let nextTarget = 0;
    const completionType = () => {
      needsCore = true;
      return `core.Flow[${result || "struct{}"}]`;
    };
    function returning(value?: string) {
      if (regions.length > 0)
        return `return ${completionType()}{Returned: true${value === undefined ? "" : `, Value: ${value}`}}`;
      if (throws) return value === undefined ? "return nil" : `return ${value}, nil`;
      return value === undefined ? "return" : `return ${value}`;
    }
    function throwing(payload: string) {
      if (regions.length > 0) return `return ${completionType()}{Thrown: ${payload}}`;
      if (!throws) return 'panic("scriptgo: exception escaped a nonthrowing function")';
      return result ? `return *new(${result}), ${payload}` : `return ${payload}`;
    }

    // Go specifies the order of CALLS in an expression, not of all reads
    // relative to calls. Save each argument/operand before evaluating the
    // following one: later JS effects may modify an earlier object's field
    // or reassign a binding the first expression reads.
    function ordered(
      values: readonly IrExpr[],
      type: IrType,
      loc: SrcLoc,
      finish: (names: string[]) => string,
    ): string {
      const names = values.map((_, i) => `sgOperand${i}`);
      const declarations = values.map((value, i) => `${names[i]} := ${expr(value)}`).join("; ");
      const result = goType(type, loc);
      return `func()${result ? ` ${result}` : ""} { ${declarations}; ${result ? "return " : ""}${finish(names)} }()`;
    }
    // A Number-valued bitwise result becomes exactly the same uint32 if it
    // feeds another bitwise operation. Keep it in that representation across
    // a small pure tree; materialize the JS signedness only at the root.
    function pureBitTree(root: IrExpr): string | undefined {
      const unsigned = root.kind === "bin" && root.op === ">>>";
      let budget = 64;
      let operations = 0;
      const reads = new Map<string, { value: string; uses: number }>();
      function rawBits(e: IrExpr): { value: string; literal?: number } | undefined {
        if (--budget < 0 || e.type.kind !== "f64") return;
        if (e.kind === "numLit") {
          const literal = e.value >>> 0;
          return { value: core("Uint32Literal", String(literal)), literal };
        }
        if (e.kind === "varRef" && !boxed.has(e.localId)) {
          const binding = slot(e.localId, e.loc);
          let read = reads.get(binding);
          if (read === undefined) {
            read = { value: `sgBit${reads.size}`, uses: 0 };
            reads.set(binding, read);
          }
          read.uses++;
          return { value: `@${read.value}@` };
        }
        if (e.kind === "unary" && e.op === "~") {
          operations++;
          const operand = rawBits(e.operand);
          return operand && { value: `(^${operand.value})` };
        }
        if (e.kind !== "bin" || !bitOperations.has(e.op)) return;
        operations++;
        const left = rawBits(e.left);
        const right = rawBits(e.right);
        if (left === undefined || right === undefined) return;
        if (e.op === "<<" || e.op === ">>" || e.op === ">>>") {
          const count =
            right.literal === undefined ? `(${right.value} & 31)` : String(right.literal & 31);
          if (count === "0") return left;
          if (e.op === ">>") return { value: `uint32(int32(${left.value}) >> ${count})` };
          return { value: `(${left.value} ${e.op === "<<" ? "<<" : ">>"} ${count})` };
        }
        return { value: `(${left.value} ${e.op} ${right.value})` };
      }
      const result = rawBits(root);
      if (result === undefined || operations < 2) return;
      let value = unsigned ? `float64(${result.value})` : `float64(int32(${result.value}))`;
      const repeated: string[] = [];
      for (const [binding, read] of reads) {
        const bits = core("Uint32Bits", binding);
        if (read.uses > 1) repeated.push(`${read.value} := ${bits}`);
        value = value.split(`@${read.value}@`).join(read.uses > 1 ? read.value : bits);
      }
      return repeated.length
        ? `func() float64 { ${repeated.join("; ")}; return ${value} }()`
        : value;
    }
    function ordinaryIndex(e: IrExpr): boolean {
      return (
        e.kind === "numLit" && Number.isInteger(e.value) && e.value >= 0 && e.value < 4294967295
      );
    }
    let validatedArrayRead = 0;
    function isStateGuardedRead(e: Extract<IrExpr, { kind: "ternary" }>): boolean {
      const { cond, then, else_: otherwise } = e;
      const read =
        then.kind === "unionWrap"
          ? then.value
          : then.kind === "call" &&
              then.callee.startsWith("%union.retag.") &&
              then.args.length === 1
            ? then.args[0]
            : undefined;

      if (
        cond.kind !== "bin" ||
        cond.op !== "===" ||
        cond.left.kind !== "arrayState" ||
        cond.right.kind !== "numLit" ||
        cond.right.value !== 1 ||
        read?.kind !== "arrayGet" ||
        otherwise.kind !== "unionWrap" ||
        otherwise.value.kind !== "unitLit" ||
        otherwise.value.unit !== "undefined"
      )
        return false;
      const state = cond.left;
      return (
        state.arr.kind === "varRef" &&
        state.index.kind === "varRef" &&
        read.arr.kind === "varRef" &&
        read.index.kind === "varRef" &&
        state.arr.localId === read.arr.localId &&
        state.index.localId === read.index.localId &&
        typeEquals(state.arr.type, read.arr.type) &&
        typeEquals(state.index.type, read.index.type)
      );
    }
    const suspendedValues = new Map<string, string>();
    function literalText(text: string): string {
      needsCore = true;
      let bytes = "";
      for (let i = 0; i < text.length; i++) {
        const unit = text.charCodeAt(i);
        bytes += `\\x${(unit >>> 8).toString(16).padStart(2, "0")}\\x${(unit & 255).toString(16).padStart(2, "0")}`;
      }
      return `core.Text("${bytes}")`;
    }
    function jsonRuntimeProjector(type: IrType, loc: SrcLoc): string {
      if (type.kind === "f64" || type.kind === "string" || type.kind === "bool") {
        const [name, tag, narrow, label] = type.kind === "f64"
          ? ["Number", "NumberTag", "NarrowNumber", "number"]
          : type.kind === "string" ? ["Text", "TextTag", "NarrowText", "string"]
          : ["Bool", "BooleanTag", "NarrowBoolean", "boolean"];
        const helper = "sgParsedJSON" + name;
        const target = goType(type, loc);
        if (!jsonRuntimeProjectors.has(helper))
          jsonRuntimeProjectors.set(helper,
            `func ${helper}(v core.ParsedJSON, path core.Text) (${target}, *core.Thrown) { if v.ScalarTag() != core.${tag} { return *new(${target}), v.CheckFailure(${literalText(label)}, path) }; return v.Scalar.${narrow}(), nil }`);
        return helper;
      }
      if (type.kind === "union") {
        const u = union(type.unionId, loc), helper = "sgParsedJSON" + u.name;
        if (!jsonRuntimeProjectors.has(helper)) {
          const kinds = new Map([
            ["f64", ["NumberTag", "NarrowNumber", "number"]],
            ["bool", ["BooleanTag", "NarrowBoolean", "boolean"]],
            ["string", ["TextTag", "NarrowText", "string"]],
            ["nullT", ["NullTag", "", "null"]],
            ["undefinedT", ["UndefinedTag", "", "undefined"]],
          ]);
          const labels: string[] = [];
          const checks = u.def.arms.map((arm, i) => {
            const [tag, narrow, label] = kinds.get(arm.kind) ?? fail("a non-JSON parsed union arm", loc);
            labels.push(label!);
            const f = unionField(arm);
            return `case core.${tag}: return ${u.name}{Tag:${i}${f === undefined ? "" : `,${f}:v.Scalar.${narrow}()`}}, nil`;
          });
          jsonRuntimeProjectors.set(helper,
            `func ${helper}(v core.ParsedJSON, path core.Text) (${u.name}, *core.Thrown) { switch v.ScalarTag() { ${checks.join("; ")} }; return ${u.name}{}, v.CheckFailure(${literalText(labels.join(" | "))}, path) }`);
        }
        return helper;
      }
      if (type.kind === "record") {
        const r = record(type.shapeId, loc), helper = "sgParsedJSON" + r.name;
        if (!jsonRuntimeProjectors.has(helper)) {
          const names: string[] = [];
          const checks = r.shape.fields.flatMap((prop, i) => {
            if (prop.name === "%order") return [];
            const key = literalText(prop.name);
            names.push(key);
            const project = jsonRuntimeProjector(prop.type, loc);
            const optional = jsonAbsentTag(type.shapeId, prop.type) !== undefined;
            return [
              `member${i}, ${optional ? `has${i}` : "_"} := v.Own(${key})`,
              `field${i}, failure${i} := ${project}(member${i}, path + ${literalText("." + prop.name)})`,
              `if failure${i} != nil { return nil, failure${i} }`,
              `out.Field${i} = field${i}`,
              ...(optional ? [`out.Field${i}Present = has${i}`] : []),
            ];
          });
          jsonRuntimeProjectors.set(helper,
            `func ${helper}(v core.ParsedJSON, path core.Text) (*${r.name}, *core.Thrown) { if v.Object == nil { return nil, v.CheckFailure(${literalText("object")}, path) }; out := &${r.name}{}; ${checks.join("; ")}; out.JSONSource = v.SourceLayout([]core.Text{${names.join(", ")}}); return out, nil }`);
        }
        return helper;
      }
      return fail("invalid checked JSON projection target", loc);
    }
    function graphTag(type: IrType, loc: SrcLoc): string {
      return type.kind === "record" ? "Object"
        : type.kind === "array" ? "Array"
        : jsonGraph.scalarTags.get(type.kind) ?? fail(`unsupported JSON graph tag ${type.kind}`, loc);
    }
    function graphBox(e: IrExpr): string {
      if (e.type.kind === "union" && jsonGraph.union.has(e.type.unionId)) return expr(e);
      if (e.type.kind === "symbol" || e.type.kind === "bigint") return expr(e);
      if (e.kind === "unitLit") return core(e.unit === "null" ? "JSONGraphNull" : "JSONGraphUndefined");
      const tag = graphTag(e.type,e.loc);
      return core(e.type.kind === "record" ? "JSONGraphRecord" : "JSONGraph"+tag,expr(e));
    }
    function renderJSONSnapshot(value: JSONSnapshotLiteral, loc: SrcLoc): string {
      if (value === null) return core("Null");
      if (typeof value === "string") return core("TextValue", literalText(value));
      if (typeof value === "boolean") return core("Boolean", String(value));
      if (typeof value === "number") {
        const rendered = Object.is(value, -0) ? core("NegativeZero")
          : value === Infinity ? core("Infinity")
          : value === -Infinity ? `(-${core("Infinity")})`
          : String(value);
        return core("Number", rendered);
      }
      if (Array.isArray(value))
        return core("JSONSnapshotArray", `[]core.Val{${value.map((v) => renderJSONSnapshot(v, loc)).join(", ")}}`);
      const fields = value.fields.map(({ key, value: item }) =>
        `{Key:${literalText(key)}, Read:func() core.Val { return ${renderJSONSnapshot(item, loc)} }}`);
      return core("JSONSnapshotObject", `[]core.JSONField{${fields.join(", ")}}`);
    }
    function renderParsedJSON(proof: LiteralJSONProjection, loc: SrcLoc): string {
      switch (proof.kind) {
        case "f64": {
          if (Object.is(proof.value, -0)) return core("NegativeZero");
          needsNumber = true;
          return `sgNumber(${proof.value})`;
        }
        case "bool": return String(proof.value);
        case "string": return literalText(proof.value);
        case "union": {
          const u = union(proof.id, loc);
          const slot = unionField(u.def.arms[proof.tag]!);
          return `${u.name}{Tag:${proof.tag}${slot === undefined ? "" : `, ${slot}:${renderParsedJSON(proof.arm, loc)}`}}`;
        }
        case "record": {
          const r = record(proof.id, loc);
          const values = proof.props.flatMap((prop) => {
            const name = field(proof.id, prop.key, loc);
            const member = r.shape.fields.find((f) => f.name === prop.key)!;
            const value = `${name}: ${renderParsedJSON(prop.value, loc)}`;
            return jsonAbsentTag(proof.id, member.type) === undefined
              ? [value] : [value, `${name}Present: ${String(prop.present)}`];
          });
          if (r.shape.orderVariants) values.push(`${field(proof.id, "%order", loc)}: ${proof.order}`);
          if (proof.source !== undefined) {
            const keys = `[]core.Text{${proof.source.keys.map(literalText).join(", ")}}`;
            const extras = proof.source.extras.map(({ key, value }) =>
              `{Key:${literalText(key)}, Read:func() core.Val { return ${renderJSONSnapshot(value, loc)} }}`);
            const source = core("NewJSONSourceLayout", keys, `[]core.JSONField{${extras.join(", ")}}`);
            values.push(`JSONSource: ${source}`);
          }
          return `&${r.name}{${values.join(", ")}}`;
        }
        default: return fail("standalone unit from literal JSON", loc);
      }
    }
    function jsonBox(type: IrType, value: string, loc: SrcLoc): string {
      switch (type.kind) {
        case "nullT":
          return core("Null");
        case "undefinedT":
          return core("Undefined");
        case "f64":
          return core("Number", value);
        case "bool":
          return core("Boolean", value);
        case "string":
          return core("TextValue", value);
        case "array": {
          const scalar = jsonBox(type.elem, "element", loc);
          const param = goType(type.elem, loc);
          return core(
            "JSONTypedArray",
            value,
            `func(element ${param}) core.Val { return ${scalar} }`,
          );
        }
        case "union": {
          const u = union(type.unionId, loc);
          const arms = u.def.arms.map((arm, tag) => {
            const field = unionField(arm);
            return `case ${tag}: return ${jsonBox(arm, field === undefined ? "" : `v.${field}`, loc)}`;
          });
          return `func(v ${u.name}) core.Val { switch v.Tag { ${arms.join("; ")} }; panic("scriptgo: invalid JSON scalar union tag") }(${value})`;
        }
        case "record": {
          const r = record(type.shapeId, loc);
          const helper = `sgJSON${r.name}`;
          if (!jsonRecordBoxers.has(helper)) {
            const orders = shapeKeyOrders(r.shape);
            const render = (keys: readonly string[]) => {
              const fields = jsonKeyOrder(keys).map((name) => {
                const member = r.shape.fields.find((f) => f.name === name)!;
                const f = field(type.shapeId, name, loc);
                const read = jsonBox(member.type, `v.${f}`, loc);
                const entry = `core.JSONField{Key:${literalText(name)}, Read:func() core.Val { return ${read} }}`;
                return jsonAbsentTag(type.shapeId, member.type) === undefined
                  ? `out = append(out, ${entry})`
                  : `if v.${f}Present { out = append(out, ${entry}) }`;
              });
              const result = recordJSON.sourceShapes.has(type.shapeId) ? "v.JSONSource.Fields(out)" : "out";
              return `out := make([]core.JSONField, 0, ${keys.length}); ${fields.join("; ")}; return ${result}`;
            };
            const body = orders.length === 1 && !r.shape.orderVariants
              ? render(orders[0]!)
              : `switch v.${field(type.shapeId, "%order", loc)} { ${orders.map((o, i) => `case ${i}: ${render(o)}`).join("; ")} }; panic("scriptgo: invalid JSON own-key order")`;
            const construct = core("JSONTypedRecord", `func() []core.JSONField { ${body} }`);
            jsonRecordBoxers.set(
              helper,
              `func ${helper}(v *${r.name}) core.Val { return ${construct} }`,
            );
          }
          return `${helper}(${value})`;
        }
        default:
          return fail(`typed JSON payload of type ${type.kind}`, loc);
      }
    }

    function scalarTest(value: string, kind: string, loc: SrcLoc): string {
      const tag = new Map([
        ["number", "NumberTag"],
        ["boolean", "BooleanTag"],
        ["string", "TextTag"],
        ["null", "NullTag"],
        ["undefined", "UndefinedTag"],
      ]).get(kind);
      if (tag !== undefined) return `((${value}).Tag == core.${tag})`;
      if (kind === "nullish") return `(${value}).Nullish()`;
      if (kind === "truthy") return `(${value}).Truthy()`;
      return fail(`dynamic test ${kind}`, loc);
    }
    function emitRace(entries: readonly IrExpr[], type: IrType, loc: SrcLoc): string {
      if (
        type.kind !== "promise" ||
        (type.inner.kind !== "void" && !isPromiseScalar(type.inner)) ||
        entries.length === 0
      )
        return fail("Promise.race outside a nonempty native scalar or void literal", loc);
      const payload = type.inner.kind;
      if (
        !entries.every(
          (value) => value.type.kind === "promise" && value.type.inner.kind === payload,
        )
      )
        return fail("mixed or rejecting Promise.race entries", loc);
      return ordered(
        entries,
        type,
        loc,
        (values) => `eventloop.Race(&sgMicrotasks, ${values.join(", ")})`,
      );
    }

    let chainSequence = 0;
    const scalarChains = new Map<string, { code: string; kind: IrType["kind"] }>();
    let materializedOperands: ReadonlyMap<IrExpr, string> | undefined;
    function expr(e: IrExpr): string {
      const parsedRecord = recordJSON.parsed.get(e);
      if (parsedRecord !== undefined) return renderParsedJSON(parsedRecord, e.loc);
      const saved = materializedOperands?.get(e);
      if (saved !== undefined) return saved;
      const retag =
        guardedRetags.proven.get(e) ??
        guardedReferences.selected.get(e) ??
        straightSlots.projected.get(e);
      if (retag !== undefined) return expr(retag);
      goType(e.type, e.loc);
      const index = scalarIndexedRead(e);
      if (index !== undefined) {
        const got = ordered(
          [index.arr, index.index],
          index.type,
          e.loc,
          ([array, cursor]) => `${array}.GetPresent(${cursor})`,
        );
        if (e.kind !== "toString" || index.type.kind === "string") return got;
        return core(index.type.kind === "f64" ? "NumberText" : "BooleanText", got);
      }
      const pad = provenPad(e, typedPadding);
      if (pad !== undefined) {
        return ordered(
          [pad.receiver, pad.fill],
          e.type,
          e.loc,
          ([value, fill]) =>
            `${value}.${pad.method === "padStart" ? "PadStart" : "PadEnd"}(${pad.target}, ${fill})`,
        );
      }
      if (
        (e.kind === "call" && typedPadding.has(e.callee)) ||
        (e.kind === "strIntrinsic" && (e.method === "padStart" || e.method === "padEnd"))
      )
        return fail("string padding without a bounded literal target", e.loc);
      if (e.kind === "closure" && typedPadding.has(e.fnName))
        return fail("a first-class padding wrapper", e.loc);
      switch (e.kind) {
        case "numLit":
          if (Number.isNaN(e.value)) return core("NaN");
          if (e.value === Infinity) return core("Infinity");
          if (e.value === -Infinity) return `(-${core("Infinity")})`;
          if (Object.is(e.value, -0)) return core("NegativeZero");
          needsNumber = true;
          return `sgNumber(${String(e.value)})`;
        case "boolLit":
          return String(e.value);
        case "strLit":
          return literalText(e.value);
        case "strConcat": {
          const operands = strictValueOperands(e)!;
          for (const part of operands)
            if (part.type.kind !== "string") fail("non-string concatenation operand", part.loc);
          // Coercions are explicit IR leaves. Snapshot each leaf in JS order,
          // then copy the immutable UTF-16 operands once instead of building
          // a heap string for every intermediate binary concatenation.
          return ordered(operands, e.type, e.loc, (names) => `(${names.join(" + ")})`);
        }
        case "strEq":
          return ordered(
            [e.left, e.right],
            e.type,
            e.loc,
            ([a, b]) => `(${a} ${e.negated ? "!=" : "=="} ${b})`,
          );
        case "strCmp":
          return ordered([e.left, e.right], e.type, e.loc, ([a, b]) => `(${a} ${e.op} ${b})`);
        case "jsonStringify":
          if (!boundedJSONScalar(e))
            return fail(
              "JSON.stringify outside bounded primitive values without a replacer",
              e.loc,
            );
          if (e.value.kind === "strLit" || e.value.kind === "numLit" || e.value.kind === "boolLit")
            return literalText(JSON.stringify(e.value.value));
          if (e.value.kind === "unitLit") return literalText("null");
          if (e.value.type.kind === "f64") return core("JSONNumber", expr(e.value));
          if (e.value.type.kind === "bool") return core("BooleanText", expr(e.value));
          return core("JSONQuote", expr(e.value));
        case "toString":
          if (e.operand.type.kind === "f64") return core("NumberText", expr(e.operand));
          if (e.operand.type.kind === "bool") return core("BooleanText", expr(e.operand));
          if (e.operand.type.kind === "union" && e.type.kind === "string") {
            const u = union(e.operand.type.unionId, e.loc);
            if (
              u.def.arms.every((arm) =>
                ["f64", "bool", "string", "undefinedT", "nullT"].includes(arm.kind),
              )
            ) {
              const arms = u.def.arms.map((arm, tag) => {
                const rendered =
                  arm.kind === "f64"
                    ? core("NumberText", "sgStr.Number")
                    : arm.kind === "bool"
                      ? core("BooleanText", "sgStr.Boolean")
                      : arm.kind === "string"
                        ? "sgStr.Text"
                        : literalText(arm.kind === "nullT" ? "null" : "undefined");
                return `case ${tag}: return ${rendered}`;
              });
              return `func() ${goType(e.type, e.loc)} { sgStr := ${expr(e.operand)}; switch sgStr.Tag { ${arms.join("; ")} }; panic("scriptgo: invalid string conversion tag") }()`;
            }
          }
          return fail(`string conversion of ${e.operand.type.kind}`, e.loc);
        case "strIntrinsic": {
          if (e.method === "repeat") {
            const repeat = boundedTextRepeat(e);
            if (repeat === undefined)
              return fail("String.repeat without a bounded count and UTF-16 output", e.loc);
            if (repeat.count === 1) return expr(repeat.receiver);
            if (repeat.count === 0)
              return `func() core.Text { _ = ${expr(repeat.receiver)}; return ${literalText("")} }()`;
            return `(${expr(repeat.receiver)}).Repeat(${repeat.count})`;
          }
          if (
            e.args.length === 0 &&
            e.receiver.type.kind === "string" &&
            ((e.method === "isWellFormed" && e.type.kind === "bool") ||
              (e.method === "toWellFormed" && e.type.kind === "string"))
          )
            return `(${expr(e.receiver)}).${e.method === "isWellFormed" ? "IsWellFormed" : "ToWellFormed"}()`;
          if (
            (e.method === "toUpperCase" || e.method === "toLowerCase") &&
            e.args.length === 0 &&
            e.receiver.type.kind === "string" &&
            e.type.kind === "string"
          ) {
            return `(${expr(e.receiver)}).${e.method === "toUpperCase" ? "ToUpperCase" : "ToLowerCase"}()`;
          }
          if (
            (e.method === "trim" || e.method === "trimStart" || e.method === "trimEnd") &&
            e.args.length === 0 &&
            e.receiver.type.kind === "string" &&
            e.type.kind === "string"
          ) {
            const method =
              e.method === "trim" ? "Trim" : e.method === "trimStart" ? "TrimStart" : "TrimEnd";
            return `(${expr(e.receiver)}).${method}()`;
          }
          if (e.method === "length" && !e.args.length) return `(${expr(e.receiver)}).Length()`;
          if ((e.method === "charAt" || e.method === "charCodeAt") && e.args.length <= 1) {
            const method = e.method === "charAt" ? "CharAt" : "CharCodeAt";
            if (!e.args.length) return `(${expr(e.receiver)}).${method}(0)`;
            return ordered(
              [e.receiver, ...e.args],
              e.type,
              e.loc,
              ([value, index]) => `${value}.${method}(${index})`,
            );
          }
          if (
            (e.method === "slice" || e.method === "substring") &&
            e.args.length <= 2 &&
            e.args.every((arg) => arg.type.kind === "f64")
          ) {
            const method = e.method === "slice" ? "Slice" : "Substring";
            return ordered(
              [e.receiver, ...e.args],
              e.type,
              e.loc,
              ([value, start, end]) =>
                `${value}.${method}(${start ?? "0"}, ${end ?? `${value}.Length()`})`,
            );
          }
          const lookup = textSearchHelpers.get(e.method);
          if (
            lookup !== undefined &&
            e.args.length <= 2 &&
            e.args[0]?.type.kind === "string" &&
            (e.args[1] === undefined || e.args[1].type.kind === "f64")
          ) {
            return ordered([e.receiver, ...e.args], e.type, e.loc, ([value, needle, position]) => {
              const fallback = e.method === "endsWith" ? `${value}.Length()` : "0";
              return `${value}.${lookup}(${needle}, ${position ?? fallback})`;
            });
          }
          return fail(`string method ${e.method}`, e.loc);
        }
        case "varRef":
          return suspendedValues.get(e.localId) ?? slot(e.localId, e.loc);
        case "incDec": {
          const binding = fn.locals.find((l) => l.id === e.localId);
          const global = (mod.globals ?? []).find((g) => g.id === e.localId);
          const target = binding ?? global;
          if (
            !target?.mutable ||
            target.tdz ||
            global?.initFlag !== undefined ||
            target.type.kind !== "f64" ||
            e.type.kind !== "f64" ||
            (e.op !== "+" && e.op !== "-")
          )
            return fail("increment/decrement outside an ordinary mutable number binding", e.loc);
          const into = slot(e.localId, e.loc);
          return `func() float64 { sgOld := ${into}; sgNew := sgOld ${e.op} 1; ${into} = sgNew; return ${e.prefix ? "sgNew" : "sgOld"} }()`;
        }
        case "assignExpr": {
          const binding = fn.locals.find((l) => l.id === e.localId);
          const global = (mod.globals ?? []).find((g) => g.id === e.localId);
          const target = binding ?? global;
          const kind = target?.type.kind;
          if (
            !target?.mutable ||
            target.tdz ||
            (global !== undefined && global.initFlag !== undefined) ||
            (kind !== "f64" && kind !== "bool" && kind !== "string") ||
            kind !== e.type.kind ||
            kind !== e.value.type.kind
          )
            return fail("assignment expression outside an ordinary mutable scalar binding", e.loc);
          // Save the right-hand result once and return exactly the stored value.
          // The surrounding ordered() snapshots earlier operand reads.
          const write = slot(e.localId, e.loc);
          return `func() ${goType(e.type, e.loc)} { sgAssigned := ${expr(e.value)}; ${write} = sgAssigned; return sgAssigned }()`;
        }
        case "call": {
          if (mapAdapters.sites.has(e))
            return fail("a typed map function adapter without a completion region", e.loc);
          if (nativeMaps.has(e.callee))
            return fail("native Array.map without a completion region", e.loc);
          const name = functions.get(e.callee) ?? fail(`callee ${e.callee}`, e.loc);
          if (declarations.get(e.callee)?.captures?.length)
            return fail("direct calls without a closure environment", e.loc);
          if (mayThrow.has(e.callee)) return fail("a throwing call nested in an expression", e.loc);
          if (rejectionHandlers.has(e.callee)) {
            const reason =
              immediateRejectionReason(e.args[0]) ??
              fail("a rejection without its exact immediate catcher", e.loc);
            return `${name}(${expr(reason)})`;
          }
          if (e.args.length < 2) return `${name}(${e.args.map(expr).join(", ")})`;
          return ordered(e.args, e.type, e.loc, (args) => `${name}(${args.join(", ")})`);
        }
        case "new": {
          const c = staticClass(e.className, e.loc);
          const ctorName = `%${e.className}.constructor`;
          const ctor =
            declarations.get(ctorName) ??
            fail(`class without a known constructor (${e.className})`, e.loc);
          const receiver = ctor.params[0]?.type;
          if (
            ctor.returnType.kind !== "void" ||
            receiver?.kind !== "object" ||
            receiver.className !== e.className ||
            ctor.params.length !== e.args.length + 1 ||
            mayThrow.has(ctorName) ||
            ctor.captures?.length
          )
            return fail(`non-plain constructor for ${e.className}`, e.loc);
          const name =
            functions.get(ctorName) ?? fail(`unknown constructor for ${e.className}`, e.loc);
          const newValue = (args: string[]) =>
            `func() *${c.name} { sgObject := &${c.name}{}; ${name}(${["sgObject", ...args].join(", ")}); return sgObject }()`;
          return e.args.length === 0 ? newValue([]) : ordered(e.args, e.type, e.loc, newValue);
        }
        case "newPromise": {
          const native = nativeExecutor(e);
          if (native === undefined || mayThrow.has(native.closure.fnName))
            return fail(
              "Promise construction outside a nonthrowing native resolve-only closure",
              e.loc,
            );
          // Evaluate the executor before invocation, then invoke at the
          // construction site; only subsequent reactions are queued.
          return `eventloop.${native.payload === "void" ? "NewVoid" : "New"}(&sgMicrotasks, ${expr(native.closure)})`;
        }
        case "intrinsic":
          if (e.name === "promise.race") return emitRace(e.args, e.type, e.loc);
          if (e.name === "promise.all") {
            const entries = e.args[0];
            if (
              e.type.kind !== "promise" ||
              e.args.length !== 1 ||
              entries?.kind !== "arrayLit" ||
              entries.spreads?.length ||
              entries.type.kind !== "array" ||
              entries.type.optionalElements ||
              entries.type.elem.kind !== "promise" ||
              entries.elems.length === 0
            )
              return fail("Promise.all outside a direct nonempty typed literal", e.loc);
            const inputKind = entries.type.elem.inner.kind;
            if (
              !entries.elems.every(
                (value) => value.type.kind === "promise" && value.type.inner.kind === inputKind,
              )
            )
              return fail("mixed Promise.all entries", e.loc);
            if (inputKind === "void" && e.type.inner.kind === "void")
              return ordered(
                entries.elems,
                e.type,
                e.loc,
                (values) => `eventloop.AllVoid(&sgMicrotasks, ${values.join(", ")})`,
              );
            if (!isPromiseArrayPayload(e.type.inner) || e.type.inner.elem.kind !== inputKind)
              return fail(
                "Promise.all outside typed scalar array results or unused void values",
                e.loc,
              );
            const elem = goType(e.type.inner.elem, e.loc);
            return ordered(
              entries.elems,
              e.type,
              e.loc,
              (values) =>
                `eventloop.AllCollect(&sgMicrotasks, core.ArrayFromDense[${elem}], ${values.join(", ")})`,
            );
          }
          if (
            e.name === "promise.resolve" &&
            e.type.kind === "promise" &&
            e.type.inner.kind === "void" &&
            e.args.length === 0
          ) {
            needsMicrotasks = true;
            return "eventloop.Resolve(&sgMicrotasks, struct{}{})";
          }
          if (
            e.name === "promise.resolve" &&
            e.type.kind === "promise" &&
            e.args.length === 1 &&
            e.args[0] !== undefined &&
            e.args[0].type.kind === e.type.inner.kind &&
            isPromiseScalar(e.args[0].type)
          ) {
            needsMicrotasks = true;
            return `eventloop.Resolve(&sgMicrotasks, ${expr(e.args[0])})`;
          }
          return fail(`expression intrinsic ${e.name}`, e.loc);
        case "regexIntrinsic": {
          const [subject] = e.args;
          const receiver = e.receiver;
          const test =
            receiver.type.kind === "regex" && receiver.kind === "regexLit"
              ? literalRegexTest(receiver.pattern, receiver.flags)
              : undefined;
          if (
            e.method !== "test" ||
            e.args.length !== 1 ||
            subject?.type.kind !== "string" ||
            e.type.kind !== "bool" ||
            test === undefined
          )
            return fail("RegExp.test outside an unflagged literal pattern", e.loc);
          const needle = literalText(test.text);
          if (test.start && test.end) return `(${expr(subject)} == ${needle})`;
          if (test.start) return `(${expr(subject)}).StartsWith(${needle}, 0)`;
          if (test.end)
            return ordered(
              [subject],
              e.type,
              e.loc,
              ([value]) => `${value}.EndsWith(${needle}, ${value}.Length())`,
            );
          return `(${expr(subject)}).Includes(${needle}, 0)`;
        }
        case "libCall": {
          const constructGraph = jsonGraph.constructs.get(e);
          if (constructGraph !== undefined)
            return core(constructGraph === "symbol" ? "JSONGraphSymbol" : "JSONGraphBigIntDecimal", expr(e.args[0]!));
          if (
            e.fn === "dyn.typeof" &&
            e.args.length === 1 &&
            e.args[0]?.type.kind === "dyn" &&
            e.type.kind === "string"
          )
            return core("DynamicTypeOf", expr(e.args[0]));
          if (
            e.fn === "str.localeCompare" &&
            e.args.length === 2 &&
            e.type.kind === "f64" &&
            e.args.every((arg) => arg.type.kind === "string")
          )
            return ordered(e.args, e.type, e.loc, (args) => core("LocaleCompare", ...args));
          if (e.fn === "str.replaceLiteral") {
            const [text, needle, replacement, all] = e.args;
            const textLimit = text === undefined ? undefined : boundedTextUnits(text);
            const replLimit = replacement === undefined ? undefined : boundedTextUnits(replacement);
            if (
              e.type.kind !== "string" ||
              e.args.length !== 4 ||
              text?.type.kind !== "string" ||
              needle?.type.kind !== "string" ||
              replacement?.type.kind !== "string" ||
              all?.kind !== "boolLit" ||
              all.value ||
              textLimit === undefined ||
              replLimit === undefined ||
              textLimit + Math.max(textLimit, 1) * replLimit > 1_048_576
            )
              return fail("String.replace outside the bounded literal-string lane", e.loc);
            if (text.kind === "strLit" && needle.kind === "strLit" && replacement.kind === "strLit")
              return literalText(text.value.replace(needle.value, replacement.value));
            return ordered(
              [text, needle, replacement],
              e.type,
              e.loc,
              ([receiver, search, subst]) => `${receiver}.ReplaceLiteral(${search}, ${subst})`,
            );
          }
          if (e.fn === "num.parseInt") {
            const [text, radix] = e.args;
            if (
              e.type.kind !== "f64" ||
              e.args.length !== 2 ||
              text?.type.kind !== "string" ||
              radix?.type.kind !== "f64"
            )
              return fail("a non-string or non-numeric radix parseInt argument", e.loc);
            return ordered(e.args, e.type, e.loc, (args) => core("ParseIntPrefix", ...args));
          }
          if (e.fn === "num.parseFloat") {
            const [text] = e.args;
            if (e.type.kind !== "f64" || e.args.length !== 1 || text?.type.kind !== "string")
              return fail("a non-string parseFloat argument", e.loc);
            return core("ParseFloatPrefix", expr(text));
          }
          if (e.fn === "string.fromCharCode" || e.fn === "string.fromCodePoint") {
            const codes = provenCharacterCodes(e);
            if (codes === undefined) {
              const source = denseCharacterCodeSource(e);
              if (source !== undefined) return core("FromDenseCharCodes", expr(source));
              return fail(
                "character codes outside a bounded numeric pack or proven valid code points",
                e.loc,
              );
            }
            if (codes.constant !== undefined) return literalText(codes.constant);
            return ordered(codes.values, e.type, e.loc, (args) => core(codes.helper, ...args));
          }
          if (e.fn === "fs.existsSync") {
            const path = e.args[0];
            if (e.type.kind !== "bool" || e.args.length !== 1 || path?.type.kind !== "string")
              return fail("a non-string file existence check", e.loc);
            needsFSRead = true;
            return `fsread.Exists(${expr(path)})`;
          }
          if (e.fn === "string.lastIndexOf" || e.fn === "string.lastIndexOfFrom") {
            const explicit = e.fn === "string.lastIndexOfFrom";
            if (
              e.args.length !== (explicit ? 3 : 2) ||
              e.type.kind !== "f64" ||
              e.args[0]?.type.kind !== "string" ||
              e.args[1]?.type.kind !== "string" ||
              (explicit && e.args[2]?.type.kind !== "f64")
            )
              return fail("a typed string lastIndexOf signature", e.loc);
            return ordered(
              e.args,
              e.type,
              e.loc,
              ([value, needle, position]) =>
                `${value}.LastIndexOf(${needle}, ${position ?? core("Infinity")})`,
            );
          }
          if (e.fn === "insp.f64") {
            const numeric = e.args[0];
            if (e.type.kind !== "string" || e.args.length !== 1 || numeric?.type.kind !== "f64")
              return fail("a typed number inspection signature", e.loc);
            return core("InspectNumberText", expr(numeric));
          }
          if (e.fn === "insp.dynS") {
            if (rejectionHandler?.reasonInspections.has(e))
              return core("InspectScalar", "sgRejectValue");
            const value = primitiveInspectorValue(e);
            if (value === undefined)
              return fail("dynamic inspection that is not proven scalar-only", e.loc);
            return core("InspectScalar", expr(value));
          }
          const path = pathLibraries.get(e.fn);
          if (path !== undefined) {
            if (
              e.args.length !== path.arity ||
              e.type.kind !== path.result ||
              e.args.some((arg) => arg.type.kind !== "string")
            )
              return fail(`typed signature for ${e.fn}`, e.loc);
            if (path.family === "pathwin32") needsWin32Path = true;
            else needsPosixPath = true;
            return ordered(
              e.args,
              e.type,
              e.loc,
              (args) => `${path.family}.${path.helper}(${args.join(", ")})`,
            );
          }
          if (e.fn === "path.join" || e.fn === "path.win32Join") {
            const win32 = e.fn === "path.win32Join";
            const family = win32 ? "pathwin32" : "pathposix";
            const pack = e.args[0];
            if (
              e.args.length !== 1 ||
              e.type.kind !== "string" ||
              pack?.kind !== "arrayLit" ||
              pack.spreads?.length ||
              pack.elems.some((arg) => arg.type.kind !== "string")
            )
              return fail(
                win32
                  ? "Win32 path.join outside a typed argument pack"
                  : "POSIX path.join outside a typed argument pack",
                e.loc,
              );
            if (win32) needsWin32Path = true;
            else needsPosixPath = true;
            return pack.elems.length === 0
              ? family + ".Join()"
              : ordered(pack.elems, e.type, e.loc, (args) => `${family}.Join(${args.join(", ")})`);
          }
          if (e.fn === "math.maxArr" || e.fn === "math.minArr") {
            if (!(numberSpreads ??= proveBoundedNumberSpreads(mod)).has(e))
              return fail("Math.min/max spread without a bounded dense numeric source", e.loc);
            return core(
              e.fn === "math.maxArr" ? "MaximumDenseNumbers" : "MinimumDenseNumbers",
              expr(e.args[0]!),
            );
          }
          const math = numericLibraries.get(e.fn);
          if (math !== undefined) {
            if (
              e.args.length !== math.arity ||
              e.type.kind !== math.result ||
              e.args.some((a) => a.type.kind !== "f64")
            )
              return fail(`numeric signature for ${e.fn}`, e.loc);
            return ordered(e.args, e.type, e.loc, (args) => core(math.helper, ...args));
          }
          if (e.fn === "timers.setTimeout") {
            const [callback, delay] = e.args;
            const actual =
              delay?.kind === "libCall" &&
              delay.fn === "timers.userDelay" &&
              delay.args.length === 2 &&
              delay.args[1]?.kind === "numLit" &&
              delay.args[1].value === 0
                ? delay.args[0]
                : delay;
            if (
              e.type.kind !== "void" ||
              e.args.length !== 2 ||
              callback?.kind !== "closure" ||
              callback.type.kind !== "func" ||
              callback.type.params.length !== 0 ||
              callback.type.ret.kind !== "void" ||
              actual?.kind !== "numLit" ||
              actual.type.kind !== "f64" ||
              (actual.value !== 0 && actual.value !== 1)
            )
              return fail(
                "setTimeout outside a discarded handle and a literal 0/1 ms void callback",
                e.loc,
              );
            needsTimers = true;
            needsMicrotasks = true;
            return `sgTimers.Schedule(${expr(callback)})`;
          }
          if (e.fn === "process.nextTick") {
            const callback = e.args[0];
            if (
              e.type.kind !== "void" ||
              e.args.length !== 1 ||
              callback?.kind !== "closure" ||
              callback.type.kind !== "func" ||
              callback.type.params.length !== 0 ||
              callback.type.ret.kind !== "void"
            )
              return fail(
                "nextTick outside a statically nonthrowing zero-argument callback",
                e.loc,
              );
            if (tickMode === undefined)
              return fail(
                "nextTick without an explicit .mts (ESM) or .cts (CommonJS) entry",
                e.loc,
              );
            needsTicks = true;
            needsMicrotasks = true;
            return `sgTicks.Enqueue(${expr(callback)})`;
          }
          if (e.fn === "timers.queueMicrotask") {
            const callback = e.args[0];
            if (
              e.type.kind !== "void" ||
              e.args.length !== 1 ||
              callback?.type.kind !== "func" ||
              callback.type.params.length !== 0 ||
              callback.type.ret.kind !== "void"
            )
              return fail("queueMicrotask outside a void zero-parameter callback", e.loc);
            needsMicrotasks = true;
            return `sgMicrotasks.Enqueue(${expr(callback)})`;
          }
          if (e.fn === "error.new" && e.type.kind === "object") {
            const error = standardErrorType(e.type.className);
            if (!error) return fail("a nonstandard error constructor", e.loc);
            if (e.args.length === 0) return core(`New${error}`);
            if (e.args.length === 1 && e.args[0]?.type.kind === "string")
              return core(`New${error}Message`, expr(e.args[0]));
            return fail("Error construction with a non-string message or options", e.loc);
          }
          return fail(`expression library call ${e.fn}`, e.loc);
        }
        case "upcast":
          if (
            e.type.kind === "object" &&
            e.value.type.kind === "object" &&
            (e.type.className === "%Error" || e.type.className === e.value.type.className) &&
            standardErrorType(e.type.className) &&
            standardErrorType(e.value.type.className)
          )
            return expr(e.value);
          return fail("expression upcast", e.loc);
        case "fieldGet": {
          if (standardErrorType(e.className)) {
            const name = new Map([
              ["name", "Name"],
              ["%namePresent", "HasName"],
              ["message", "Message"],
              ["%messagePresent", "HasMessage"],
            ]).get(e.field);
            if (name === undefined) return fail(`Error field ${e.field}`, e.loc);
            return `(${expr(e.obj)}).${name}()`;
          }
          const stored = staticClass(e.className, e.loc).shape.fields.find(
            (f) => f.name === e.field,
          );
          if (
            stored &&
            nativeClassMap(stored.type) &&
            (e.obj.type.kind !== "object" ||
              e.obj.type.className !== e.className ||
              !typeEquals(e.type, stored.type))
          )
            return fail("a native Map class field read with a different type", e.loc);
          return `(${expr(e.obj)}).${classField(e.className, e.field, e.loc)}`;
        }
        case "instanceOf":
          if (e.value.type.kind !== "object")
            return fail("an instanceof test outside plain classes", e.loc);
          staticClass(e.className, e.loc);
          if (e.value.type.className === e.className) return `(${expr(e.value)} != nil)`;
          return `func() bool { _ = ${expr(e.value)}; return false }()`;
        case "closure": {
          if (e.type.kind !== "func" || e.adapts) return fail("function identity adapters", e.loc);
          const name = functions.get(e.fnName) ?? fail(`closure target ${e.fnName}`, e.loc);
          if (mayThrow.has(e.fnName)) return fail("closure of a throwing function", e.loc);
          if (!e.captures.length) return name;
          const cellNames = e.captures.map((id, i) => {
            if (!boxed.has(id)) fail(`unboxed capture ${id}`, e.loc);
            return `sgCapture${i}`;
          });
          const cellParams = e.captures.map((id, i) => `${cellNames[i]} *${cellType(id, e.loc)}`);
          const paramNames = e.type.params.map((_, i) => `sgArg${i}`);
          const wrapperParams = e.type.params.map((t, i) => `${paramNames[i]} ${goType(t, e.loc)}`);
          const resultType = goType(e.type.ret, e.loc);
          const result = resultType ? ` ${resultType}` : "";
          const call = `${result ? "return " : ""}${name}(${[...cellNames, ...paramNames].join(", ")})`;
          return `func(${cellParams.join(", ")}) ${goType(e.type, e.loc)} { return func(${wrapperParams.join(", ")})${result} { ${call} } }(${e.captures.map((id) => local(id, e.loc)).join(", ")})`;
        }
        case "callValue": {
          if (checkedCallbacks?.uses.has(e))
            return fail(
              "a checked array callback without an explicit completion expression",
              e.loc,
            );
          const callee = immediateCatchCallee(e);
          if (callee !== undefined && rejectionHandlers.has(callee)) {
            const reason =
              immediateRejectionReason(e.args[0]) ??
              fail("a rejection without its exact immediate catcher", e.loc);
            return `${functions.get(callee)}(${expr(reason)})`;
          }
          if (e.receiver || e.untyped)
            return fail("calls with a receiver or untyped arguments", e.loc);
          if (!e.args.length) return `(${expr(e.callee)})()`;
          return ordered(
            [e.callee, ...e.args],
            e.type,
            e.loc,
            ([c, ...args]) => `${c}(${args.join(", ")})`,
          );
        }
        case "ternary": {
          // Ordinary reads and lowered for-of iterators both use this exact
          // conditional. Validate the state-1 proof rather than relying on
          // a synthetic function name.
          const guarded = isStateGuardedRead(e);
          if (guarded) validatedArrayRead++;
          try {
            return `func() ${goType(e.type, e.loc)} { if ${expr(e.cond)} { return ${expr(e.then)} }; return ${expr(e.else_)} }()`;
          } finally {
            if (guarded) validatedArrayRead--;
          }
        }
        case "seqExpr": {
          const type = goType(e.type, e.loc);
          if (
            !e.diverges &&
            !e.generatorDelegate &&
            e.type.kind === "promise" &&
            e.result.kind === "intrinsic" &&
            e.result.name === "promise.race" &&
            e.result.type.kind === "promise" &&
            e.result.type.inner.kind === e.type.inner.kind &&
            e.stmts.length === e.result.args.length
          ) {
            const args = e.result.args;
            const ids = new Set<string>();
            const values: IrExpr[] = [];
            for (const [i, item] of e.stmts.entries()) {
              const ref = args[i];
              if (
                item.kind !== "varDecl" ||
                item.init?.type.kind !== "promise" ||
                item.init.type.inner.kind !== e.type.inner.kind ||
                !item.localId.startsWith("%raceArg.") ||
                ids.has(item.localId) ||
                boxed.has(item.localId) ||
                ref?.kind !== "varRef" ||
                ref.localId !== item.localId
              )
                return fail(
                  "a Promise.race argument sequence outside the pinned typed shape",
                  e.loc,
                );
              ids.add(item.localId);
              values.push(item.init);
            }
            // Keep the argument temporaries and evaluate them left to
            // right before registering any reaction, including when an
            // initializer's own expression is effectful.
            const initializers = values.map(
              (value, i) =>
                `${slot((args[i] as Extract<IrExpr, { kind: "varRef" }>).localId, value.loc)} = ${expr(value)}`,
            );
            return `func() ${type} { ${initializers.join("; ")}; return ${emitRace(args, e.type, e.loc)} }()`;
          }
          if (
            e.type.kind === "promise" &&
            e.type.inner.kind === "void" &&
            !e.generatorDelegate &&
            !e.diverges &&
            e.result.kind === "intrinsic" &&
            e.result.name === "promise.resolve" &&
            e.result.type.kind === "promise" &&
            e.result.type.inner.kind === "void" &&
            e.result.args.length === 0 &&
            e.stmts.every(
              (stmt) =>
                (stmt.kind === "block" && stmt.body.length === 0 && !stmt.labels?.length) ||
                (stmt.kind === "exprStmt" &&
                  ((stmt.expr.kind === "call" && stmt.expr.type.kind === "void") ||
                    ["numLit", "boolLit", "strLit", "unitLit"].includes(stmt.expr.kind))),
            )
          ) {
            // Resolving a void argument still evaluates that argument
            // synchronously. Keep its vetted direct calls before Resolve,
            // while continuing to refuse a throwing nested expression.
            const before = e.stmts.flatMap((stmt) =>
              stmt.kind === "exprStmt" && stmt.expr.kind === "call" ? [expr(stmt.expr)] : [],
            );
            const resolved = expr(e.result);
            return before.length === 0
              ? resolved
              : `func() ${type} { ${before.join("; ")}; return ${resolved} }()`;
          }
          const [heldIndex] = e.stmts;
          if (
            e.type.kind === "bool" &&
            !e.generatorDelegate &&
            !e.diverges &&
            e.stmts.length === 1 &&
            heldIndex?.kind === "varDecl" &&
            heldIndex.localId.startsWith("%inIndex.") &&
            heldIndex.init?.type.kind === "f64" &&
            e.result.kind === "arrayHas" &&
            e.result.type.kind === "bool" &&
            e.result.arr.type.kind === "array" &&
            e.result.index.kind === "varRef" &&
            e.result.index.localId === heldIndex.localId
          ) {
            // 'index in array' evaluates its left operand first, unlike
            // an array access. Substitute only the pinned held-index form.
            return ordered(
              [heldIndex.init, e.result.arr],
              e.type,
              e.loc,
              ([index, array]) => `${array}.Has(${index})`,
            );
          }
          if (
            ["f64", "bool", "string"].includes(e.type.kind) &&
            e.result.type.kind === e.type.kind &&
            e.stmts.every(
              (s): s is Extract<IrStmt, { kind: "assign" }> =>
                s.kind === "assign" &&
                !s.initializes &&
                ["f64", "bool", "string"].includes(s.value.type.kind),
            )
          ) {
            // Expression operands cannot propagate a throwing completion
            // from the generated IIFE. expr() continues to reject them.
            const stores = e.stmts.map((s) => `${slot(s.localId, s.loc)} = ${expr(s.value)}; `);
            return `func() ${type} { ${stores.join("")}return ${expr(e.result)} }()`;
          }
          if (!type) return fail("void sequence", e.loc);
          const presence = straightSlots.projected.get(e.result);
          if (
            !e.diverges &&
            !e.generatorDelegate &&
            e.stmts.length === 1 &&
            heldIndex?.kind === "varDecl" &&
            heldIndex.localId.startsWith("%propertyRecv.") &&
            heldIndex.init !== null &&
            presence?.kind === "unionNarrow" &&
            presence.value.kind === "varRef" &&
            presence.value.localId === heldIndex.localId &&
            straightSlots.narrowReads.has(presence) &&
            typeEquals(e.type, presence.type)
          ) {
            // Evaluate the held receiver once, as in the typed IR. Only
            // the proved-impossible absent branch is omitted.
            return `func() ${type} { ${stmts(e.stmts, "").join("; ")}; return ${expr(presence)} }()`;
          }
          if (snapshotSequence(e) && !needsValueCompletion(e))
            return `func() ${type} { ${stmts(e.stmts, "").join("; ")}; return ${expr(e.result)} }()`;
          // At this stage only the upstream straight-line array literal
          // builder crosses the expression boundary.
          function builderStatements(body: readonly IrStmt[]): IrStmt[] {
            const flat: IrStmt[] = [];
            for (const s of body) {
              const branch = straightSlots.branches.get(s);
              if (branch !== undefined) flat.push(...builderStatements(branch));
              else if (
                ["varDecl", "arraySet", "arraySetLength", "arraySetUndefined"].includes(s.kind)
              )
                flat.push(s);
              else return fail("general sequence expressions", s.loc);
            }
            return flat;
          }
          if (!isBuilder(e.result)) return fail("general sequence expressions", e.loc);
          const builder = builderStatements(e.stmts);
          return `func() ${type} { ${stmts(builder, "").join("; ")}; return ${expr(e.result)} }()`;
        }
        case "arrayLit": {
          if (e.type.kind !== "array") return fail("non-array literal", e.loc);
          if (e.spreads?.length) {
            const direct = mapDrains.spreads.get(e);
            const only = direct?.length === 1 ? direct[0] : undefined;
            if (only && "drain" in only) return expr(only.drain);
            const parts = freshArraySpread(e, fn);
            if (parts === undefined)
              return fail("array spread outside a bounded fresh literal", e.loc);
            const type = goType(e.type, e.loc);
            const create = `core.NewArray[${goType(e.type.elem, e.loc)}]()`;
            const emit = (part: (typeof parts)[number]): string =>
              part.kind === "value"
                ? `sgArray.Set(sgArray.Length(), ${expr(part.expression)})`
                : part.kind === "denseRead"
                  ? `sgArray.Set(sgArray.Length(), (${expr(part.source)}).GetPresent(${part.index}))`
                  : `if ${expr(part.cond)} { ${part.yes.map(emit).join("; ")} } else { ${part.no.map(emit).join("; ")} }`;
            return `func() ${type} { sgArray := ${create}; ${parts.map(emit).join("; ")}; return sgArray }()`;
          }
          const type = goType(e.type, e.loc);
          const no = `core.NewArray[${goType(e.type.elem, e.loc)}]()`;
          if (!e.elems.length) return no;
          const initializers = e.elems.map((v, i) => `sgArray.Set(${i}, ${expr(v)})`).join("; ");
          return `func() ${type} { sgArray := ${no}; ${initializers}; return sgArray }()`;
        }
        case "mapNew": {
          if (e.type.kind !== "map") return fail("non-Map construction", e.loc);
          const type = goType(e.type, e.loc);
          const kind = collectionKeyKind(e.type.key, e.loc);
          const create = `core.New${kind}Map[${goType(e.type.value, e.loc)}]()`;
          if (!e.seed?.length) return create;
          const mapType = e.type;
          if (
            (mapType.value.kind === "record" ||
              nativeScalarArray(mapType.value) ||
              optionalScalarMapTag(mapType.value) !== undefined ||
              taggedMapType(mapType.value)) &&
            e.seed.some(
              ({ key, value }) =>
                !typeEquals(key.type, mapType.key) || !typeEquals(value.type, mapType.value),
            )
          )
            return fail("a Map reference seed with a different key or value type", e.loc);
          const sets = e.seed.map(
            ({ key, value }, i) =>
              `sgKey${i} := ${expr(key)}; sgValue${i} := ${expr(value)}; sgMap.Set(sgKey${i}, sgValue${i})`,
          );
          return `func() ${type} { sgMap := ${create}; ${sets.join("; ")}; return sgMap }()`;
        }
        case "setNew": {
          if (e.type.kind !== "set") return fail("non-Set construction", e.loc);
          const type = goType(e.type, e.loc);
          const keyKind = e.type.elem.kind;
          const family = collectionKeyKind(e.type.elem, e.loc);
          const create = core(`New${family}Set`);
          if (e.seed === undefined) return create;
          if (
            e.seed.kind !== "arrayLit" ||
            e.seed.spreads?.length ||
            e.seed.elems.some((item) => item.type.kind !== keyKind)
          ) {
            if (!(setSeeds ??= proveDenseSetSeeds(mod)).has(e))
              return fail("Set construction outside a proven dense scalar seed", e.loc);
            return core(`${family}SetFromDense`, expr(e.seed));
          }
          if (e.seed.elems.length === 0) return create;
          return ordered(e.seed.elems, e.type, e.loc, (keys) => {
            const add = keys.map((k) => `sgSet.Add(${k})`).join("; ");
            return `func() ${type} { sgSet := ${create}; ${add}; return sgSet }()`;
          });
        }
        case "mapIntrinsic":
        case "setIntrinsic": {
          if (
            e.kind === "mapIntrinsic" &&
            e.method === "set" &&
            e.receiver.type.kind === "map" &&
            (e.receiver.type.value.kind === "record" ||
              nativeScalarArray(e.receiver.type.value) ||
              optionalScalarMapTag(e.receiver.type.value) !== undefined ||
              taggedMapType(e.receiver.type.value)) &&
            (e.args.length !== 2 ||
              !typeEquals(e.args[0]!.type, e.receiver.type.key) ||
              !typeEquals(e.args[1]!.type, e.receiver.type.value))
          )
            return fail("a Map reference write with a different key or value type", e.loc);
          const method = new Map([
            ["set", "Set"],
            ["add", "Add"],
            ["has", "Has"],
            ["delete", "Delete"],
            ["size", "Size"],
            ["clear", "Clear"],
            ["iterEnter", "IterEnter"],
            ["iterExit", "IterExit"],
            ["iterStart", "IterStart"],
            ["iterCount", "IterCount"],
            ["iterLive", "IterLive"],
            ["iterKey", "IterKey"],
            ["iterValue", "IterValue"],
          ]).get(e.method);
          if (
            e.method === "get" &&
            e.kind === "mapIntrinsic" &&
            e.args.length === 1 &&
            e.type.kind === "union" &&
            e.receiver.type.kind === "map"
          ) {
            const u = union(e.type.unionId, e.loc);
            const valueKind = e.receiver.type.value.kind;
            const optional = optionalScalarMapTag(e.receiver.type.value);
            if (optional !== undefined) {
              if (
                !typeEquals(e.type, e.receiver.type.value) ||
                !typeEquals(e.args[0]!.type, e.receiver.type.key)
              )
                return fail("unexpected optional scalar Map.get result", e.loc);
              // Map.get flattens the stored undefined tag with a missing
              // key, while Has still observes whether a key was inserted.
              return ordered(
                [e.receiver, ...e.args],
                e.type,
                e.loc,
                ([m, key]) =>
                  `func() ${u.name} { if sgHit, sgPresent := ${m}.Get(${key}); sgPresent { return sgHit }; return ${u.name}{Tag: ${optional}} }()`,
              );
            }
            const hit = u.def.arms.findIndex((arm) => arm.kind === valueKind);
            const miss = u.def.arms.findIndex((arm) => arm.kind === "undefinedT");
            if (hit < 0 || miss < 0) return fail("unexpected Map.get result union", e.loc);
            const arm = u.def.arms[hit] ?? fail("unknown Map.get hit tag", e.loc);
            if (valueKind === "record" || nativeScalarArray(e.receiver.type.value)) {
              if (
                optionalPlainReferenceTag(u.def.arms) !== hit ||
                !typeEquals(arm, e.receiver.type.value) ||
                !typeEquals(e.args[0]!.type, e.receiver.type.key)
              )
                return fail("unexpected native reference Map.get result", e.loc);
              return ordered(
                [e.receiver, ...e.args],
                e.type,
                e.loc,
                ([m, key]) =>
                  `func() ${u.name} { if sgHit, sgPresent := ${m}.Get(${key}); sgPresent { return sgHit }; return nil }()`,
              );
            }
            const payload = unionField(arm) ?? fail("non-scalar Map.get payload", e.loc);
            return ordered(
              [e.receiver, ...e.args],
              e.type,
              e.loc,
              ([m, key]) =>
                `func() ${u.name} { if sgHit, sgPresent := ${m}.Get(${key}); sgPresent { return ${u.name}{Tag: ${hit}, ${payload}: sgHit} }; return ${u.name}{Tag: ${miss}} }()`,
            );
          }
          if (method === undefined)
            return fail(`iteration or collection method ${e.method}`, e.loc);
          if (!e.args.length) return `(${expr(e.receiver)}).${method}()`;
          return ordered(
            [e.receiver, ...e.args],
            e.type,
            e.loc,
            ([receiver, ...args]) => `${receiver}.${method}(${args.join(", ")})`,
          );
        }
        case "arrIntrinsic": {
          if (e.method === "reverse") {
            if (
              e.args.length !== 0 ||
              e.receiver.type.kind !== "array" ||
              e.type.kind !== "array" ||
              !["f64", "bool", "string"].includes(e.receiver.type.elem.kind) ||
              !typeEquals(e.receiver.type, e.type)
            )
              return fail("Array.reverse outside the native scalar array lane", e.loc);
            return `(${expr(e.receiver)}).Reverse()`;
          }
          if (e.method === "join") {
            if (sinks().joins.has(e))
              return ordered([e.receiver, e.args[0]!], e.type, e.loc, ([a, sep]) =>
                core("JoinBoundedNumberArray", a!, sep!),
              );

            const retained = retainedArrayJoin(e);
            if (retained)
              return core(retained.helper, expr(retained.receiver), expr(retained.separator));
            const mapJoin = mapArrays.joins.get(e);
            if (mapJoin !== undefined)
              return core(
                "JoinBoundedNumberArray",
                expr(mapJoin.receiver),
                expr(mapJoin.separator),
              );
            const liveJoin = boundedLiveJoins.get(e);
            if (liveJoin !== undefined)
              return core(
                "JoinBoundedTextArray",
                expr(liveJoin.receiver),
                expr(liveJoin.separator),
              );
            const fresh = freshJoin(e);
            if (fresh !== undefined)
              return core(fresh.helper, expr(fresh.receiver), expr(fresh.separator));
            const join = boundedScalarJoin(e);
            if (join === undefined)
              return fail(
                "Array.join without a bounded scalar receiver and literal separator",
                e.loc,
              );
            const constants = join.parts.map((p) =>
              p === null
                ? ""
                : p.kind === "strLit" || p.kind === "numLit" || p.kind === "boolLit"
                  ? String(p.value)
                  : undefined,
            );
            if (constants.every((p) => p !== undefined)) {
              return literalText(constants.join(join.separator.value));
            }
            return ordered(
              join.parts.filter((p) => p !== null),
              e.type,
              e.loc,
              (operands) => {
                let next = 0;
                const parts = join.parts.map((p) => {
                  if (p === null) return literalText("");
                  const operand = operands[next++]!;
                  if (p.type.kind === "f64") return core("NumberText", operand);
                  if (p.type.kind === "bool") return core("BooleanText", operand);
                  return operand;
                });
                return core("JoinText", expr(join.separator), ...parts);
              },
            );
          }
          if (e.method === "push") {
            if (!boundedPush(e))
              return fail(
                fn.name.startsWith("%arr.fromLen.")
                  ? "Array.from without a bounded finite length and typed scalar mapper"
                  : "Array.push without a bounded fresh scalar receiver",
                e.loc,
              );
            return ordered(
              [e.receiver, ...e.args],
              e.type,
              e.loc,
              ([array, ...args]) => `${array}.PushBounded(${args.join(", ")})`,
            );
          }
          if (
            e.method === "pop" &&
            e.args.length === 0 &&
            e.receiver.type.kind === "array" &&
            e.type.kind === "union"
          ) {
            if (mod.prototypeOverrideArrayKinds?.length)
              return fail("Array.pop with possible indexed prototype overrides", e.loc);
            const u = union(e.type.unionId, e.loc);
            const element = e.receiver.type.elem;
            const live = u.def.arms.findIndex((arm) => typeEquals(arm, element));
            if (
              u.def.discriminant ||
              u.def.arms.length !== 2 ||
              live < 0 ||
              u.def.arms[1 - live]?.kind !== "undefinedT"
            )
              return fail("Array.pop outside a supported optional slot", e.loc);
            if (optionalPlainReferenceTag(u.def.arms) === live)
              return `func() ${u.name} { value, _ := (${expr(e.receiver)}).PopTyped(); return ${u.name}(value) }()`;
            const value = unionField(element);
            if (value === undefined)
              return fail("Array.pop outside a scalar or typed reference slot", e.loc);
            return `func() ${u.name} { value, ok := (${expr(e.receiver)}).PopTyped(); if !ok { return ${u.name}{Tag: ${1 - live}} }; return ${u.name}{Tag: ${live}, ${value}: value} }()`;
          }
          if (e.method === "length" && e.args.length === 0) return `(${expr(e.receiver)}).Length()`;
          const needle = e.args[0];
          if (
            e.method === "nextPresent" &&
            e.args.length === 1 &&
            e.receiver.type.kind === "array" &&
            needle?.type.kind === "f64" &&
            e.type.kind === "f64"
          ) {
            return ordered(
              [e.receiver, needle],
              e.type,
              e.loc,
              ([array, start]) => `${array}.NextPresent(${start})`,
            );
          }
          if (
            (e.method === "indexOf" || e.method === "includes") &&
            e.args.length === 1 &&
            needle !== undefined &&
            e.receiver.type.kind === "array" &&
            ["f64", "bool", "string", "record", "array"].includes(e.receiver.type.elem.kind) &&
            goType(e.receiver.type.elem, e.loc) === goType(needle.type, needle.loc) &&
            e.type.kind === (e.method === "indexOf" ? "f64" : "bool")
          ) {
            const helper = e.method === "indexOf" ? "ArrayIndexOf" : "ArrayIncludes";
            return ordered([e.receiver, needle], e.type, e.loc, (args) => core(helper, ...args));
          }
          return fail(`array method ${e.method}`, e.loc);
        }
        case "arrayHas":
        case "arrayState": {
          if (
            e.arr.type.kind !== "array" ||
            e.index.type.kind !== "f64" ||
            e.type.kind !== (e.kind === "arrayHas" ? "bool" : "f64")
          )
            return fail("an array state query with incompatible operands", e.loc);
          // Probing an absent/hole/noncanonical slot cannot trap. Only
          // the subsequent present-slot load requires an IR witness.
          const method = e.kind === "arrayHas" ? "Has" : "State";
          return ordered([e.arr, e.index], e.type, e.loc, ([a, i]) => `${a}.${method}(${i})`);
        }
        case "arrayGet":
          if (
            validatedArrayRead === 0 &&
            !straightSlots.directReads.has(e) &&
            !cachedHof().reads.has(e) &&
            !(denseReads ??= proveDenseArrayReads(
              mod,
              (closedMaps ??= proveClosedScalarMaps(
                mod,
                straightSlots.hofSources,
                sortArrayLengthView,
              )).resultLimits,
              isEagerDenseArray,
              sortKeepsDensity,
            )).has(e) &&
            !(closedMaps ??= proveClosedScalarMaps(
              mod,
              straightSlots.hofSources,
              sortArrayLengthView,
            )).reads.has(e) &&
            !(monotoneGrowth ??= proveMonotoneArrayGrowth(mod)).reads.has(e) &&
            !(stateReads ??= proveImmediateArrayStateReads(mod)).has(e) &&
            !slots().cursorReads.has(e) &&
            !(forEachReads ??= proveDenseForEach(mod, (call) =>
              (closedMaps ??= proveClosedScalarMaps(
                mod,
                straightSlots.hofSources,
                sortArrayLengthView,
              )).sharedScalarCursorCalls.has(call),
            )).has(e)
          )
            return fail("an array read without a state-1 or dense cursor proof", e.loc);
          return ordered([e.arr, e.index], e.type, e.loc, ([a, i]) => `${a}.GetPresent(${i})`);
        case "unionRetype": {
          if (
            e.value.type.kind !== "union" ||
            e.value.type.unionId !== e.fromId ||
            e.type.kind !== "union" ||
            e.type.unionId !== e.unionId
          )
            return fail("mismatched union retype", e.loc);
          const from = union(e.fromId, e.loc);
          const dest = union(e.unionId, e.loc);
          if (jsonGraph.union.has(from.def.id) || jsonGraph.union.has(dest.def.id)) {
            if (!jsonGraph.union.has(from.def.id) || !jsonGraph.union.has(dest.def.id) ||
                e.tags.length!==from.def.arms.length || from.def.arms.some((arm,i)=>
                  !dest.def.arms[e.tags[i]!] || !typeEquals(arm,dest.def.arms[e.tags[i]!]!)))
              return fail("unsupported mixed JSON graph union projection",e.loc);
            return expr(e.value);
          }
          if (
            taggedRecords.unions.has(from.def.id) ||
            taggedRecords.unions.has(dest.def.id) ||
            nullableNativeHandleTag(from.def.arms) !== undefined ||
            nullableNativeHandleTag(dest.def.arms) !== undefined ||
            e.tags.length !== from.def.arms.length ||
            from.def.arms.some(
              (arm, i) =>
                dest.def.arms[e.tags[i]!] === undefined ||
                !typeEquals(arm, dest.def.arms[e.tags[i]!]!),
            )
          )
            return fail("non-scalar union retype", e.loc);
          const arms = from.def.arms.map((arm, i) => {
            const field = unionField(arm);
            const payload = field === undefined ? "" : `, ${field}: sgOld.${field}`;
            return `case ${i}: return ${dest.name}{Tag:${e.tags[i]}${payload}}`;
          });
          return `func() ${dest.name} { sgOld := ${expr(e.value)}; switch sgOld.Tag { ${arms.join("; ")} }; panic("scriptgo: invalid retag source") }()`;
        }
        case "unionWrap": {
          const u = union(e.unionId, e.loc);
          const arm = u.def.arms[e.tag] ?? fail("unknown union tag", e.loc);
          if (jsonGraph.union.has(e.unionId)) {
            if (!typeEquals(e.value.type,arm)) return fail("mismatched JSON graph arm",e.loc);
            return graphBox(e.value);
          }
          const tagged = taggedRecords.unions.get(e.unionId);
          if (tagged !== undefined) {
            if (!taggedRecordPayload(tagged, e.tag, e.value, arm))
              return fail("a tagged record without an exact literal discriminant", e.loc);
            return `${u.name}{Tag:${e.tag}, Arm${e.tag}: ${expr(e.value)}}`;
          }
          const promiseTag = nullableNativeHandleTag(u.def.arms);
          if (promiseTag !== undefined) {
            if (!typeEquals(e.value.type, arm))
              return fail("wrong optional native handle payload", e.loc);
            if (e.tag === promiseTag) return `${u.name}(${expr(e.value)})`;
            if (e.value.kind === "unitLit" && e.value.unit === "undefined") return `${u.name}(nil)`;
            return fail("nonliteral optional native handle absence", e.loc);
          }
          const slot = unionField(arm);
          if (e.value.type.kind !== arm.kind) return fail("wrong union payload type", e.loc);
          if (slot === undefined && e.value.kind !== "unitLit")
            return fail("a nonliteral unit payload", e.loc);
          const payload = slot === undefined ? "" : `, ${slot}: ${expr(e.value)}`;
          return `${u.name}{Tag: ${e.tag}${payload}}`;
        }
        case "unionNarrow": {
          const u = union(e.unionId, e.loc);
          const arm = u.def.arms[e.tag] ?? fail("unknown union tag", e.loc);
          if (jsonGraph.union.has(e.unionId)) {
            if (!typeEquals(e.type,arm)) return fail("mismatched JSON graph narrowed arm",e.loc);
            const map = new Map([["record",".ObjectValue()"],["array",".ArrayValue()"],
              ["string",".TextValue()"],["bool",".BooleanValue()"],["f64",".Number"],
              ["symbol",""],["bigint",""]]);
            const slot = map.get(arm.kind) ?? fail("unit JSON graph narrowing",e.loc);
            const t = goType(arm,e.loc), tag = graphTag(arm,e.loc);
            return `func() ${t} { v := ${expr(e.value)}; if v.Kind != core.JSONGraph${tag}Kind { panic("scriptgo: invalid JSON graph narrowing") }; return v${slot} }()`;
          }
          if (taggedRecords.unions.has(e.unionId)) {
            if (!guardedReferences.reads.has(e))
              return fail("a tagged record read without a stable discriminator guard", e.loc);
            return `(${expr(e.value)}).Arm${e.tag}`;
          }
          const promiseTag = optionalNativePromiseTag(u.def.arms);
          if (
            promiseTag !== undefined &&
            e.tag === promiseTag &&
            arm.kind === "promise" &&
            isPromiseScalar(arm.inner) &&
            typeEquals(e.type, arm) &&
            e.value.type.kind === "union" &&
            e.value.type.unionId === e.unionId
          )
            return `func() ${goType(arm, e.loc)} { sgPromise := ${expr(e.value)}; if sgPromise == nil { panic("scriptgo: invalid optional promise narrowing") }; return sgPromise }()`;
          if (optionalPlainReferenceTag(u.def.arms) === e.tag) {
            if (!guardedReferences.reads.has(e) && !straightSlots.narrowReads.has(e))
              return fail(`optional ${arm.kind} narrowing without a stable presence guard`, e.loc);
            return expr(e.value);
          }
          if (nullableNativeHandleTag(u.def.arms) !== undefined)
            return fail("standalone optional native handle narrowing", e.loc);
          const slot = unionField(arm) ?? fail("standalone undefined or null", e.loc);
          return `func() ${goType(e.type, e.loc)} { sgUnion := ${expr(e.value)}; if sgUnion.Tag != ${e.tag} { panic("scriptgo: invalid union narrowing") }; return sgUnion.${slot} }()`;
        }
        case "unionDisc": {
          const u = union(e.unionId, e.loc);
          const tagged = taggedRecords.unions.get(e.unionId);
          if (
            !tagged ||
            e.field !== tagged.field ||
            e.type.kind !== "string" ||
            e.value.type.kind !== "union" ||
            e.value.type.unionId !== e.unionId
          )
            return fail("a discriminator read outside a closed tagged record union", e.loc);
          const zero = literalText(tagged.tags[0]),
            one = literalText(tagged.tags[1]);
          return `func() ${goType(e.type, e.loc)} { sgDisc := ${expr(e.value)}; if sgDisc.Tag == 0 { return ${zero} }; return ${one} }()`;
        }
        case "unionEq": {
          const u = union(e.unionId, e.loc);
          if (jsonGraph.union.has(e.unionId))
            return fail("equality outside the checked JSON graph operations", e.loc);
          if (taggedRecords.unions.has(e.unionId))
            return fail("equality of tagged record values", e.loc);
          if (
            e.type.kind !== "bool" ||
            e.left.type.kind !== "union" ||
            e.right.type.kind !== "union" ||
            e.left.type.unionId !== e.unionId ||
            e.right.type.unionId !== e.unionId
          )
            return fail("mismatched tagged union equality operands", e.loc);
          if (optionalPlainReferenceTag(u.def.arms) !== undefined)
            return ordered(
              [e.left, e.right],
              e.type,
              e.loc,
              ([a, b]) => `(${a} ${e.negated ? "!=" : "=="} ${b})`,
            );
          if (nullableNativeHandleTag(u.def.arms) !== undefined)
            return fail("general optional native handle identity", e.loc);
          const helper = u.name + (e.sameValue ? "SameValue" : "Equals");
          if (!unionEquality.has(helper)) {
            // Share each shape/mode's compare rather than growing emitted
            // code with each source occurrence.
            const checks = u.def.arms.map((arm, tag) => {
              const f = unionField(arm);
              const same =
                f === undefined
                  ? "true"
                  : f === "Number" && e.sameValue
                    ? core("NumberSameValue", "a.Number", "b.Number")
                    : `a.${f} == b.${f}`;
              return `case ${tag}: return ${same}`;
            });
            unionEquality.set(
              helper,
              `func ${helper}(a, b ${u.name}) bool { if a.Tag != b.Tag { return false }; switch a.Tag { ${checks.join("; ")} }; panic("scriptgo: invalid union tag") }`,
            );
          }
          return ordered(
            [e.left, e.right],
            e.type,
            e.loc,
            ([a, b]) => `${e.negated ? "!" : ""}${helper}(${a}, ${b})`,
          );
        }
        case "unionIsTag": {
          const u = union(e.unionId, e.loc);
          if (!u.def.arms[e.tag]) return fail("unknown union tag", e.loc);
          if (jsonGraph.union.has(e.unionId)) {
            const tag = graphTag(u.def.arms[e.tag]!,e.loc);
            return `((${expr(e.value)}).Kind ${e.negated ? "!=" : "=="} core.JSONGraph${tag}Kind)`;
          }
          const promiseTag = nullableNativeHandleTag(u.def.arms);
          if (promiseTag !== undefined) {
            const nonNil = (e.tag === promiseTag) !== Boolean(e.negated);
            return `(${expr(e.value)} ${nonNil ? "!=" : "=="} nil)`;
          }
          return `((${expr(e.value)}).Tag ${e.negated ? "!=" : "=="} ${e.tag})`;
        }
        case "dynFrom":
          if (e.value.kind === "unitLit")
            return core(e.value.unit === "null" ? "Null" : "Undefined");
          if (e.value.type.kind === "f64") return core("Number", expr(e.value));
          if (e.value.type.kind === "bool") return core("Boolean", expr(e.value));
          if (e.value.type.kind === "string") return core("TextValue", expr(e.value));
          if (e.value.type.kind === "object" && standardErrorType(e.value.type.className))
            return core("ErrorValue", expr(e.value));
          if (e.value.type.kind === "union") {
            const u = union(e.value.type.unionId, e.loc);
            if (
              u.def.discriminant ||
              !u.def.arms.every((arm) =>
                ["f64", "bool", "string", "nullT", "undefinedT"].includes(arm.kind),
              )
            )
              return fail("dynamic boxing of a non-scalar union", e.loc);
            const arms = u.def.arms.map((arm, tag) => {
              const field = unionField(arm);
              const box =
                arm.kind === "f64"
                  ? "Number"
                  : arm.kind === "bool"
                    ? "Boolean"
                    : arm.kind === "string"
                      ? "TextValue"
                      : arm.kind === "nullT"
                        ? "Null"
                        : "Undefined";
              return `case ${tag}: return ${core(box, ...(field === undefined ? [] : [`v.${field}`]))}`;
            });
            return `func() core.Val { v := ${expr(e.value)}; switch v.Tag { ${arms.join("; ")} }; panic("scriptgo: invalid scalar union tag") }()`;
          }
          return fail(`dynamic value from ${e.value.type.kind}`, e.loc);
        case "dynTest": {
          const tested = scalarTest(expr(e.value), e.test, e.loc);
          return e.negated ? `(!${tested})` : tested;
        }
        case "dynScalarEq": {
          const compare = ordered([e.left, e.right], e.type, e.loc, (args) =>
            core("ScalarEqual", ...args),
          );
          return e.negated ? `(!${compare})` : compare;
        }
        case "caughtToDyn":
          return `(${expr(e.value)}).Value`;
        case "caughtTest": {
          const v = expr(e.value);
          let tested: string;
          const kind =
            e.test === "instanceof" && e.className !== undefined
              ? standardErrorType(e.className)
              : undefined;
          if (kind !== undefined) {
            tested = core("IsCaughtError", v, `core.ErrorClass${kind}`);
          } else {
            tested =
              e.test === "dynamic" ? `(${v}).Dynamic` : scalarTest(`(${v}).Value`, e.test, e.loc);
          }
          return e.negated ? `(!${tested})` : tested;
        }
        case "caughtNarrow": {
          const name =
            e.type.kind === "f64"
              ? "NarrowNumber"
              : e.type.kind === "bool"
                ? "NarrowBoolean"
                : e.type.kind === "string"
                  ? "NarrowText"
                  : e.type.kind === "object" && standardErrorType(e.type.className) !== undefined
                    ? "NarrowError"
                    : fail(`caught payload ${e.type.kind}`, e.loc);
          return `(${expr(e.value)}).Value.${name}()`;
        }
        case "recordLit": {
          if (e.type.kind !== "record" || e.nullProto)
            return fail("non-scalar record literal", e.loc);
          const shapeId = e.type.shapeId;
          const indexed = jsonGraph.record.get(shapeId);
          if (indexed !== undefined) {
            if (e.fields.some((f)=>!f.overflow || f.name === "__proto__" ||
              f.value.type.kind !== "union" || f.value.type.unionId !== indexed.recursive))
              return fail("unsupported recursive JSON record literal field",e.loc);
            const entries = e.fields.map((f)=>`o.Put(${literalText(f.name)}, ${expr(f.value)})`);
            const factory = core("NewJSONGraphObject");
            return `func() *core.JSONGraphObject { o := ${factory}; ${entries.join("; ")}; return o }()`;
          }
          const r = record(shapeId, e.loc);
          if (
            r.shape.fields.some(
              (member) =>
                nativeScalarSet(member.type) && !e.fields.some((f) => f.name === member.name),
            )
          )
            return fail("a missing required native Set field", e.loc);
          if (
            r.shape.fields.some(
              (member) =>
                member.type.kind === "record" && !e.fields.some((f) => f.name === member.name),
            )
          )
            return fail("a missing required native record field", e.loc);
          const stores = e.fields.map((f) => {
            if (f.overflow) return fail("record overflow fields", e.loc);
            const goField = field(shapeId, f.name, e.loc);
            const member = r.shape.fields.find((item) => item.name === f.name)!;
            const callback = callbackFieldUnion(member.type);
            if (nativeScalarSet(member.type) && !typeEquals(f.value.type, member.type))
              return fail("a native Set field initializer with a different type", f.value.loc);
            if (member.type.kind === "record" && !typeEquals(f.value.type, member.type))
              return fail("a native record field initializer with a different type", f.value.loc);
            if (f.value.kind === "fieldAbsent") {
              const absent = jsonAbsentTag(shapeId, member.type);
              if (absent !== undefined && member.type.kind === "union" && f.value.unionId === member.type.unionId)
                return `sgValue.${goField} = ${goType(member.type, e.loc)}{Tag:${absent}}; sgValue.${goField}Present = false`;
              if (callback === undefined || f.value.unionId !== callback)
                return fail("absence on an unsupported record field", e.loc);
              return `sgValue.${goField} = nil; sgValue.${goField}Present = false`;
            }
            const store = `sgValue.${goField} = ${expr(f.value)}`;
            return callback === undefined && jsonAbsentTag(shapeId, member.type) === undefined
              ? store : `${store}; sgValue.${goField}Present = true`;
          });
          return `func() *${r.name} { sgValue := &${r.name}{}; ${stores.join("; ")}; return sgValue }()`;
        }
        case "recordOvfKeys":
          if (jsonGraph.record.has(e.shapeId) && e.obj.type.kind === "record" &&
              e.obj.type.shapeId === e.shapeId && e.type.kind === "array" && e.type.elem.kind === "string")
            return `(${expr(e.obj)}).Keys()`;
          return fail("overflow keys outside a checked JSON index record",e.loc);
        case "recordHas": {
          const r = record(e.shapeId, e.loc);
          const member = r.shape.fields.find((item) => item.name === e.field);
          if (
            member === undefined ||
            (callbackFieldUnion(member.type) === undefined && jsonAbsentTag(e.shapeId, member.type) === undefined) ||
            e.obj.type.kind !== "record" ||
            e.obj.type.shapeId !== e.shapeId ||
            e.type.kind !== "bool"
          )
            return fail("a presence query outside a native optional callback field", e.loc);
          return `(${expr(e.obj)}).${field(e.shapeId, e.field, e.loc)}Present`;
        }
        case "recordGet": {
          const r = record(e.shapeId, e.loc);
          const member = r.shape.fields.find((f) => f.name === e.field);
          if (
            member !== undefined &&
            nativeScalarSet(member.type) &&
            (e.obj.type.kind !== "record" ||
              e.obj.type.shapeId !== e.shapeId ||
              !typeEquals(e.type, member.type))
          )
            return fail("a native Set field read with a different type", e.loc);
          return `(${expr(e.obj)}).${field(e.shapeId, e.field, e.loc)}`;
        }
        case "bin": {
          const op = e.op === "===" ? "==" : e.op === "!==" ? "!=" : e.op;
          const binary = (finish: (names: string[]) => string) =>
            ordered([e.left, e.right], e.type, e.loc, finish);
          const equality = op === "==" || op === "!=";
          if (e.left.type.kind === "bool" && e.right.type.kind === "bool" && equality)
            return binary(([a, b]) => `(${a} ${op} ${b})`);
          if (
            e.left.type.kind === "record" &&
            e.right.type.kind === "record" &&
            e.left.type.shapeId === e.right.type.shapeId &&
            equality
          )
            return binary(([a, b]) => `(${a} ${op} ${b})`);
          if (
            e.left.type.kind === "object" &&
            e.right.type.kind === "object" &&
            e.left.type.className === e.right.type.className &&
            equality
          )
            return binary(([a, b]) => `(${a} ${op} ${b})`);
          if (equality && nativeScalarSet(e.left.type) && typeEquals(e.left.type, e.right.type))
            return binary(([a, b]) => `(${a} ${op} ${b})`);
          if (
            equality &&
            e.type.kind === "bool" &&
            e.left.type.kind === "array" &&
            typeEquals(e.left.type, e.right.type)
          )
            return binary(([a, b]) => `(${a} ${op} ${b})`);
          if (
            equality &&
            e.type.kind === "bool" &&
            e.left.type.kind === "map" &&
            typeEquals(e.left.type, e.right.type)
          )
            return binary(([a, b]) => `(${a} ${op} ${b})`);
          if (e.left.type.kind !== "f64" || e.right.type.kind !== "f64")
            return fail("non-number binary operands", e.loc);
          if (!materializedOperands && e.type.kind === "f64" && bitOperations.has(op)) {
            const fused = pureBitTree(e);
            if (fused !== undefined) return fused;
          }
          const helper = numberHelpers.get(op);
          if (e.type.kind === "f64" && helper !== undefined)
            return binary((args) => core(helper, ...args));
          if (e.type.kind === "f64" && ["+", "-", "*", "/"].includes(op))
            return binary(([a, b]) => `float64(${a} ${op} ${b})`);
          if (e.type.kind === "bool" && ["<", "<=", ">", ">=", "==", "!="].includes(op))
            return binary(([a, b]) => `(${a} ${op} ${b})`);
          return fail(`numeric operator ${e.op}`, e.loc);
        }
        case "unary":
          if (e.op === "-" && e.operand.type.kind === "f64") return `(-${expr(e.operand)})`;
          if (e.op === "~" && e.operand.type.kind === "f64") {
            const fused = pureBitTree(e);
            return fused ?? core("BitNot", expr(e.operand));
          }
          if (e.op === "!" && e.operand.type.kind === "bool") return `(!${expr(e.operand)})`;
          return fail(`unary operator ${e.op} on ${e.operand.type.kind}`, e.loc);
        case "chainRecv": {
          const active = scalarChains.get(e.id);
          if (active === undefined || active.kind !== e.type.kind)
            return fail("an unmatched scalar optional-chain receiver", e.loc);
          return active.code;
        }
        case "optChain": {
          if (
            e.receiver.type.kind !== "union" ||
            e.type.kind !== "union" ||
            e.body.type.kind !== "union" ||
            e.body.type.unionId !== e.type.unionId ||
            scalarChains.has(e.id)
          )
            return fail("optional chaining outside a scalar optional union", e.loc);
          const source = union(e.receiver.type.unionId, e.loc);
          const result = union(e.type.unionId, e.loc);
          const recordTag = optionalRecordTag(source.def.arms);
          if (recordTag !== undefined) {
            const shape = source.def.arms[recordTag];
            const projected = e.body;
            const miss = result.def.arms.findIndex((arm) => arm.kind === "undefinedT");
            if (
              shape?.kind !== "record" ||
              result.def.arms.length !== 2 ||
              miss < 0 ||
              projected.kind !== "unionWrap" ||
              projected.unionId !== e.type.unionId ||
              projected.tag !== 1 - miss ||
              projected.value.kind !== "recordGet" ||
              projected.value.shapeId !== shape.shapeId ||
              projected.value.obj.kind !== "chainRecv" ||
              projected.value.obj.id !== e.id ||
              !typeEquals(projected.value.obj.type, shape)
            )
              return fail("optional record chaining outside a plain scalar field", e.loc);
            const fieldRead = projected.value;
            const stored = record(shape.shapeId, e.loc).shape.fields.find(
              (f) => f.name === fieldRead.field,
            );
            const arm = result.def.arms[projected.tag]!;
            const payload = unionField(arm);
            if (
              stored === undefined ||
              payload === undefined ||
              !typeEquals(arm, fieldRead.type) ||
              !typeEquals(stored.type, fieldRead.type)
            )
              return fail("optional record chaining with a different field type", e.loc);
            const goField = field(shape.shapeId, fieldRead.field, e.loc);
            return `func() ${result.name} { sgChain := ${expr(e.receiver)}; if sgChain == nil { return ${result.name}{Tag:${miss}} }; return ${result.name}{Tag:${projected.tag}, ${payload}: sgChain.${goField}} }()`;
          }
          const arrayTag = optionalArrayTag(source.def.arms);
          if (arrayTag !== undefined) {
            const shape = source.def.arms[arrayTag]!;
            const wrapped = e.body;
            const miss = result.def.arms.findIndex((arm) => arm.kind === "undefinedT");
            if (
              result.def.arms.length !== 2 ||
              miss < 0 ||
              result.def.arms[1 - miss]?.kind !== "f64" ||
              wrapped.kind !== "unionWrap" ||
              wrapped.unionId !== e.type.unionId ||
              wrapped.tag !== 1 - miss ||
              wrapped.value.kind !== "arrIntrinsic" ||
              wrapped.value.method !== "length" ||
              wrapped.value.args.length !== 0 ||
              wrapped.value.type.kind !== "f64" ||
              wrapped.value.receiver.kind !== "chainRecv" ||
              wrapped.value.receiver.id !== e.id ||
              !typeEquals(wrapped.value.receiver.type, shape)
            )
              return fail("optional array chaining outside a direct length read", e.loc);
            return `func() ${result.name} { sgChain := ${expr(e.receiver)}; if sgChain == nil { return ${result.name}{Tag:${miss}} }; return ${result.name}{Tag:${wrapped.tag}, Number: sgChain.Length()} }()`;
          }
          const callbackTag = optionalVoidCallbackTag(source.def.arms);
          if (callbackTag !== undefined) {
            const callback = source.def.arms[callbackTag];
            if (
              callback?.kind !== "func" ||
              optionalVoidPromiseTag(result.def.arms) === undefined ||
              e.body.kind !== "callValue" ||
              e.body.receiver ||
              e.body.untyped ||
              e.body.callee.kind !== "chainRecv" ||
              e.body.callee.id !== e.id ||
              !typeEquals(e.body.callee.type, callback) ||
              e.body.args.length !== 1 ||
              e.body.args[0]?.type.kind !== "f64"
            )
              return fail("a non-exact optional native void callback", e.loc);
            const variable = `sgChain${chainSequence++}`;
            const receiver = expr(e.receiver);
            scalarChains.set(e.id, { code: variable, kind: "func" });
            try {
              return `func() ${result.name} { ${variable} := ${receiver}; if ${variable} == nil { return nil }; return ${expr(e.body)} }()`;
            } finally {
              scalarChains.delete(e.id);
            }
          }
          if (
            nullableNativeHandleTag(source.def.arms) !== undefined ||
            nullableNativeHandleTag(result.def.arms) !== undefined
          )
            return fail("optional chaining over a native handle", e.loc);
          const absent: number[] = [];
          const present: { tag: number; field: string; kind: IrType["kind"] }[] = [];
          for (const [tag, arm] of source.def.arms.entries()) {
            const field = unionField(arm);
            if (field !== undefined) present.push({ tag, field, kind: arm.kind });
            else if (arm.kind === "nullT" || arm.kind === "undefinedT") absent.push(tag);
          }
          const undefinedTag = result.def.arms.findIndex((arm) => arm.kind === "undefinedT");
          if (
            present.length !== 1 ||
            absent.length === 0 ||
            present.length + absent.length !== source.def.arms.length ||
            undefinedTag < 0
          )
            return fail("optional chaining outside a scalar optional union", e.loc);
          const payload = present[0]!;
          const variable = `sgChain${chainSequence++}`;
          const receiver = expr(e.receiver);
          scalarChains.set(e.id, { code: `${variable}.${payload.field}`, kind: payload.kind });
          try {
            const body = expr(e.body);
            return `func() ${result.name} { ${variable} := ${receiver}; switch ${variable}.Tag { case ${payload.tag}: return ${body}; case ${absent.join(",")}: return ${result.name}{Tag:${undefinedTag}} }; panic("scriptgo: invalid optional-chain tag") }()`;
          } finally {
            scalarChains.delete(e.id);
          }
        }
        case "nullish": {
          if (e.left.type.kind !== "union" || e.right.type.kind !== e.type.kind)
            return fail("nullish fallback outside a scalar optional union", e.loc);
          const u = union(e.left.type.unionId, e.loc);
          if (nullableNativeHandleTag(u.def.arms) !== undefined)
            return fail("nullish coalescing over a void promise", e.loc);
          const present = u.def.arms.flatMap((arm, tag) =>
            arm.kind === e.type.kind && unionField(arm) !== undefined ? [{ tag, arm }] : [],
          );
          const absent = u.def.arms.flatMap((arm, tag) =>
            arm.kind === "undefinedT" || arm.kind === "nullT" ? [tag] : [],
          );
          if (
            present.length !== 1 ||
            absent.length === 0 ||
            absent.length + 1 !== u.def.arms.length
          )
            return fail("nullish fallback outside a scalar optional union", e.loc);
          return `func() ${goType(e.type, e.loc)} { sgOptional := ${expr(e.left)}; switch sgOptional.Tag { case ${present[0]!.tag}: return sgOptional.${unionField(present[0]!.arm)}; case ${absent.join(",")}: return ${expr(e.right)} }; panic("scriptgo: invalid optional union tag") }()`;
        }
        case "logical": {
          if (e.left.type.kind !== e.type.kind || e.right.type.kind !== e.type.kind)
            return fail("mixed-representation logical operands", e.loc);
          if (e.type.kind === "bool") return `(${expr(e.left)} ${e.op} ${expr(e.right)})`;
          if (e.type.kind !== "f64" && e.type.kind !== "string")
            return fail(`logical operator on ${e.type.kind}`, e.loc);
          const truthy = e.type.kind === "f64" ? core("NumberTruth", "sgLeft") : '(sgLeft != "")';
          const keep = e.op === "||" ? truthy : `!${truthy}`;
          // Return the original operand so NaN, -0, and empty text keep
          // their value; evaluating the left again could add side effects.
          return `func() ${goType(e.type, e.loc)} { sgLeft := ${expr(e.left)}; if ${keep} { return sgLeft }; return ${expr(e.right)} }()`;
        }
        case "toBool":
          if (e.operand.type.kind === "bool") return expr(e.operand);
          if (e.operand.type.kind === "f64") return core("NumberTruth", expr(e.operand));
          if (e.operand.type.kind === "string") return `(${expr(e.operand)} != "")`;
          if (e.operand.type.kind === "union" && e.type.kind === "bool") {
            const u = union(e.operand.type.unionId, e.loc);
            if (taggedRecords.unions.has(u.def.id))
              return fail("truthiness of tagged record values", e.loc);
            if (optionalPlainReferenceTag(u.def.arms) !== undefined)
              return `(${expr(e.operand)} != nil)`;
            if (nullableNativeHandleTag(u.def.arms) !== undefined)
              return fail("truthiness outside a scalar value union", e.loc);
            const cases = u.def.arms.map((arm, tag) => {
              const test =
                arm.kind === "f64"
                  ? core("NumberTruth", "sgTruth.Number")
                  : arm.kind === "string"
                    ? '(sgTruth.Text != "")'
                    : arm.kind === "bool"
                      ? "sgTruth.Boolean"
                      : "false";
              return `case ${tag}: return ${test}`;
            });
            return `func() bool { sgTruth := ${expr(e.operand)}; switch sgTruth.Tag { ${cases.join("; ")} }; panic("scriptgo: invalid truthiness tag") }()`;
          }
          return fail(`truthiness on ${e.operand.type.kind}`, e.loc);
        default:
          return fail(`expression ${e.kind}`, e.loc);
      }
    }

    let sequence = 0;
    function scalarAssign(stmt: IrStmt): string | undefined {
      if ((stmt.kind === "varDecl" || stmt.kind === "assign") && boxed.has(stmt.localId))
        return fail("loop clauses over captured bindings", stmt.loc);
      switch (stmt.kind) {
        case "varDecl":
          return stmt.init === null
            ? undefined
            : `${local(stmt.localId, stmt.loc)} = ${expr(stmt.init)}`;
        case "assign":
          if (stmt.initializes) return fail("TDZ initialization", stmt.loc);
          return `${local(stmt.localId, stmt.loc)} = ${expr(stmt.value)}`;
        default:
          return fail(`a loop clause using ${stmt.kind}`, stmt.loc);
      }
    }

    function checkedValue(
      call: string,
      add: (line: string) => void,
      discard: boolean,
      isVoid = false,
    ): string {
      const err = `sgErr${sequence++}`;
      const value = discard ? "_" : `sgResult${sequence++}`;
      add(isVoid ? `${err} := ${call}` : `${value}, ${err} := ${call}`);
      add(`if ${err} != nil { ${throwing(err)} }`);
      return discard || isVoid ? "" : value;
    }
    function checkedOperand(e: IrExpr, add: (line: string) => void): string {
      const name = `sgOperand${sequence++}`;
      add(`${name} := ${valueAt(e, add)}`);
      return name;
    }
    const completionCache = new WeakMap<IrExpr, boolean>();
    // A sequence of compiler-generated snapshot declarations can cross
    // the expression boundary without a second function/exception frame.
    // Keep general loops, local writes, TDZ, and generator handoff out.
    function snapshotSequence(e: IrExpr): e is Extract<IrExpr, { kind: "seqExpr" }> {
      return (
        e.kind === "seqExpr" &&
        !e.diverges &&
        !e.generatorDelegate &&
        e.type.kind !== "void" &&
        typeEquals(e.type, e.result.type) &&
        e.stmts.length > 0 &&
        e.stmts.every(
          (s) =>
            s.kind === "varDecl" &&
            s.init !== null &&
            s.localId.startsWith("%") &&
            !boxed.has(s.localId),
        )
      );
    }
    function needsValueCompletion(e: IrExpr): boolean {
      const prior = completionCache.get(e);
      if (prior !== undefined) return prior;
      const projected =
        guardedRetags.proven.get(e) ??
        guardedReferences.selected.get(e) ??
        straightSlots.projected.get(e);
      let needed: boolean;
      if (projected !== undefined) {
        needed = needsValueCompletion(projected);
      } else {
        const provenRead = scalarIndexedRead(e);
        // Inspect the same executable operands as effectExpr/expr. A
        // statically present array slot omits the diverging synthetic
        // arm, so that unreachable error must not get lowered again.
        needed =
          provenRead !== undefined
            ? needsValueCompletion(provenRead.arr) || needsValueCompletion(provenRead.index)
            : (snapshotSequence(e) &&
                e.stmts.some(
                  (s) => s.kind === "varDecl" && s.init !== null && needsValueCompletion(s.init),
                )) ||
              mixedMapDrainSpread(e) ||
              ordinarySpreads.has(e) ||
              mapAdapters.sites.has(e) ||
              staticNodeThrow(e) !== undefined ||
              checkedCaughtError(e) !== undefined ||
              checkedDynamic(e) !== undefined ||
              jsonSites.has(e) ||
              recordJSON.boxed.has(e) ||
              recordJSON.runtime.has(e) ||
              jsonGraph.sites.has(e) ||
              (e.kind === "libCall" && e.fn === "fs.readFileEncoded") ||
              (e.kind === "call" && mayThrow.has(e.callee)) ||
              (e.kind === "callValue" && checkedCallbacks?.uses.has(e) === true) ||
              checkedJoin(e) !== undefined ||
              checkedPush(e) ||
              checkedSlice(e) ||
              checkedJSONQuote(e) ||
              !everyExprChild(
                e,
                (child) => !needsValueCompletion(child),
                () => true,
              );
      }
      completionCache.set(e, needed);
      return needed;
    }
    function evaluate(e: IrExpr, add: (line: string) => void, discard = false): string {
      const projected =
        guardedRetags.proven.get(e) ??
        guardedReferences.selected.get(e) ??
        straightSlots.projected.get(e);
      if (projected !== undefined && needsValueCompletion(projected))
        return evaluate(projected, add, discard);
      if (scalarIndexedRead(e) !== undefined) return expr(e);
      const graphSite = jsonGraph.sites.get(e);
      if (graphSite !== undefined) {
        if (!throws && regions.length === 0)
          return fail("a recursive JSON operation without an exception target",e.loc);
        const source = checkedOperand(graphSite.input, add);
        if (graphSite.kind === "parse")
          return checkedValue(core("ParseJSONGraphObject",source),add,discard);
        const value = graphSite.input.type.kind === "record" ? core("JSONGraphRecord",source)
          : graphSite.input.type.kind === "array" ? core("JSONGraphArray",source) : source;
        return checkedValue(core("JSONStringifyGraph",value,literalText(graphSite.gap)),add,discard);
      }
      const runtimeJSONProjection = recordJSON.runtime.get(e);
      if (runtimeJSONProjection !== undefined) {
        if (!throws && regions.length === 0)
          return fail("a checked runtime JSON parse without an exception target", e.loc);
        const operand = checkedOperand(runtimeJSONProjection.input, add);
        const parsed = checkedValue(core("ParseTypedJSON", operand), add, false);
        const project = jsonRuntimeProjector(runtimeJSONProjection.target, e.loc);
        return checkedValue(`${project}(${parsed}, ${literalText("$")})`, add, discard);
      }
      if (e.kind === "jsonStringify" && recordJSON.boxed.has(e)) {
        if (!throws && regions.length === 0)
          return fail("a checked record JSON traversal without an exception target", e.loc);
        const input = jsonBox(e.value.type, checkedOperand(e.value, add), e.loc);
        const result = checkedValue(core("JSONStringifyTyped", input, "nil", literalText(""), "nil"), add, discard);
        return discard ? result : `${result}.NarrowText()`;
      }
      const json = jsonSites.get(e);
      if (json !== undefined) {
        if (!throws && regions.length === 0)
          return fail("a checked typed JSON traversal without an exception target", e.loc);
        const source = json.input;
        const reference = source.kind === "unitLit" ? "" : checkedOperand(source, add);
        const input = jsonBox(source.type, reference, source.loc);
        const keys =
          json.propertyList === undefined
            ? "nil"
            : `[]core.Text{${json.propertyList.map(literalText).join(", ")}}`;
        const gap = literalText(json.gap);
        let callback = "nil";
        if (json.callback !== undefined) {
          const target =
            functions.get(json.callback.name) ?? fail("missing typed JSON callback", e.loc);
          callback = mayThrow.has(json.callback.name)
            ? target
            : `func(k core.Text, v core.Val) (core.Val, *core.Thrown) { return ${target}(k, v), nil }`;
        }
        const output = checkedValue(
          core("JSONStringifyTyped", input, keys, gap, callback),
          add,
          discard,
        );
        if (discard || json.raw) return output;
        if (json.optional !== undefined) {
          const u = union(json.optional.id, e.loc);
          const text = u.def.arms.findIndex((t) => t.kind === "string");
          const undef = u.def.arms.findIndex((t) => t.kind === "undefinedT");
          return `func() ${u.name} { if ${output}.Tag == core.UndefinedTag { return ${u.name}{Tag:${undef}} }; return ${u.name}{Tag:${text},Text:${output}.NarrowText()} }()`;
        }
        return fail("a typed JSON traversal without its exact result ABI", e.loc);
      }
      if (e.kind === "jsonStringify" && checkedJSONQuote(e)) {
        if (!throws && regions.length === 0)
          return fail("a checked JSON string quote without an exception target", e.loc);
        return checkedValue(core("JSONQuoteChecked", checkedOperand(e.value, add)), add, discard);
      }
      if (e.kind === "caughtCheck") {
        const kind = checkedCaughtError(e);
        if (kind !== undefined) {
          if (!throws && regions.length === 0)
            return fail("a checked Error cast without an exception target", e.loc);
          const payload = checkedOperand(e.value, add);
          return checkedValue(
            core("CheckedCaughtError", payload, `core.ErrorClass${kind}`),
            add,
            discard,
          );
        }
      }
      const dynamic = checkedDynamic(e);
      if (dynamic !== undefined) {
        if (!throws && regions.length === 0)
          return fail("a checked dynamic cast without an exception target", e.loc);
        const value = checkedOperand(dynamic.value, add);
        const path = literalText(dynamic.path);
        if (dynamic.kind === "primitive")
          return checkedValue(core(dynamic.helper, value, path), add, discard);
        if (dynamic.kind === "error")
          return checkedValue(
            core("CheckedDynamicError", value, `core.ErrorClass${dynamic.errorClass}`, path),
            add,
            discard,
          );
        const u = union(dynamic.def.id, e.loc);
        const helper = `sgChecked${u.name}`;
        if (!dynamicUnionChecks.has(helper)) {
          const arms = dynamic.arms.map((arm, tag) => {
            const field = unionField(u.def.arms[tag]!);
            const payload = field === undefined ? "" : `, ${field}: v.${arm.read}()`;
            return `case core.${arm.tag}: return ${u.name}{Tag:${tag}${payload}}, nil`;
          });
          const want = literalText(dynamic.arms.map((arm) => arm.description).join(" | "));
          dynamicUnionChecks.set(
            helper,
            `func ${helper}(v core.Val, path core.Text) (${u.name}, *core.Thrown) { switch v.Tag { ${arms.join("; ")} }; return ${u.name}{}, core.DynamicCheckFailure(v, ${want}, path) }`,
          );
        }
        return checkedValue(`${helper}(${value}, ${path})`, add, discard);
      }
      const abrupt = staticNodeThrow(e);
      if (abrupt !== undefined) {
        if (!throws && regions.length === 0)
          return fail("a synthesized TypeScript error without an exception target", e.loc);
        const type = goType(e.type, e.loc);
        add(
          throwing(
            core("ThrowError", core(`New${abrupt.name}Message`, literalText(abrupt.message))),
          ),
        );
        // The IR assigns this diverging expression its surrounding value
        // type. No executable path can observe the placeholder.
        return discard || !type ? "" : `*new(${type})`;
      }
      if (snapshotSequence(e) && needsValueCompletion(e)) {
        // Order all held receivers/arguments before the sequence result.
        // A checked initializer returns through this completion region.
        stmts(e.stmts, "").forEach(add);
        return evaluate(e.result, add, discard);
      }
      if (e.kind === "arrayLit") {
        if (flatMap.literals.has(e) && e.type.kind === "array" && needsValueCompletion(e)) {
          if (!throws && regions.length === 0)
            return fail("a private flatMap result with no exception target", e.loc);
          const saved = `sgFlatArray${sequence++}`;
          goType(e.type, e.loc);
          add(`${saved} := core.NewArray[${goType(e.type.elem, e.loc)}]()`);
          // A throwing initializer exits before any later element or
          // the flatten loop. This fresh array has not escaped.
          for (const [index, item] of e.elems.entries()) {
            const value = valueAt(item, add);
            add(`${saved}.Set(${index}, ${value})`);
          }
          return discard ? "" : saved;
        }
        const ordinary = ordinarySpreads.get(e);
        if (ordinary !== undefined) {
          if (!throws && regions.length === 0)
            return fail("an ordinary array spread without an exception target", e.loc);
          const array = `sgSpread${sequence++}`;
          goType(e.type, e.loc);
          add(`${array} := core.NewArray[${goType(ordinary.element, e.loc)}]()`);
          for (const part of ordinary.parts) {
            const err = `sgErr${sequence++}`;
            const source = checkedOperand(part.source, add);
            const apply =
              part.kind === "spread"
                ? `${err} := ${array}.AppendOrdinarySpread(${source}, ${literalText(part.notIterable)})`
                : `_, ${err} := ${array}.PushChecked(${source})`;
            add(`if ${apply}; ${err} != nil { ${throwing(err)} }`);
          }
          return discard ? "" : array;
        }
        const direct = mapDrains.spreads.get(e);
        if (direct !== undefined && e.type.kind === "array") {
          const only = direct.length === 1 ? direct[0] : undefined;
          if (only && "drain" in only) return evaluate(only.drain, add, discard);
          if (!throws && regions.length === 0)
            return fail("a checked collection spread without an exception target", e.loc);
          const array = `sgSpread${sequence++}`;
          goType(e.type, e.loc);
          add(`${array} := core.NewArray[${goType(e.type.elem, e.loc)}]()`);
          for (const part of direct) {
            const err = `sgErr${sequence++}`;
            if ("drain" in part) {
              const source = checkedOperand(part.drain, add);
              add(
                `if ${err} := ${array}.AppendDenseSpread(${source}); ${err} != nil { ${throwing(err)} }`,
              );
            } else {
              const value = checkedOperand(part.scalar, add);
              add(
                `if _, ${err} := ${array}.PushChecked(${value}); ${err} != nil { ${throwing(err)} }`,
              );
            }
          }
          return discard ? "" : array;
        }
      }
      if (e.kind === "ternary" && needsValueCompletion(e)) {
        const type = goType(e.type, e.loc);
        if (!type) return fail("a checked void conditional expression", e.loc);
        const result = discard ? "_" : `sgConditional${sequence++}`;
        if (!discard) add(`var ${result} ${type}`);
        add(`if ${valueAt(e.cond, add)} {`);
        const guarded = isStateGuardedRead(e);
        const branch = (line: string) => add(`	${line}`);
        if (guarded) validatedArrayRead++;
        try {
          branch(`${result} = ${valueAt(e.then, branch)}`);
        } finally {
          if (guarded) validatedArrayRead--;
        }
        add("} else {");
        branch(`${result} = ${valueAt(e.else_, branch)}`);
        add("}");
        return discard ? "" : result;
      }
      if (e.kind === "arrIntrinsic") {
        if (checkedSlice(e)) {
          if (!throws && regions.length === 0)
            return fail("a checked array slice without an exception target", e.loc);
          const receiver = checkedOperand(e.receiver, add);
          const start = e.args[0] === undefined ? "0" : checkedOperand(e.args[0], add);
          const end = e.args[1] === undefined ? core("Infinity") : checkedOperand(e.args[1], add);
          return checkedValue(`${receiver}.SliceNativeChecked(${start}, ${end})`, add, discard);
        }
        const join = checkedJoin(e);
        if (join !== undefined) {
          if (!throws && regions.length === 0)
            return fail("a checked array join without an exception target", e.loc);
          const receiver = checkedOperand(e.receiver, add);
          const separator =
            e.args[0] === undefined ? literalText(",") : checkedOperand(e.args[0], add);
          return checkedValue(core(join, receiver, separator), add, discard);
        }
        if (checkedPush(e)) {
          // The pinned Array.from helper assumes a bounded, pre-validated
          // length; checked push cannot substitute for checking that
          // length before invoking the mapper (for example on Infinity).
          if (fn.name.startsWith("%arr.fromLen."))
            return fail(
              "Array.from without a bounded finite length and typed scalar mapper",
              e.loc,
            );
          if (!throws && regions.length === 0)
            return fail("a checked array push without an exception target", e.loc);
          const receiver = checkedOperand(e.receiver, add);
          const args = e.args.map((arg) => checkedOperand(arg, add));
          return checkedValue(`${receiver}.PushChecked(${args.join(", ")})`, add, discard);
        }
        if (
          e.method === "push" &&
          boundedPush(e) &&
          e.args.some(
            (arg) =>
              (arg.kind === "call" && mayThrow.has(arg.callee)) ||
              checkedJoin(arg) !== undefined ||
              checkedPush(arg),
          )
        ) {
          const receiver = checkedOperand(e.receiver, add);
          const args = e.args.map((arg) => checkedOperand(arg, add));
          return `${receiver}.PushBounded(${args.join(", ")})`;
        }
      }
      if (e.kind === "libCall" && e.fn === "fs.readFileEncoded") {
        const [path, encoding] = e.args;
        const format =
          encoding?.kind === "strLit"
            ? fileReadTextHelpers.get(encoding.value.toLowerCase())
            : undefined;
        if (
          e.args.length !== 2 ||
          e.type.kind !== "string" ||
          path?.type.kind !== "string" ||
          format === undefined
        )
          return fail(
            "readFileSync outside a supported literal text encoding and a string path",
            e.loc,
          );
        if (discardsHostError.at(-1) !== true)
          return fail("readFileSync without a local catch that discards the error payload", e.loc);
        if (format.family === "fshex") needsFSHex = true;
        else if (format.family === "fsbase64") needsFSBase64 = true;
        else needsFSRead = true;
        const value = discard ? "_" : `sgFSValue${sequence++}`;
        const ok = `sgFSOk${sequence++}`;
        add(`${value}, ${ok} := ${format.family}.${format.helper}(${expr(path)})`);
        add(`if !${ok} { ${throwing(core("ThrowValue", core("Undefined")))} }`);
        return discard ? "" : value;
      }
      const adapter = mapAdapters.sites.get(e);
      if (adapter !== undefined) {
        if (
          (!throws && regions.length === 0) ||
          adapter.targets.some((target) => mayThrow.has(target))
        )
          return fail(
            "a typed map function adapter without a non-throwing original callback and exact completion target",
            e.loc,
          );
        const array = checkedOperand(adapter.array, add);
        const original = checkedOperand(adapter.callback, add);
        return checkedValue(
          core("MapArrayTypedProjection", array, original, literalText(adapter.adapter.missing)),
          add,
          discard,
        );
      }
      if (e.kind === "call") {
        const map = nativeMaps.get(e.callee);
        const callback = e.args[1];
        if (
          map !== undefined &&
          callback?.kind === "closure" &&
          e.args[0] &&
          map.input.kind === "array" &&
          map.output.kind === "array"
        ) {
          if (!throws && regions.length === 0)
            return fail("native Array.map without an exception target", e.loc);
          const receiver = checkedOperand(e.args[0], add);
          const target =
            functions.get(callback.fnName) ?? fail("native map callback target", callback.loc);
          const capture = callback.captures.map((id) => {
            if (!boxed.has(id)) return fail("an unboxed native map callback capture", callback.loc);
            const name = `sgMapCapture${sequence++}`;
            add(`${name} := ${local(id, callback.loc)}`);
            return name;
          });
          const inType = goType(map.input.elem, e.loc);
          const outType = goType(map.output.elem, e.loc);
          const names = ["x", "i", "a"];
          const passed = [...capture, ...names.slice(0, map.arity)];
          const params = [inType, "float64", goType(map.input, e.loc)].map(
            (type, i) => `${i < map.arity ? names[i] : "_"} ${type}`,
          );
          const tail = mayThrow.has(callback.fnName) ? "" : ", nil";
          const apply = `func(${params.join(", ")}) (${outType}, *core.Thrown) { return ${target}(${passed.join(", ")})${tail} }`;
          return checkedValue(core("MapArrayPresentChecked", receiver, apply), add, discard);
        }
      }
      if (e.kind === "call") {
        const sort = nativeSorts.get(e.callee);
        const comparator = e.args[1];
        if (sort && comparator?.kind === "closure" && mayThrow.has(comparator.fnName)) {
          if (
            (!throws && regions.length === 0) ||
            comparator.type.kind !== "func" ||
            comparator.adapts ||
            !e.args[0] ||
            ![2, 3].includes(e.args.length)
          )
            return fail(
              "a checked sort comparator without an exception target or exact closure",
              e.loc,
            );
          const receiver = checkedOperand(e.args[0], add);
          const target =
            functions.get(comparator.fnName) ?? fail("sort comparator target", comparator.loc);
          const captured = comparator.captures.map((id) => {
            if (!boxed.has(id)) return fail("an unboxed sort comparator capture", comparator.loc);
            const name = `sgSortCapture${sequence++}`;
            add(`${name} := ${local(id, comparator.loc)}`);
            return name;
          });
          if (e.args[2] !== undefined) add(`_ = ${valueAt(e.args[2], add)}`);
          const elem = goType(sort.elem, e.loc);
          const passed = [...captured, ...["x", "y"].slice(0, sort.arity)].join(", ");
          const callback = `func(x, y ${elem}) (float64, *core.Thrown) { return ${target}(${passed}) }`;
          return checkedValue(
            `${receiver}.SortNativeChecked(${String(sort.copy)}, ${callback})`,
            add,
            discard,
          );
        }
      }
      if (e.kind === "callValue" && checkedCallbacks?.uses.has(e)) {
        if (!throws && regions.length === 0)
          return fail("a checked array callback without an exception target", e.loc);
        const callee = checkedOperand(e.callee, add);
        const args = e.args.map((arg) => checkedOperand(arg, add));
        return checkedValue(`${callee}(${args.join(", ")})`, add, discard, e.type.kind === "void");
      }
      if (e.kind !== "call" || !mayThrow.has(e.callee)) {
        const padding = provenPad(e, typedPadding);
        const operands =
          padding !== undefined
            ? // The proven numeric width is a literal baked into the renderer;
              // declaring an unused snapshot for it invalidates generated Go.
              [padding.receiver, padding.fill]
            : (e.kind === "call" && rejectionHandlers.has(e.callee)) ||
                (e.kind === "toString" && scalarIndexedRead(e) !== undefined)
              ? undefined
              : strictValueOperands(e);
        if (!operands?.some(needsValueCompletion)) return expr(e);
        const saved = new Map<IrExpr, string>();
        for (const operand of operands) {
          // A reused IR object would make an identity-keyed replacement
          // ambiguous. Never silently use the result of a later evaluation.
          if (saved.has(operand)) return fail("reused checked expression operands", operand.loc);
          saved.set(operand, checkedOperand(operand, add));
        }
        const previous = materializedOperands;
        materializedOperands = saved;
        try {
          return expr(e);
        } finally {
          materializedOperands = previous;
        }
      }
      const name = functions.get(e.callee) ?? fail(`callee ${e.callee}`, e.loc);
      if (declarations.get(e.callee)?.captures?.length)
        return fail("a throwing direct call missing its closure environment", e.loc);
      const checkedPlan = checkedArrayCallbacks.get(e.callee);
      const checkedClosures = checkedPlan?.callers.get(e);
      if (checkedPlan !== undefined && checkedClosures === undefined)
        return fail(
          "a checked array callback helper without its exact direct closure arguments",
          e.loc,
        );
      const args = e.args.map((arg, index) => {
        const pos = checkedPlan?.slots.findIndex((slot) => slot.index === index) ?? -1;
        if (pos === -1) return checkedOperand(arg, add);
        const slot = checkedPlan!.slots[pos]!;
        const closure = checkedClosures![pos]!;
        const target =
          functions.get(closure.fnName) ?? fail("checked array callback target", closure.loc);
        const captured = closure.captures.map((id) => {
          if (!boxed.has(id)) return fail("an unboxed checked array callback capture", closure.loc);
          const captured = `sgCallbackCapture${sequence++}`;
          add(`${captured} := ${local(id, closure.loc)}`);
          return captured;
        });
        const names = slot.signature.params.map((_, i) => `x${i}`);
        const formals = slot.signature.params.map(
          (t, i) => `${names[i]} ${goType(t, closure.loc)}`,
        );
        const out = goType(slot.signature.ret, closure.loc);
        const passes = [...captured, ...names].join(", ");
        const call = `${target}(${passes})`;
        const canThrow = mayThrow.has(closure.fnName);
        const returns = out ? `(${out}, *core.Thrown)` : "*core.Thrown";
        const body = canThrow
          ? `return ${call}`
          : out
            ? `return ${call}, nil`
            : `${call}; return nil`;
        const callback = `sgCheckedCallback${sequence++}`;
        add(`${callback} := func(${formals.join(", ")}) ${returns} { ${body} }`);
        return callback;
      });
      const call = `${name}(${args.join(", ")})`;
      const err = `sgErr${sequence++}`;
      const value = discard ? "_" : `sgResult${sequence++}`;
      add(e.type.kind === "void" ? `${err} := ${call}` : `${value}, ${err} := ${call}`);
      add(`if ${err} != nil { ${throwing(err)} }`);
      return discard || e.type.kind === "void" ? "" : value;
    }
    function valueAt(e: IrExpr, add: (line: string) => void): string {
      return evaluate(e, add) || fail("void throwing call in value position", e.loc);
    }
    function completion(body: readonly IrStmt[], indent: string, discardHostError = false): string {
      const type = completionType();
      regions.push(targets.length);
      discardsHostError.push(discardHostError);
      try {
        const lines = stmts(body, indent + "\t");
        if (completesNormally(body)) lines.push(indent + `\treturn ${type}{}`);
        else if (!["return", "throw", "runtimeFence"].includes(body.at(-1)?.kind ?? ""))
          lines.push(indent + '\tpanic("scriptgo: abrupt completion invariant")');
        return [`func() ${type} {`, ...lines, indent + "}()"].join("\n");
      } finally {
        discardsHostError.pop();
        regions.pop();
      }
    }

    function targetLines(
      kind: Target["kind"],
      indent: string,
      header: string,
      children: () => string[],
      names: readonly string[] = [],
    ): string[] {
      const number = nextTarget++;
      const target: Target = {
        kind,
        label: `sgTarget${number}`,
        names,
        namedJump: false,
        breakTag: number * 2 + 1,
        continueTag: number * 2 + 2,
        exits: new Set(),
      };
      targets.push(target);
      try {
        const lines = children();
        const label = target.namedJump || target.exits.size > 0 ? `${target.label}: ` : "";
        return [indent + label + header, ...lines, indent + "}"];
      } finally {
        targets.pop();
      }
    }
    function processJump(pending: string, add: (line: string) => void) {
      const local = regions.at(-1) ?? 0;
      for (const destination of targets.slice(local)) {
        if (destination.exits.has("break"))
          add(`if ${pending}.Jump == ${destination.breakTag} { break ${destination.label} }`);
        if (destination.exits.has("continue"))
          add(`if ${pending}.Jump == ${destination.continueTag} { continue ${destination.label} }`);
      }
      if (regions.length > 0)
        add(`if ${pending}.Jump != 0 { return ${completionType()}{Jump: ${pending}.Jump} }`);
      else add(`if ${pending}.Jump != 0 { panic("scriptgo: unresolved abrupt target") }`);
    }
    function stmts(body: readonly IrStmt[], indent: string): string[] {
      const lines: string[] = [];
      for (const [position, s] of body.entries()) {
        const add = (line: string) => lines.push(indent + line);
        switch (s.kind) {
          case "if":
            {
              const selected = straightSlots.branches.get(s);
              if (selected) {
                add("{");
                lines.push(...stmts(selected, indent + "\t"));
                add("}");
                break;
              }
            }
            add(`if ${valueAt(s.cond, add)} {`);
            lines.push(...stmts(s.then, indent + "\t"));
            if (s.else_ !== null) {
              add("} else {");
              lines.push(...stmts(s.else_, indent + "\t"));
            }
            add("}");
            break;
          case "block":
            if (s.labels?.length) {
              // Go cannot break a bare block; a one-shot labeled loop can
              // carry that source target. Unlabeled JS jumps skip its wrapper.
              lines.push(
                ...targetLines(
                  "block",
                  indent,
                  "for {",
                  () => [...stmts(s.body, indent + "\t"), indent + "\tbreak"],
                  s.labels,
                ),
              );
              break;
            }
            add("{");
            lines.push(...stmts(s.body, indent + "\t"));
            add("}");
            break;
          case "while":
            lines.push(
              ...targetLines(
                "loop",
                indent,
                `for ${expr(s.cond)} {`,
                () => stmts(s.body, indent + "\t"),
                s.labels,
              ),
            );
            break;
          case "doWhile": {
            // The post clause runs even on continue; a continue must not
            // bypass the condition, and the first iteration always runs.
            const first = `sgFirst${sequence++}`;
            lines.push(
              ...targetLines(
                "loop",
                indent,
                `for ${first} := true; ${first} || ${expr(s.cond)}; ${first} = false {`,
                () => stmts(s.body, indent + "\t"),
                s.labels,
              ),
            );
            break;
          }
          case "for": {
            const pre = s.init === null ? "" : (scalarAssign(s.init) ?? "");
            const cond = s.cond === null ? "" : expr(s.cond);
            const post = s.update === null ? "" : (scalarAssign(s.update) ?? "");
            lines.push(
              ...targetLines(
                "loop",
                indent,
                `for ${pre}; ${cond}; ${post} {`,
                () => stmts(s.body, indent + "\t"),
                s.labels,
              ),
            );
            break;
          }
          case "switch": {
            if (s.disc.type.kind !== "f64" && s.disc.type.kind !== "bool")
              fail("non-scalar switch", s.loc);
            lines.push(
              ...targetLines(
                "switch",
                indent,
                `switch ${expr(s.disc)} {`,
                () => {
                  const entries: string[] = [];
                  for (const [i, c] of s.cases.entries()) {
                    entries.push(indent + (c.test === null ? "default:" : `case ${expr(c.test)}:`));
                    entries.push(...stmts(c.body, indent + "\t"));
                    const last = c.body.at(-1)?.kind;
                    if (
                      i + 1 < s.cases.length &&
                      last !== "break" &&
                      last !== "continue" &&
                      last !== "return"
                    )
                      entries.push(indent + "\tfallthrough");
                  }
                  return entries;
                },
                s.labels,
              ),
            );
            break;
          }
          case "break":
          case "continue": {
            const name = s.label;
            const dest = targets.findLastIndex((target) =>
              name !== undefined
                ? target.names.includes(name) && (s.kind === "break" || target.kind === "loop")
                : s.kind === "continue"
                  ? target.kind === "loop"
                  : target.kind !== "block",
            );
            if (dest < 0) fail(`${s.kind} with no target`, s.loc);
            const target = targets[dest]!;
            if (dest < (regions.at(-1) ?? 0)) {
              target.exits.add(s.kind);
              const tag = s.kind === "break" ? target.breakTag : target.continueTag;
              add(`return ${completionType()}{Jump: ${tag}}`);
            } else if (
              name !== undefined ||
              targets.slice(dest + 1).some((t) => t.kind === "block")
            ) {
              target.namedJump = true;
              add(`${s.kind} ${target.label}`);
            } else add(s.kind);
            break;
          }
          case "return":
            if (s.awaited) fail("awaited return", s.loc);
            add(returning(s.value === null ? undefined : valueAt(s.value, add)));
            break;
          case "throw": {
            const name =
              typedThrowHelper(s.value.type) ??
              fail(`throw payload of type ${s.value.type.kind}`, s.value.loc);
            add(throwing(core(name, valueAt(s.value, add))));
            break;
          }
          case "rethrow":
            if (!boundRethrows.has(s)) fail("a rethrow outside its typed catch slot", s.loc);
            add(throwing(slot(s.localId, s.loc)));
            break;
          case "tryCatch": {
            if (s.dropFinallyErrors || s.suppressFinallyErrors)
              fail("iterator/resource cleanup", s.loc);
            const pending = `sgPending${sequence++}`;
            add(
              `${pending} := ${completion(s.tryBody, indent, s.catchBody !== null && s.catchLocalId === null)}`,
            );
            if (s.catchBody !== null) {
              add(`if ${pending}.Thrown != nil {`);
              if (s.catchLocalId !== null)
                add(`\t${slot(s.catchLocalId, s.loc)} = ${pending}.Thrown`);
              lines.push(indent + `\t${pending} = ${completion(s.catchBody, indent + "\t")}`);
              add("}");
            }
            if (s.finallyBody !== null) {
              const done = `sgFinally${sequence++}`;
              add(`${done} := ${completion(s.finallyBody, indent)}`);
              add(
                `if ${done}.Thrown != nil || ${done}.Returned || ${done}.Jump != 0 { ${pending} = ${done} }`,
              );
            }
            add(`if ${pending}.Thrown != nil { ${throwing(`${pending}.Thrown`)} }`);
            add(`if ${pending}.Returned { ${returning(result ? `${pending}.Value` : undefined)} }`);
            processJump(pending, add);
            // Conditional Go exits do not look terminal to its parser.
            // The typed flow proof rules out reaching this bridge when
            // the entire source region is abruptly completing.
            if (!completesNormally([s])) add('panic("scriptgo: impossible try completion")');
            break;
          }
          case "runtimeFence":
            // The upstream checker inserts this after typed functions
            // whose compound statements return on every source path.
            if (
              s.code !== "SC9002" ||
              !s.message.startsWith(
                "unreachable: a non-void function completed without returning",
              ) ||
              completesNormally(body.slice(0, position))
            )
              fail(`runtime fence ${s.code}`, s.loc);
            add('panic("scriptgo: nonvoid return invariant")');
            break;
          case "varDecl":
            if (boxed.has(s.localId)) {
              // Every lexical declaration creates a separate cell, even
              // when the same IR declaration executes on another iteration.
              add(`${local(s.localId, s.loc)} = new(${cellType(s.localId, s.loc)})`);
            }
            if (s.init !== null) add(`${slot(s.localId, s.loc)} = ${valueAt(s.init, add)}`);
            break;
          case "assign":
            if (s.initializes && !provedModuleFunctions.has(s.localId))
              fail("TDZ initialization", s.loc);
            add(`${slot(s.localId, s.loc)} = ${valueAt(s.value, add)}`);
            break;
          case "arraySet":
          case "arraySetUndefined":
          case "arrayDelete": {
            if (s.kind === "arraySet" && flatMap.appends.has(s)) {
              const source = checkedOperand(s.arr, add);
              const index = checkedOperand(s.index, add);
              const payload = checkedOperand(s.value, add);
              add(`${source}.SetBuilderEnd(${index}, ${payload})`);
              break;
            }
            if (
              !straightSlots.stores.has(s) &&
              !cachedHof().writes.has(s) &&
              !filterAppends.writes.has(s) &&
              !freshMaps.writes.has(s) &&
              !inlineMapWrites.writes.has(s) &&
              !ordinaryIndex(s.index) &&
              !builderLength(s.arr, s.index) &&
              !(closedMaps ??= proveClosedScalarMaps(
                mod,
                straightSlots.hofSources,
                sortArrayLengthView,
              )).writes.has(s)
            )
              fail("an array mutation at a noncanonical or unchecked index", s.loc);
            const method =
              s.kind === "arraySet"
                ? "Set"
                : s.kind === "arraySetUndefined"
                  ? "SetUndefined"
                  : "Delete";
            const value = s.kind === "arraySet" ? `, ${expr(s.value)}` : "";
            add(
              `{ sgArray := ${expr(s.arr)}; sgIndex := ${expr(s.index)}; sgArray.${method}(sgIndex${value}) }`,
            );
            break;
          }
          case "arraySetLength": {
            if (capacityOnly(s)) {
              add(`_ = ${valueAt(s.arr, add)}`);
              add(`_ = ${valueAt(s.length, add)}`);
              break;
            }
            if (
              (closedMaps ??= proveClosedScalarMaps(
                mod,
                straightSlots.hofSources,
                sortArrayLengthView,
              )).skipResizes.has(s)
            )
              break;
            if (validatedResize(s)) {
              add(`{ sgArray := ${expr(s.arr)}; sgArray.ResizeValid(${expr(s.length)}) }`);
            } else if (checkedResize(s)) {
              if (!throws && regions.length === 0)
                fail("a checked array resize without an exception target", s.loc);
              const receiver = checkedOperand(s.arr, add);
              const length = checkedOperand(s.length, add);
              const err = `sgErr${sequence++}`;
              add(
                `if ${err} := ${receiver}.ResizeChecked(${length}); ${err} != nil { ${throwing(err)} }`,
              );
            } else {
              fail("an array resize without a validated length", s.loc);
            }
            break;
          }
          case "fieldSet": {
            if (s.sloppy || s.define || s.attributesChecked)
              fail("a class field write needing property descriptors", s.loc);
            const stored = staticClass(s.className, s.loc).shape.fields.find(
              (f) => f.name === s.field,
            );
            if (
              stored &&
              nativeClassMap(stored.type) &&
              (s.obj.type.kind !== "object" ||
                s.obj.type.className !== s.className ||
                !typeEquals(s.value.type, stored.type))
            )
              fail("a native Map class field write with a different type", s.loc);
            add(
              `{ sgReceiver := ${expr(s.obj)}; sgReceiver.${classField(s.className, s.field, s.loc)} = ${expr(s.value)} }`,
            );
            break;
          }
          case "recordSet": {
            const r = record(s.shapeId, s.loc);
            const goField = field(s.shapeId, s.field, s.loc);
            const member = r.shape.fields.find((item) => item.name === s.field)!;
            if (
              nativeScalarSet(member.type) &&
              (s.obj.type.kind !== "record" ||
                s.obj.type.shapeId !== s.shapeId ||
                !typeEquals(s.value.type, member.type))
            )
              return fail("a native Set field write with a different type", s.value.loc);
            const optional = callbackFieldUnion(member.type);
            const absent = jsonAbsentTag(s.shapeId, member.type);
            const sourceUpdate = (present: boolean) =>
              recordJSON.sourceShapes.has(s.shapeId) && absent !== undefined
                ? `; sgReceiver.JSONSource.SetPresence(${literalText(s.field)}, ${String(present)})`
                : "";
            const prefix = `{ sgReceiver := ${expr(s.obj)}; sgReceiver.${goField} = `;
            if (s.value.kind === "fieldAbsent") {
              if (absent !== undefined && member.type.kind === "union" && s.value.unionId === member.type.unionId) {
                add(`${prefix}${goType(member.type, s.loc)}{Tag:${absent}}; sgReceiver.${goField}Present = false${sourceUpdate(false)} }`);
              } else {
                if (optional === undefined || optional !== s.value.unionId)
                  fail("clearing a field outside the native optional field lanes", s.loc);
                add(`${prefix}nil; sgReceiver.${goField}Present = false }`);
              }
            } else {
              const detail = optional === undefined && absent === undefined ? "" : `; sgReceiver.${goField}Present = true`;
              add(`${prefix}${expr(s.value)}${detail}${sourceUpdate(true)} }`);
            }
            break;
          }
          case "exprStmt": {
            const e = s.expr;
            const heldConsole =
              e.kind === "seqExpr"
                ? (consoleProof ??= makeConsoleProof(
                    mod,
                    (callee) =>
                      (closedMaps ??= proveClosedScalarMaps(
                        mod,
                        straightSlots.hofSources,
                        sortArrayLengthView,
                      )).maps.has(callee),
                    (expr) =>
                      expr.kind === "arrIntrinsic" && expr.method === "join"
                        ? retainedArrayJoin(expr)?.percentFree === true
                        : (noPercentLabels ??= closedClassLabels(mod)).has(expr),
                  ))(e, fn)
                : undefined;

            const consoleArgs =
              e.kind === "intrinsic" && e.name === "console.log" ? e.args : heldConsole?.args;
            if (consoleArgs !== undefined) {
              if (heldConsole?.snapshots !== undefined)
                lines.push(...stmts(heldConsole.snapshots, indent));
              const first = consoleArgs[0];
              const needsFormat =
                heldConsole !== undefined
                  ? !heldConsole.percentFree
                  : consoleArgs.length > 1 &&
                    first?.type.kind === "string" &&
                    (first.kind !== "strLit" || first.value.includes("%")) &&
                    !(numericConsole ??= numericConsoleProof(mod))(first);
              if (first?.kind === "libCall" && first.fn.startsWith("insp."))
                fail("a multi-argument console.log with a potential format string", first.loc);
              needsConsole = true;
              let call: string;
              if (needsFormat) {
                const inputs =
                  heldConsole?.typedSnapshots ?? (heldConsole?.rawFormat ? consoleArgs : undefined);
                if (!inputs?.length)
                  return fail(
                    "a multi-argument console.log with a potential format string",
                    first?.loc,
                  );
                const box = (v: IrExpr, name: string): string => {
                  switch (v.type.kind) {
                    case "f64":
                      return core("Number", name);
                    case "bool":
                      return core("Boolean", name);
                    case "string":
                      return core("TextValue", name);
                    case "nullT":
                      return core("Null");
                    case "undefinedT":
                      return core("Undefined");
                    case "union": {
                      const u = union(v.type.unionId, v.loc);
                      if (
                        u.def.discriminant ||
                        !u.def.arms.every((a) =>
                          ["string", "f64", "bool", "nullT", "undefinedT"].includes(a.kind),
                        )
                      )
                        return fail(
                          "a multi-argument console.log with a potential format string",
                          v.loc,
                        );
                      const cases = u.def.arms.map((arm, tag) => {
                        const field = unionField(arm);
                        const wrapper =
                          arm.kind === "f64"
                            ? "Number"
                            : arm.kind === "bool"
                              ? "Boolean"
                              : arm.kind === "string"
                                ? "TextValue"
                                : arm.kind === "nullT"
                                  ? "Null"
                                  : "Undefined";
                        return `case ${tag}: return ${core(wrapper, ...(field ? [name + "." + field] : []))}`;
                      });
                      return `func() core.Val { switch ${name}.Tag { ${cases.join("; ")} }; panic("scriptgo: invalid primitive formatter tag") }()`;
                    }
                    default:
                      return fail(
                        "a multi-argument console.log with a potential format string",
                        v.loc,
                      );
                  }
                };
                const head = inputs[0]!;
                if (head.type.kind === "string" && !heldConsole?.typedSnapshots) {
                  // Preserve the already-proven typed string fast path.
                  const savedHead = `sgLogArg${sequence++}`;
                  add(`${savedHead} := ${valueAt(head, add)}`);
                  const args = inputs.slice(1).map((arg) => {
                    const name = `sgLogArg${sequence++}`;
                    add(`${name} := ${valueAt(arg, add)}`);
                    return box(arg, name);
                  });
                  call = core("ConsoleFormat", "os.Stdout", savedHead, ...args);
                } else {
                  const args = inputs.map((arg) => {
                    if (arg.type.kind === "nullT" || arg.type.kind === "undefinedT") {
                      if (arg.kind !== "unitLit")
                        return fail("an effectful unit console operand", arg.loc);
                      return box(arg, "");
                    }
                    const name = `sgLogArg${sequence++}`;
                    add(`${name} := ${valueAt(arg, add)}`);
                    return box(arg, name);
                  });
                  call = core(
                    "ConsoleFormat",
                    "os.Stdout",
                    core("InspectScalar", args[0]!),
                    ...args.slice(1),
                  );
                }
              } else if (consoleArgs.length === 1 && first?.type.kind === "f64") {
                call = core("ConsoleNumber", "os.Stdout", valueAt(first, add));
              } else if (consoleArgs.length === 1 && first?.type.kind === "string") {
                call = core("ConsoleText", "os.Stdout", valueAt(first, add));
              } else {
                const args = consoleArgs.map((arg) => {
                  if (!["f64", "bool", "string"].includes(arg.type.kind))
                    return fail(`console.log argument of type ${arg.type.kind}`, arg.loc);
                  // Materialize each operand before compiling the next one:
                  // valueAt may emit a throwing call, or mutate a prior local.
                  const name = `sgLogArg${sequence++}`;
                  add(`${name} := ${valueAt(arg, add)}`);
                  if (arg.type.kind === "f64") return core("InspectNumber", name);
                  if (arg.type.kind === "string") return `${name}.UTF8()`;
                  return core("InspectBoolean", name);
                });
                call = core("ConsoleFields", "os.Stdout", ...args);
              }
              add(`if err := ${call}; err != nil { os.Exit(1) }`);
            } else if (numericRecordCompound(e)) {
              // Keep the original receiver/read/RHS/write order. In
              // statement position, there is no result to expose to an
              // enclosing expression or additional Go closure.
              lines.push(...stmts(e.stmts, indent));
              add(`_ = ${valueAt(e.result, add)}`);
            } else if (
              e.kind === "call" ||
              e.kind === "callValue" ||
              e.kind === "newPromise" ||
              (e.kind === "arrIntrinsic" &&
                (e.method === "push" || e.method === "reverse" || checkedJoin(e) !== undefined)) ||
              e.kind === "assignExpr" ||
              (e.kind === "libCall" &&
                (e.fn === "timers.queueMicrotask" ||
                  e.fn === "timers.setTimeout" ||
                  e.fn === "process.nextTick" ||
                  e.fn === "fs.readFileEncoded" ||
                  e.fn === "fs.existsSync")) ||
              e.kind === "mapIntrinsic" ||
              e.kind === "setIntrinsic"
            ) {
              const evaluated = evaluate(e, add, true);
              if (evaluated) add(evaluated);
            } else fail(`statement expression ${e.kind}`, e.loc);
            break;
          }
          default:
            fail(`statement ${s.kind}`, s.loc);
        }
      }
      return lines;
    }

    const signature =
      segments !== undefined || rejectionHandler !== undefined
        ? ` ${goType({ kind: "promise", inner: fn.returnType }, fn.loc)}`
        : throws
          ? result
            ? ` (${result}, *core.Thrown)`
            : " *core.Thrown"
          : result
            ? ` ${result}`
            : "";
    const parameters =
      rejectionHandler === undefined
        ? [...captures, ...params].join(", ")
        : `${rejectionHandler.reasonInspections.size === 0 ? "_" : "sgRejectValue"} ${goType({ kind: "dyn" }, fn.loc)}`;
    output.push(`func ${functions.get(fn.name)}(${parameters})${signature} {`);
    for (const l of fn.locals) {
      if (l.tdz) fail(`TDZ binding ${l.name}`, fn.loc);
      if (captureIds.has(l.id)) {
        if (!boxed.has(l.id)) fail(`unboxed capture ${l.name}`, fn.loc);
        continue;
      }
      const name = local(l.id, fn.loc);
      if (paramIds.has(l.id)) {
        if (l.boxed) output.push(`\t${name} := &${name}Input`);
      } else {
        const type = l.boxed ? `*${cellType(l.id, fn.loc)}` : goType(l.type, fn.loc);
        output.push(`\tvar ${name} ${type}`);
        output.push(`\t_ = ${name}`);
      }
    }
    if (rejectionHandler !== undefined) {
      output.push(
        "\treturn eventloop.RecoverHandledVoid(&sgMicrotasks, func() {",
        ...stmts(rejectionHandler.body, "\t\t"),
        "\t})",
      );
    } else if (segments === undefined) output.push(...stmts(fn.body, "\t"));
    else {
      const checkedExpr = (e: IrExpr): boolean => {
        if (e.kind === "call" && mayThrow.has(e.callee))
          fail("a throwing synchronous step in linear async", e.loc);
        return everyExprChild(e, checkedExpr, checkedStmt);
      };
      const checkedStmt = (s: IrStmt): boolean => everyStmtChild(s, checkedExpr, checkedStmt);
      type AsyncPlacement = "eager" | "entry" | "resume";
      function asyncStraight(s: IrStmt, indent: string, placement: AsyncPlacement): string[] {
        if (s.kind === "return") {
          const value = s.value === null ? "struct{}{}" : expr(s.value);
          if (placement === "eager")
            return [indent + `return eventloop.Resolve(&sgMicrotasks, ${value})`];
          return [
            indent + `sgFulfill(${value})`,
            indent + (placement === "entry" ? "return sgAsyncResult" : "return"),
          ];
        }
        if (s.kind === "if")
          return [
            indent + `if ${expr(s.cond)} {`,
            ...s.then.flatMap((child) => asyncStraight(child, indent + "\t", placement)),
            ...(s.else_ === null
              ? []
              : [
                  indent + "} else {",
                  ...s.else_.flatMap((child) => asyncStraight(child, indent + "\t", placement)),
                ]),
            indent + "}",
          ];
        return stmts([s], indent);
      }
      const emitSegments = (
        position: number,
        indent: string,
        placement: "entry" | "resume" = "entry",
      ): string[] => {
        const part = segments[position]!;
        const lines: string[] = [];
        let returned = false;
        for (const s of part.prefix) {
          checkedStmt(s);
          if (s.kind === "return") {
            const value = s.value === null ? "struct{}{}" : expr(s.value);
            lines.push(indent + `sgFulfill(${value})`);
            returned = true;
          } else lines.push(...asyncStraight(s, indent, placement));
        }
        const rejection = part.rejection;
        if (rejection !== undefined) {
          const awaited = rejection.awaitBeforeThrow.value;
          checkedExpr(awaited);
          checkedExpr(rejection.reason);
          rejection.handler.forEach(checkedStmt);
          needsCore = true;
          lines.push(
            indent + "sgClosedReject, sgReject := eventloop.Pending[*core.Thrown](&sgMicrotasks)",
            indent + `eventloop.Await(${expr(awaited)}, func(_ struct{}) {`,
            indent + `\tsgReject(core.ThrowError(${expr(rejection.reason)}))`,
            indent + "})",
            indent + "eventloop.Await(sgClosedReject, func(reason *core.Thrown) {",
            indent + `\t${slot(rejection.binding, rejection.reason.loc)} = reason`,
            ...stmts(rejection.handler, indent + "\t"),
            indent + "\tsgFulfill(struct{}{})",
            indent + "})",
          );
          return lines;
        }
        const loop = part.loop;
        if (loop !== undefined) {
          const again = `sgAsyncLoop${sequence++}`;
          checkedStmt(loop.init);
          checkedExpr(loop.cond);
          checkedExpr(loop.awaited.value);
          loop.before.forEach(checkedStmt);
          loop.after.forEach(checkedStmt);
          checkedStmt(loop.update);
          lines.push(
            ...stmts([loop.init], indent),
            indent + `var ${again} func()`,
            indent + `${again} = func() {`,
            indent + `\tif !(${expr(loop.cond)}) {`,
            ...emitSegments(position + 1, indent + "\t\t", "resume"),
            indent + "\t\treturn",
            indent + "\t}",
            ...stmts(loop.before, indent + "\t"),
            indent + `\teventloop.Await(${expr(loop.awaited.value)}, func(_ struct{}) {`,
            ...stmts([...loop.after, loop.update], indent + "\t\t"),
            indent + `\t\t${again}()`,
            indent + "\t})",
            indent + "}",
            indent + `${again}()`,
          );
          return lines;
        }
        const pause = part.suspend;
        if (pause !== undefined) {
          const awaited = pause.expression.value;
          checkedExpr(awaited);
          const target = expr(awaited);
          if (pause.expression.kind === "awaitUnionExpr") {
            if (awaited.type.kind !== "union" || pause.settles)
              return fail("unsupported optional promise await", pause.expression.loc);
            const optional = union(awaited.type.unionId, awaited.loc);
            const promiseTag = optionalNativePromiseTag(optional.def.arms);
            const promise = promiseTag === undefined ? undefined : optional.def.arms[promiseTag];
            if (promiseTag !== pause.expression.promiseTag || promise?.kind !== "promise")
              return fail("await outside the native optional promise lane", pause.expression.loc);
            if (pause.binding !== undefined) {
              const binding = pause.binding;
              const resultType = pause.expression.type;
              if (
                !isPromiseScalar(promise.inner) ||
                resultType.kind !== "union" ||
                !typeEquals(
                  fn.locals.find((item) => item.id === binding)?.type ?? { kind: "void" },
                  resultType,
                )
              )
                return fail(
                  "optional await binding outside the exact native scalar lane",
                  pause.expression.loc,
                );
              const result = union(resultType.unionId, pause.expression.loc);
              const payload = unionField(promise.inner)!;
              const tag = result.def.arms.findIndex((arm) => typeEquals(arm, promise.inner));
              if (
                tag < 0 ||
                result.def.arms.length !== 2 ||
                result.def.arms[1 - tag]?.kind !== "undefinedT"
              )
                return fail("wrong native optional promise result union", pause.expression.loc);
              lines.push(
                indent + `sgOptional := ${target}`,
                indent + `sgResume := func(sgAwaited ${result.name}) {`,
                ...(boxed.has(binding)
                  ? [
                      indent +
                        `	${local(binding, pause.expression.loc)} = new(${cellType(binding, pause.expression.loc)})`,
                    ]
                  : []),
                indent + `	${slot(binding, pause.expression.loc)} = sgAwaited`,
                ...emitSegments(position + 1, indent + "\t", "resume"),
                indent + "}",
                indent + "if sgOptional == nil {",
                indent +
                  `	sgMicrotasks.Enqueue(func() { sgResume(${result.name}{Tag: ${1 - tag}}) })`,
                indent + "} else {",
                indent +
                  `	eventloop.Await(sgOptional, func(value ${goType(promise.inner, pause.expression.loc)}) { sgResume(${result.name}{Tag: ${tag}, ${payload}: value}) })`,
                indent + "}",
              );
              return lines;
            }
            if (promise.inner.kind !== "void")
              return fail("await outside the optional void-promise lane", pause.expression.loc);
            lines.push(
              indent + `sgOptional := ${target}`,
              indent + "sgResume := func(_ struct{}) {",
              ...emitSegments(position + 1, indent + "\t", "resume"),
              indent + "}",
              indent + "if sgOptional == nil {",
              indent + "\tsgMicrotasks.Enqueue(func() { sgResume(struct{}{}) })",
              indent + "} else { eventloop.Await(sgOptional, sgResume) }",
            );
            return lines;
          }
          const binding = pause.binding;
          if (binding === undefined && awaited.type.kind !== "promise") {
            lines.push(
              indent + `_ = ${target}`,
              indent + "sgMicrotasks.Enqueue(func() {",
              ...emitSegments(position + 1, indent + "\t", "resume"),
              indent + "})",
            );
            return lines;
          }
          const promise =
            awaited.type.kind === "promise"
              ? target
              : `eventloop.Resolve(&sgMicrotasks, ${target})`;
          const argName =
            binding === undefined && !pause.settles && pause.nested === undefined
              ? "_"
              : "sgAwaited";
          const argType = goType(pause.expression.type, pause.expression.loc) || "struct{}";
          lines.push(indent + `eventloop.Await(${promise}, func(${argName} ${argType}) {`);
          if (pause.settles) {
            lines.push(indent + "\tsgFulfill(sgAwaited)", indent + "})");
            return lines;
          }
          if (binding !== undefined) {
            if (boxed.has(binding))
              lines.push(
                indent +
                  `\t${local(binding, pause.expression.loc)} = new(${cellType(binding, pause.expression.loc)})`,
              );
            lines.push(indent + `\t${slot(binding, pause.expression.loc)} = sgAwaited`);
          }
          if (pause.nested !== undefined) {
            const { id, resumed } = pause.nested;
            checkedStmt(resumed);
            suspendedValues.set(id, argName);
            try {
              lines.push(...stmts([resumed], indent + "\t"));
            } finally {
              suspendedValues.delete(id);
            }
          }
          lines.push(...emitSegments(position + 1, indent + "\t", "resume"), indent + "})");
        } else if (!returned) lines.push(indent + "sgFulfill(struct{}{})");
        return lines;
      };
      if (
        segments.length === 1 &&
        segments[0]!.suspend === undefined &&
        segments[0]!.loop === undefined &&
        segments[0]!.rejection === undefined
      ) {
        let value = "struct{}{}";
        for (const s of segments[0]!.prefix) {
          checkedStmt(s);
          if (s.kind === "return") {
            if (s.value !== null) value = expr(s.value);
          } else output.push(...asyncStraight(s, "\t", "eager"));
        }
        output.push(`\treturn eventloop.Resolve(&sgMicrotasks, ${value})`);
      } else {
        output.push(
          `\tsgAsyncResult, sgFulfill := eventloop.Pending[${result || "struct{}"}](&sgMicrotasks)`,
        );
        output.push(...emitSegments(0, "\t"), "\treturn sgAsyncResult");
      }
    }
    if (segments === undefined && throws && !result && completesNormally(fn.body))
      output.push("\treturn nil");
    output.push("}");
  }

  const classDeclarations = [...usedClasses].map((id) => {
    const { shape, name } = staticClass(id, entryLoc);
    const fields = shape.fields.map((f, i) => `\tField${i} ${goType(f.type, shape.loc)}`);
    // Go may give two zero-sized allocations the same address. Even a
    // fieldless JavaScript instance has its own identity.
    if (!fields.length) fields.push("\tidentity byte");
    return [`type ${name} struct {`, ...fields, "}"].join("\n");
  });
  const unionDeclarations = [...usedUnions].map((id) => {
    const { name, def } = union(id, entryLoc);
    if (jsonGraph.union.has(id)) {
      needsCore = true;
      return `type ${name} = core.JSONGraph`;
    }
    if (taggedRecords.unions.has(id)) {
      return `type ${name} struct { Arm0 ${goType(def.arms[0]!, entryLoc)}; Arm1 ${goType(def.arms[1]!, entryLoc)}; Tag uint8 }`;
    }
    const recordTag = optionalPlainReferenceTag(def.arms);
    if (recordTag !== undefined) return `type ${name} = ${goType(def.arms[recordTag]!, entryLoc)}`;
    const callbackTag = optionalVoidCallbackTag(def.arms);
    if (callbackTag !== undefined)
      return `type ${name} = ${goType(def.arms[callbackTag]!, entryLoc)}`;
    const promiseTag = optionalNativePromiseTag(def.arms);
    if (promiseTag !== undefined)
      return `type ${name} = ${goType(def.arms[promiseTag]!, entryLoc)}`;
    // Use value storage; the TS union wrapper's allocation is not observable.
    const fields = [
      ...(def.arms.some((a) => a.kind === "string")
        ? [`\tText ${goType({ kind: "string" }, entryLoc)}`]
        : []),
      ...(def.arms.some((a) => a.kind === "f64") ? ["\tNumber float64"] : []),
      "\tTag uint8",
      ...(def.arms.some((a) => a.kind === "bool") ? ["\tBoolean bool"] : []),
    ];
    return [`type ${name} struct {`, ...fields, "}"].join("\n");
  });
  const recordDeclarations = [...usedRecords].map((id) => {
    const { name, shape } = record(id, entryLoc);
    const members = shape.fields.flatMap((f, index) => [
      `\tField${index} ${goType(f.type, entryLoc)}`,
      ...(callbackFieldUnion(f.type) === undefined && jsonAbsentTag(id, f.type) === undefined ? [] : [`\tField${index}Present bool`]),
    ]);
    if (recordJSON.sourceShapes.has(id)) {
      needsCore = true;
      members.push("\tJSONSource *core.JSONSourceLayout");
    }
    return [`type ${name} struct {`, ...members, "}"].join("\n");
  });
  const importPaths = [
    ...(needsConsole || entryMayThrow ? ['\t"os"'] : []),
    ...(needsCore ? ['\t"github.com/yukkes/scriptgo/packages/go-runtime/core"'] : []),
    ...(needsMicrotasks ? ['\t"github.com/yukkes/scriptgo/packages/go-runtime/eventloop"'] : []),
    ...(needsTimers ? ['\t"github.com/yukkes/scriptgo/packages/go-runtime/node/timerqueue"'] : []),
    ...(needsTicks ? ['\t"github.com/yukkes/scriptgo/packages/go-runtime/node/tickqueue"'] : []),
    ...(needsPosixPath
      ? ['\t"github.com/yukkes/scriptgo/packages/go-runtime/node/pathposix"']
      : []),
    ...(needsWin32Path
      ? ['\t"github.com/yukkes/scriptgo/packages/go-runtime/node/pathwin32"']
      : []),
    ...(needsFSRead ? ['\t"github.com/yukkes/scriptgo/packages/go-runtime/node/fsread"'] : []),
    ...(needsFSHex ? ['\t"github.com/yukkes/scriptgo/packages/go-runtime/node/fshex"'] : []),
    ...(needsFSBase64 ? ['\t"github.com/yukkes/scriptgo/packages/go-runtime/node/fsbase64"'] : []),
  ];
  const imports =
    importPaths.length > 0 ? ["", "import (", ...importPaths, ")", ""].join("\n") : "";
  const initialQueues = needsTicks
    ? `; sgTicks.${tickMode ?? fail("an unknown next-tick bootstrap mode")}(&sgMicrotasks)` +
      (needsTimers ? "; sgTimers.DrainTurns(func() { sgTicks.AfterTurn(&sgMicrotasks) })" : "")
    : needsTimers
      ? "; sgTimers.Drain(&sgMicrotasks)"
      : needsMicrotasks
        ? "; sgMicrotasks.Drain()"
        : "";
  return [
    "// Code generated by ScriptGo. DO NOT EDIT.",
    "package main",
    imports,
    ...(needsNumber ? ["func sgNumber(n float64) float64 { return n }"] : []),
    ...classDeclarations,
    ...unionDeclarations,
    ...unionEquality.values(),
    ...dynamicUnionChecks.values(),
    ...jsonRuntimeProjectors.values(),
    ...jsonRecordBoxers.values(),
    ...recordDeclarations,
    ...(needsMicrotasks ? ["var sgMicrotasks eventloop.Microtasks"] : []),
    ...(needsTimers ? ["var sgTimers timerqueue.Minimum"] : []),
    ...(needsTicks ? ["var sgTicks tickqueue.Queue"] : []),
    ...output,
    entryMayThrow
      ? `func main() { ${declarations.get(mod.entry)?.returnType.kind === "void" ? "" : "_, "}sgThrown := ${entry}(); if sgThrown != nil { _ = core.WriteProgramException(os.Stderr, sgThrown); os.Exit(1) }${initialQueues} }`
      : `func main() { ${entry}()${initialQueues} }`,
    "",
  ].join("\n");
}
