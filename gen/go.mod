// The module path sits under github.com/microsoft/typescript-go so this module
// may import typescript-go's internal packages, the way oxc-project/tsgolint's
// shim modules do. Nothing here is published under that path.
module github.com/microsoft/typescript-go/shim/scriptgo

go 1.27.0
