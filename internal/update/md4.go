package update

import (
	"encoding/binary"
	"math/bits"
)

func md4Sum(data []byte) [16]byte {
	n := len(data)
	padded := make([]byte, ((n+9+63)/64)*64)
	copy(padded, data)
	padded[n] = 0x80
	binary.LittleEndian.PutUint64(padded[len(padded)-8:], uint64(n)*8)
	a0, b0, c0, d0 := uint32(0x67452301), uint32(0xefcdab89), uint32(0x98badcfe), uint32(0x10325476)
	for off := 0; off < len(padded); off += 64 {
		var x [16]uint32
		for i := range x {
			x[i] = binary.LittleEndian.Uint32(padded[off+i*4:])
		}
		a, b, c, d := a0, b0, c0, d0
		f := func(x, y, z uint32) uint32 { return x&y | ^x&z }
		g := func(x, y, z uint32) uint32 { return x&y | x&z | y&z }
		h := func(x, y, z uint32) uint32 { return x ^ y ^ z }
		for i := 0; i < 16; i++ {
			s := []int{3, 7, 11, 19}[i%4]
			a = bits.RotateLeft32(a+f(b, c, d)+x[i], s)
			a, b, c, d = d, a, b, c
		}
		for i := 0; i < 16; i++ {
			k := (i%4)*4 + i/4
			s := []int{3, 5, 9, 13}[i%4]
			a = bits.RotateLeft32(a+g(b, c, d)+x[k]+0x5a827999, s)
			a, b, c, d = d, a, b, c
		}
		order := [16]int{0, 8, 4, 12, 2, 10, 6, 14, 1, 9, 5, 13, 3, 11, 7, 15}
		for i := 0; i < 16; i++ {
			s := []int{3, 9, 11, 15}[i%4]
			a = bits.RotateLeft32(a+h(b, c, d)+x[order[i]]+0x6ed9eba1, s)
			a, b, c, d = d, a, b, c
		}
		a0 += a
		b0 += b
		c0 += c
		d0 += d
	}
	var out [16]byte
	binary.LittleEndian.PutUint32(out[0:], a0)
	binary.LittleEndian.PutUint32(out[4:], b0)
	binary.LittleEndian.PutUint32(out[8:], c0)
	binary.LittleEndian.PutUint32(out[12:], d0)
	return out
}
