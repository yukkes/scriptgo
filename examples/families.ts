// interfaceFamilies: sub-interfaces share their root ancestor's struct; the
// members a sub-interface adds are kept as undeclared properties.
interface Base { version: string }
interface Sub extends Base { extra: number; more?: string }
interface Other extends Base { flag: boolean }

function make(kind: number): Base {
	if (kind === 0) {
		const s: Sub = { version: "v1", extra: 2, more: "m" };
		return s;
	}
	const extra = 7;
	const o: Other & { extra: number } = { ...{ version: "v2" }, flag: true, extra };
	return o;
}
const a = make(0) as Sub;
console.log("family-literal", a.version, a.extra, a.more, JSON.stringify(a));
const b = make(1) as Other & { extra: number };
console.log("family-spread", b.version, b.flag, b.extra, JSON.stringify(b));
a.extra = 5;
console.log("family-set", a.extra, Object.keys(a).join(","));

// A union of one family's interfaces is the family's struct; members the
// family's shared bases declare are fields.
interface Item extends Base { kind: number; parent?: Item }
interface Leaf extends Item { kind: 1; text: string }
interface Branch extends Item { kind: 2; items: Item[] }
type AnyItem = Leaf | Branch;
function describe(x: AnyItem): string {
	return x.kind === 1 ? "leaf:" + x.text : "branch:" + x.items.length;
}
const leaf: Leaf = { version: "v", kind: 1, text: "t" };
const branch: Branch = { version: "v", kind: 2, items: [leaf] };
leaf.parent = branch;
console.log("family-union", describe(leaf), describe(branch), leaf.parent === branch, Object.keys(leaf).join(","));

// Family members disagreeing on a shared base property's type (Opts=='2'),
// plus primitive-as-HasLength conversion.
interface ValHolder extends Item { payload?: string | number }
interface StrItem extends ValHolder { kind: 3; payload: string }
interface NumItem extends ValHolder { kind: 4; payload: number }
function getItem(): ValHolder { return { version: "v", kind: 3 }; }
const vh = getItem();
const rawItem: any = { version: "v", kind: 3 };
const fromDyn: ValHolder = rawItem;
const beforeKeys = Object.keys(fromDyn).join(",");
((): ValHolder => vh)().payload = undefined;
const spreadVh: ValHolder = { ...vh };
interface HasLength { length: number }
const anyStr: any = "hello";
const hl: HasLength = anyStr;
console.log("family-opts2", beforeKeys, "payload" in fromDyn, "payload" in vh, "payload" in spreadVh, hl.length);
