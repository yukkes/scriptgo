package rt

// NewProxy returns a minimal JS Proxy wrapper (forwarding property access via handler traps when present).
type Proxy struct {
	Target  Value
	Handler Value
}

func NewProxy(target, handler Value) *Proxy {
	return &Proxy{Target: target, Handler: handler}
}

func (p *Proxy) GetField(name string) (Value, bool) {
	if !IsNullish(p.Handler) && HasProp(p.Handler, "get") {
		trap := GetProp(p.Handler, "get")
		if !IsNullish(trap) {
			return CallDynamic(trap, p.Target, name, p), true
		}
	}
	return GetProp(p.Target, name), true
}

// selfKey is a property name no program uses: reading it gives the value
// itself, so a Proxy whose get trap forwards to an object (Pi's theme
// proxy) yields that object.
const selfKey = "\x00scriptgo:self"

// ViewAs is the object behind the proxy, for a typed view (rt.As).
func (p *Proxy) ViewAs(zero any) (Value, bool) {
	v, _ := p.GetField(selfKey)
	if IsNullish(v) || v == Value(p) {
		return nil, false
	}
	return v, true
}

func (p *Proxy) SetField(name string, v Value) bool {
	if !IsNullish(p.Handler) && HasProp(p.Handler, "set") {
		trap := GetProp(p.Handler, "set")
		if !IsNullish(trap) {
			return Truthy(CallDynamic(trap, p.Target, name, v, p))
		}
	}
	SetProp(p.Target, name, v)
	return true
}

// reflectNS is the global Reflect object, used dynamically.
type reflectNS struct{}

// Reflect is the global Reflect namespace.
var Reflect = &reflectNS{}

func (*reflectNS) HasMethod(name string) bool {
	switch name {
	case "get", "set", "has", "ownKeys", "apply", "deleteProperty", "getPrototypeOf", "defineProperty", "construct":
		return true
	}
	return false
}

func (*reflectNS) CallMethod(name string, args ...Value) (Value, bool) {
	arg := func(i int) Value {
		if i < len(args) {
			return args[i]
		}
		return Undefined
	}
	switch name {
	case "get":
		return GetIndex(arg(0), arg(1)), true
	case "construct":
		// A class value is its constructor function.
		return CallDynamic(arg(0), IterValues(arg(1))...), true
	case "set":
		SetIndex(arg(0), arg(1), arg(2))
		return true, true
	case "has":
		return HasProp(arg(0), ToString(arg(1))), true
	case "ownKeys":
		return NewArray(ToValues(ObjectKeys(arg(0)).Items)...), true
	case "apply":
		return CallDynamic(arg(0), IterValues(arg(2))...), true
	case "deleteProperty":
		return DeleteProp(arg(0), ToString(arg(1))), true
	case "getPrototypeOf":
		return Null, true
	case "defineProperty":
		SetProp(arg(0), ToString(arg(1)), GetProp(arg(2), "value"))
		return true, true
	}
	return nil, false
}
