// TS 5.2 `using`: LIFO disposal, null resources, and SuppressedError when a disposer throws.
const log: string[] = [];
function res(n: string, failDispose = false) {
  return { [Symbol.dispose]() { log.push("d:" + n); if (failDispose) throw new Error("dispose-" + n); } };
}
function a() {
  using x = res("x");
  using y = null;
  using z = res("z");
  log.push("body");
}
a();
function b() {
  using x = res("x", true);
  throw new Error("body");
}
try { b(); } catch (e: any) { log.push((e.error?.message) + ":" + (e.suppressed?.message)); }
function c() {
  using x = res("x", true);
  using y = res("y", true);
}
try { c(); } catch (e: any) { log.push((e.error?.message) + ":" + (e.suppressed?.message)); }
function d(): number {
  using x = res("ret");
  return log.length;
}
log.push("len" + d());
console.log(log.join(","));
