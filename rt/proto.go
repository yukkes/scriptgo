package rt

// ThisFunc is a function that reads `this`: a class method taken from the
// class's prototype (Reflect.get(C.prototype, "m"), C.prototype.m), whose
// body runs on whatever object it is called with. f.call(obj, ...),
// f.apply(obj, args), f.bind(obj) and obj.m(...) for an object holding it
// pass obj as this; a plain call passes undefined.
type ThisFunc func(this Value, args ...Value) Value

// Proto is C.prototype for a class whose methods the program takes from the
// prototype: its members are the methods, each a ThisFunc. Members assigned
// to it (a test replacing a prototype method) are kept too.
type Proto struct {
	name    string
	methods map[string]ThisFunc
	extra   map[string]Value
}

// NewProto is the prototype object of class name with the given methods.
func NewProto(name string, methods map[string]ThisFunc) *Proto {
	return &Proto{name: name, methods: methods}
}

func (p *Proto) GetField(name string) (Value, bool) {
	if v, ok := p.extra[name]; ok {
		return v, true
	}
	if m, ok := p.methods[name]; ok {
		return m, true
	}
	return nil, false
}

func (p *Proto) SetField(name string, v Value) bool {
	if p.extra == nil {
		p.extra = map[string]Value{}
	}
	p.extra[name] = v
	return true
}

func (p *Proto) JSString() string { return "[object Object]" }

// callThis calls fn with this when fn reads this (a ThisFunc), else as a
// plain function.
func callThis(fn Value, this Value, args []Value) Value {
	if f, ok := fn.(ThisFunc); ok {
		return f(this, args...)
	}
	return CallDynamic(fn, args...)
}

// IncProp is obj.name++ (post) or ++obj.name on a dynamic object, by delta
// (-1 for --): the old or the new number.
func IncProp(obj Value, name string, delta float64, post bool) float64 {
	old := ToNumber(GetProp(obj, name))
	SetProp(obj, name, old+delta)
	if post {
		return old
	}
	return old + delta
}

// IncIndex is obj[key]++ or ++obj[key] on a dynamic object.
func IncIndex(obj, key Value, delta float64, post bool) float64 {
	old := ToNumber(GetIndex(obj, key))
	SetIndex(obj, key, old+delta)
	if post {
		return old
	}
	return old + delta
}
