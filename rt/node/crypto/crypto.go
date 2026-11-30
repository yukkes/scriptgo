// Package crypto implements Node.js node:crypto.
package nodecrypto

import (
	"crypto/hmac"
	"crypto/md5"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha512"
	"crypto/subtle"
	"fmt"
	"hash"
	"strings"

	"scriptgo/rt"
)

type Hash struct {
	h hash.Hash
}

func newHasher(alg string) func() hash.Hash {
	switch strings.ToLower(alg) {
	case "sha256", "sha-256":
		return sha256.New
	case "sha512", "sha-512":
		return sha512.New
	case "sha1", "sha-1":
		return sha1.New
	case "md5":
		return md5.New
	}
	rt.Throw(rt.NewError("Digest method not supported: " + alg))
	return nil
}

func CreateHash(alg string) *Hash {
	return &Hash{h: newHasher(alg)()}
}

func CreateHmac(alg string, key rt.Value) *Hash {
	var kb []byte
	switch k := key.(type) {
	case string:
		kb = []byte(k)
	case *rt.Bytes:
		kb = k.Data
	default:
		kb = []byte(rt.ToString(key))
	}
	return &Hash{h: hmac.New(newHasher(alg), kb)}
}

func (h *Hash) Update(data rt.Value, encoding ...string) *Hash {
	switch x := data.(type) {
	case string:
		if len(encoding) > 0 && (encoding[0] == "base64" || encoding[0] == "hex") {
			_, _ = h.h.Write(rt.BufferFrom(x, encoding[0]).Data)
		} else {
			_, _ = h.h.Write([]byte(x))
		}
	case *rt.Bytes:
		_, _ = h.h.Write(x.Data)
	default:
		_, _ = h.h.Write([]byte(rt.ToString(data)))
	}
	return h
}

func (h *Hash) Digest(encoding ...string) rt.Value {
	sum := h.h.Sum(nil)
	b := rt.BytesFromSlice(sum, true)
	if len(encoding) > 0 && encoding[0] != "" {
		return b.ToString(encoding[0])
	}
	return b
}

func RandomBytes(size float64) *rt.Bytes {
	n := int(size)
	if n < 0 {
		n = 0
	}
	b := make([]byte, n)
	_, err := rand.Read(b)
	rt.Must0(err)
	return rt.BytesFromSlice(b, true)
}

// GetRandomValues implements Web Crypto `crypto.getRandomValues(typedArray)`.
func GetRandomValues(arr rt.Value) rt.Value {
	if b, ok := arr.(*rt.Bytes); ok && b != nil {
		_, err := rand.Read(b.Data)
		rt.Must0(err)
		return b
	}
	return arr
}

// SubtleDigest implements Web Crypto `crypto.subtle.digest(alg, data)`.
func SubtleDigest(alg rt.Value, data rt.Value) *rt.Promise[*rt.Bytes] {
	return rt.Async(func() (*rt.Bytes, error) {
		algName := rt.ToString(alg)
		if obj, ok := alg.(*rt.Object); ok {
			algName = rt.ToString(obj.Get("name"))
		}
		h := CreateHash(algName)
		h.Update(data)
		return h.Digest().(*rt.Bytes), nil
	})
}

var webCryptoObj = func() *rt.Object {
	subtleObj := rt.NewObject(
		"digest", func(args ...rt.Value) rt.Value {
			var a, d rt.Value
			if len(args) > 0 {
				a = args[0]
			}
			if len(args) > 1 {
				d = args[1]
			}
			return SubtleDigest(a, d)
		},
	)
	return rt.NewObject(
		"getRandomValues", func(args ...rt.Value) rt.Value {
			if len(args) > 0 {
				return GetRandomValues(args[0])
			}
			return rt.Undefined
		},
		"randomUUID", func(args ...rt.Value) rt.Value {
			return RandomUUID()
		},
		"subtle", subtleObj,
	)
}()

// WebCrypto returns the global Web Crypto object (`globalThis.crypto`).
func WebCrypto() *rt.Object { return webCryptoObj }

func RandomUUID(_ ...rt.Value) string {
	var u [16]byte
	_, err := rand.Read(u[:])
	rt.Must0(err)
	u[6] = (u[6] & 0x0f) | 0x40
	u[8] = (u[8] & 0x3f) | 0x80
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x", u[0:4], u[4:6], u[6:8], u[8:10], u[10:16])
}

func TimingSafeEqual(a, b *rt.Bytes) bool {
	if a == nil || b == nil || len(a.Data) != len(b.Data) {
		rt.Throw(rt.NewTypeError("Input buffers must have the same byte length"))
	}
	return subtle.ConstantTimeCompare(a.Data, b.Data) == 1
}

func init() {
	// globalThis.crypto is the Web Crypto object, as in Node.
	rt.GlobalThis.Put("crypto", webCryptoObj)
	rt.RegisterBuiltinModule("crypto", func() rt.Value {
		return rt.NewObject("randomUUID", RandomUUID, "webcrypto", webCryptoObj)
	})
}
