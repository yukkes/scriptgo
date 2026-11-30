package rt

import "strings"

var builtinModules = map[string]func() Value{}

// RegisterBuiltinModule makes a Node built-in module available to dynamic
// import() and require() under name (without the "node:" prefix).
func RegisterBuiltinModule(name string, ns func() Value) { builtinModules[name] = ns }

// BuiltinModule returns the namespace object of a registered built-in module.
func BuiltinModule(spec string) (Value, bool) {
	if mk, ok := builtinModules[strings.TrimPrefix(spec, "node:")]; ok {
		return mk(), true
	}
	return nil, false
}

// DynamicImport is import(spec) for a specifier known only at run time: Node
// built-ins resolve; anything else rejects like a missing module.
func DynamicImport(spec string) *Promise[Value] {
	if ns, ok := BuiltinModule(spec); ok {
		return PromiseResolve(ns)
	}
	e := NewError("Cannot find module '" + spec + "' (dynamic import is not available in scriptgo binaries)")
	e.Code = "ERR_MODULE_NOT_FOUND"
	return PromiseReject[Value](e)
}
