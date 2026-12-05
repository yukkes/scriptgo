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
