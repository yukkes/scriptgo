// Package module implements Node.js node:module (createRequire, Module).
package module

import "scriptgo/rt"

// cache is the shared CommonJS module cache (require.cache), matching Node
// where all createRequire() instances share one cache object.
var cache = rt.NewObject()

// Module implements Node.js module.Module.
type Module struct {
	Id      string
	Exports rt.Value
}

// NewModule is new Module(id, parent?).
func NewModule(id string, _ ...rt.Value) *Module {
	return &Module{Id: id, Exports: rt.NewObject()}
}

func (m *Module) GetField(name string) (rt.Value, bool) {
	switch name {
	case "id":
		return m.Id, true
	case "exports":
		return m.Exports, true
	}
	return nil, false
}

func (m *Module) SetField(name string, v rt.Value) bool {
	switch name {
	case "id":
		m.Id = rt.ToString(v)
		return true
	case "exports":
		m.Exports = v
		return true
	}
	return false
}

// RequireFunc represents a Node.js createRequire() return value.
type RequireFunc struct {
	BaseURL string
	Cache   *rt.Object
}

func (r *RequireFunc) Resolve(id string) string {
	rt.Throw(rt.NewError("Cannot resolve native module in scriptgo: " + id))
	return ""
}

func CreateRequire(url rt.Value) *RequireFunc {
	return &RequireFunc{BaseURL: rt.ToString(url), Cache: cache}
}

func (r *RequireFunc) GetField(name string) (rt.Value, bool) {
	if name == "cache" {
		return r.Cache, true
	}
	return nil, false
}

func (r *RequireFunc) SetField(string, rt.Value) bool { return false }

// Call is require(id): checks require.cache and built-in modules; native
// modules not pre-populated in cache fail the way a missing module does in Node.
func (r *RequireFunc) Call(args ...rt.Value) rt.Value {
	id := ""
	if len(args) > 0 {
		id = rt.ToString(args[0])
	}
	if r != nil && r.Cache != nil && r.Cache.Has(id) {
		entry := rt.GetProp(r.Cache, id)
		if !rt.IsNullish(entry) {
			if m, ok := entry.(*Module); ok {
				return m.Exports
			}
			return rt.GetProp(entry, "exports")
		}
	}
	if m, ok := rt.BuiltinModule(id); ok {
		return m
	}
	e := rt.NewError("Cannot find module '" + id + "'")
	e.Code = "MODULE_NOT_FOUND"
	rt.Throw(e)
	return rt.Undefined
}
