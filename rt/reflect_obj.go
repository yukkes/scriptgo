package rt

func argAt(args []Value, i int) Value {
	if i < len(args) {
		return args[i]
	}
	return Undefined
}

// Reflect is the global Reflect namespace.
var Reflect = NewObject(
	"get", func(args ...Value) Value {
		return GetProp(argAt(args, 0), ToString(argAt(args, 1)))
	},
	"set", func(args ...Value) Value {
		SetProp(argAt(args, 0), ToString(argAt(args, 1)), argAt(args, 2))
		return true
	},
	"has", func(args ...Value) Value {
		return HasProp(argAt(args, 0), ToString(argAt(args, 1)))
	},
	"apply", func(args ...Value) Value {
		var list []Value
		if al, ok := argAt(args, 2).(arrayLike); ok {
			list = al.inspectValues()
		}
		return CallDynamic(argAt(args, 0), list...)
	},
	"getPrototypeOf", func(args ...Value) Value {
		return ObjectGetPrototypeOf(argAt(args, 0))
	},
	"ownKeys", func(args ...Value) Value {
		return ObjectKeys(argAt(args, 0))
	},
	"deleteProperty", func(args ...Value) Value {
		return DeleteProp(argAt(args, 0), ToString(argAt(args, 1)))
	},
	"defineProperty", func(args ...Value) Value {
		ObjectDefineProperty(argAt(args, 0), argAt(args, 1), argAt(args, 2))
		return true
	},
)

// BlobConstructor is the global Blob used as a value (new Blob(parts, options)).
func BlobConstructor(args ...Value) Value {
	b := NewBlob(argAt(args, 0))
	if len(args) > 1 && !IsNullish(args[1]) {
		if t := GetProp(args[1], "type"); !IsNullish(t) {
			b.Type = ToString(t)
		}
	}
	return b
}
