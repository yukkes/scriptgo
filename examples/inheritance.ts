class Shape {
  constructor(public name: string) {}

  area(): number {
    return 0;
  }

  describe(): string {
    return `${this.name} with area ${this.area()}`;
  }

  get kind(): string {
    return "shape";
  }
}

class Rect extends Shape {
  sides = 4;
  constructor(
    public w: number,
    public h: number,
  ) {
    super("rect");
  }

  area(): number {
    return this.w * this.h;
  }

  get kind(): string {
    return "rect:" + super.describe();
  }
}

class Square extends Rect {
  constructor(side: number) {
    super(side, side);
    this.name = "square";
  }

  area(): number {
    return super.area() + 0;
  }
}

class Circle extends Shape {
  constructor(public r: number) {
    super("circle");
  }

  area(): number {
    return Math.round(Math.PI * this.r * this.r);
  }
}

const shapes: Shape[] = [new Rect(2, 3), new Square(4), new Circle(1), new Shape("blob")];
for (const s of shapes) {
  console.log(s.describe(), s.kind, s instanceof Rect, s instanceof Square, s.name);
}
console.log(new Square(2));
let total = 0;
for (const s of shapes) total += s.area();
console.log("total", total);
