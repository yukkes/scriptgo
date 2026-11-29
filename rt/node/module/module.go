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
