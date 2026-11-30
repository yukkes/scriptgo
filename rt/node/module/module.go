// Package module implements Node.js node:module (createRequire).
package module

import (
	"strings"

	"scriptgo/rt"
	nodefs "scriptgo/rt/node/fs"
	nodepath "scriptgo/rt/node/path"
)

// RequireFunc represents a Node.js createRequire() return value.
type RequireFunc struct {
	BaseURL string
}

func (r *RequireFunc) Resolve(id string, _ ...rt.Value) string {
	rt.Throw(codedError("Cannot find module '"+id+"'", "MODULE_NOT_FOUND"))
	return ""
}

func codedError(msg, code string) *rt.Error {
	e := rt.NewError(msg)
	e.Code = code
	return e
}

// builtins are the Node modules a compiled program can require at runtime.
var builtins = map[string]func() rt.Value{
	"fs": func() rt.Value {
		return rt.NewObject(
			"readFileSync", nodefs.ReadFileSync, "writeFileSync", nodefs.WriteFileSync,
			"existsSync", nodefs.ExistsSync, "statSync", nodefs.StatSync, "lstatSync", nodefs.LstatSync,
			"readdirSync", nodefs.ReaddirSync, "mkdirSync", nodefs.MkdirSync, "rmSync", nodefs.RmSync,
			"unlinkSync", nodefs.UnlinkSync, "renameSync", nodefs.RenameSync, "realpathSync", nodefs.RealpathSync,
			"appendFileSync", nodefs.AppendFileSync, "copyFileSync", nodefs.CopyFileSync,
			"constants", nodefs.Constants,
		)
	},
	"path": func() rt.Value { return nodepath.Default },
}

// Call is require(id): Node built-ins are available; packages are not.
func (r *RequireFunc) Call(id string) rt.Value {
	name := strings.TrimPrefix(id, "node:")
	if mk, ok := builtins[name]; ok {
		return mk()
	}
	if ns, ok := rt.BuiltinModule(name); ok {
		return ns
	}
	rt.Throw(codedError("Cannot find module '"+id+"' (dynamic require is not available in scriptgo binaries)", "MODULE_NOT_FOUND"))
	return rt.Undefined
}

// CallValue lets the require function be invoked as a dynamic value.
func (r *RequireFunc) CallValue(args ...rt.Value) rt.Value {
	id := ""
	if len(args) > 0 {
		id = rt.ToString(args[0])
	}
	return r.Call(id)
}

func (r *RequireFunc) HasMethod(name string) bool { return name == "resolve" }

func (r *RequireFunc) CallMethod(name string, args ...rt.Value) (rt.Value, bool) {
	if name == "resolve" {
		id := ""
		if len(args) > 0 {
			id = rt.ToString(args[0])
		}
		return r.Resolve(id), true
	}
	return nil, false
}

func CreateRequire(url rt.Value) *RequireFunc {
	return &RequireFunc{BaseURL: rt.ToString(url)}
}
