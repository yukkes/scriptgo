class Counter {
  private n = 0;
  next(): number {
    this.n += 1;
    return this.n;
  }
}

function helper(): string {
  return "counter-helper";
}

console.log("counter evaluated", helper());

export default new Counter();
