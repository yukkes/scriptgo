// Date: local-time fields, UTC, setters, invalid dates, string and JSON forms.
const d = new Date(2026, 2, 28, 14, 32, 5, 7);
console.log(d.getFullYear(), d.getMonth(), d.getDate(), d.getDay(), d.getHours(), d.getMinutes(), d.getSeconds(), d.getMilliseconds());
console.log(d.toISOString(), d.getTime(), d.getTimezoneOffset());
console.log(d.getUTCHours(), d.getUTCDate(), d.toUTCString());
console.log(String(d), "|", d.toDateString(), "|", d.toTimeString());
console.log(d.toLocaleString(), "|", d.toLocaleDateString(), "|", d.toLocaleTimeString());
const iso = new Date("2026-03-28T05:32:00.000Z");
console.log(iso.getHours(), iso.getDate(), new Date(iso).getTime() === iso.getTime());
const bad = new Date("not a date");
console.log(bad.getTime(), String(bad), JSON.stringify({ bad, d }), isNaN(bad.getTime()));
try { bad.toISOString(); } catch (e) { console.log((e as Error).name, (e as Error).message); }
console.log(new Date(2026, 0, 31 + 1).getMonth(), new Date(99, 0).getFullYear(), new Date(2026, 13, 1).getFullYear());
const s = new Date(2026, 0, 15, 10);
s.setDate(31);
s.setHours(25, 30);
s.setMonth(1);
console.log(s.getFullYear(), s.getMonth(), s.getDate(), s.getHours(), s.getMinutes());
s.setTime(0);
console.log(s.toISOString(), Date.UTC(2026, 2, 28), new Date(Date.UTC(2000, 0)).toISOString());
console.log(new Date(8.64e15 + 1).getTime(), new Date(0) < new Date(1), +new Date(5));

// Inspect and toJSON.
const d2 = new Date(2026, 2, 28, 14, 32, 5, 7);
console.log(d2, [d2], { d: d2 }, new Date(NaN));
console.log(`${d2}`, d2 + "", JSON.stringify([d2]));
const withJSON = { toJSON: () => "custom", x: 1 };
class Money {
	amount: number;
	constructor(amount: number) {
		this.amount = amount;
	}
	toJSON() {
		return "$" + this.amount;
	}
}
console.log(JSON.stringify({ withJSON, m: new Money(3) }));
