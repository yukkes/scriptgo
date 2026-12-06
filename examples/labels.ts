// Labeled statements: break/continue to outer loops, break out of a block.
const out: string[] = [];
outer: for (let i = 0; i < 3; i++) {
	for (let j = 0; j < 3; j++) {
		if (j === 1) continue outer;
		if (i === 2) break outer;
		out.push(`${i}${j}`);
	}
}
let k = 0;
loop: while (true) {
	k++;
	switch (k) {
		case 3: break loop;
		default: continue loop;
	}
}
out.push("k" + k);
block: {
	out.push("in");
	if (k > 1) break block;
	out.push("never");
}
function find(grid: number[][], x: number): string {
	let found = "none";
	search: for (const row of grid) {
		for (const v of row) {
			if (v === x) { found = "row" + row[0]; break search; }
		}
	}
	return found;
}
out.push(find([[1, 2], [3, 4]], 4));
let n = 0;
dl: do { n++; if (n < 3) continue dl; break dl; } while (true);
out.push("n" + n);
unused: for (let i = 0; i < 1; i++) out.push("u");
console.log(out.join(","));
function kind(x: number): string {
	switch (x) {
		case 1: return "one";
		case 2:
		case 3:
		default: return "many:" + x;
	}
}
console.log(kind(1), kind(2), kind(9));

// switch on function values: cases compare by identity.
{
	const enter = () => 1, leave = () => 2, other = () => 3;
	const states: (() => number)[] = [leave, other, enter];
	for (const st of states) {
		switch (st) {
			case enter: console.log("fn-switch enter", st()); break;
			case leave: console.log("fn-switch leave", st()); break;
			default: console.log("fn-switch other", st());
		}
	}
}
