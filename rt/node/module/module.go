// Package module implements Node.js node:module (createRequire).
package module

import "scriptgo/rt"

// RequireFunc represents a Node.js createRequire() return value.
type RequireFunc struct {
	BaseURL string
}

func (r *RequireFunc) Resolve(id string) string {
	rt.Throw(rt.NewError("Cannot resolve native module in scriptgo: " + id))
	return ""
}

func CreateRequire(url rt.Value) *RequireFunc {
	return &RequireFunc{BaseURL: rt.ToString(url)}
}

// Call is require(id): native modules cannot be loaded from a compiled
// binary, so require fails the way a missing module does in Node.
func (r *RequireFunc) Call(args ...rt.Value) rt.Value {
	id := ""
	if len(args) > 0 {
		id = rt.ToString(args[0])
	}
	if m, ok := rt.BuiltinModule(id); ok {
		return m
	}
	e := rt.NewError("Cannot find module '" + id + "'")
	e.Code = "MODULE_NOT_FOUND"
	rt.Throw(e)
	return rt.Undefined
}
