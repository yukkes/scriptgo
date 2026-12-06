// Enums: numeric (auto-increment, explicit, computed), string, heterogeneous,
// reverse mapping, const enums, merged declarations, enums as values and types.
enum Color { Red, Green = 5, Blue }
enum Dir { Up = "UP", Down = "DOWN" }
enum Flags { None = 0, A = 1 << 0, B = 1 << 1, AB = A | B, C = "abc".length }
const enum Small { X = 1, Y = X * 10 }
enum Mixed { No = 0, Yes = "yes" }
enum Merged { First = 1 }
enum Merged { Second = 2 }

function colorName(c: Color): string {
	switch (c) {
		case Color.Red: return "red";
		case Color.Green: return "green";
		default: return "other:" + c;
	}
}
console.log(Color.Red, Color.Green, Color.Blue, Color[5], Color[Color.Blue]);
console.log(Dir.Up, Dir.Down, colorName(Color.Green), colorName(Color.Blue));
console.log(Flags.AB, Flags.C, (Flags.A | Flags.B) === Flags.AB, Flags[3]);
console.log(Small.X, Small.Y, Small["Y"]);
console.log(Mixed.No, Mixed.Yes, Mixed[0]);
console.log(Merged.First, Merged.Second, Merged[2]);
console.log(Object.keys(Color).join(","), JSON.stringify(Dir));
const e: typeof Color = Color;
console.log(e.Blue, Object.values(Dir).join("|"));
function local() {
	enum L { P = 3, Q }
	return L.Q + L[3];
}
console.log(local());
let d: Dir = Dir.Up;
if (Math.random() >= 0) d = Dir.Down;
console.log(d === Dir.Down, typeof Color.Red, typeof Dir.Up);
const list: Color[] = [Color.Blue, Color.Red];
console.log(list.map((c) => Color[c]).join(","));
