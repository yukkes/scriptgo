function divide(a: number, b: number): number {
  if (b === 0) throw new Error("division by zero");
  return a / b;
}

function attempt(a: number, b: number): string {
  let result = "";
  try {
    result = `ok ${divide(a, b)}`;
  } catch (e) {
    if (e instanceof Error) result = `failed: ${e.message}`;
    else result = "failed";
  } finally {
    console.log("attempted", a, b);
  }
  return result;
}

console.log(attempt(6, 3));
console.log(attempt(1, 0));

function grade(score: number): string {
  switch (Math.floor(score / 10)) {
    case 10:
    case 9:
      return "A";
    case 8:
      return "B";
    default:
      return "C";
  }
}
console.log([95, 81, 40].map((s) => grade(s)).join(""));

function makeCounter(): () => number {
  let count = 0;
  return () => {
    count += 1;
    return count;
  };
}
const next = makeCounter();
next();
next();
console.log("counter", next());

let i = 0;
do {
  i += 3;
} while (i < 10);
console.log("do-while", i);
