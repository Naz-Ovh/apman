package squashfs

import (
	"encoding/binary"
	"fmt"
	"io"
	"io/fs"
	"sort"
)

var le = binary.LittleEndian

func (f *FS) inode(ref uint64) (*node, error) {
	off := ref >> 16
	if off > f.used || f.inodes > f.used-off {
		return nil, fmt.Errorf("squashfs: invalid inode reference")
	}
	r := &metaReader{f: f, pos: f.inodes + off, off: int(ref & 0xffff)}
	h := make([]byte, 16)
	if _, e := io.ReadFull(r, h); e != nil {
		return nil, e
	}
	n := &node{typ: le.Uint16(h), mode: fs.FileMode(le.Uint16(h[2:]) & 07777), mtime: le.Uint32(h[8:])}
	var b []byte
	switch n.typ {
	case 1:
		b = make([]byte, 16)
		n.mode |= fs.ModeDir
	case 8:
		b = make([]byte, 24)
		n.mode |= fs.ModeDir
	case 2:
		b = make([]byte, 16)
	case 9:
		b = make([]byte, 40)
	case 3, 10:
		b = make([]byte, 8)
		n.mode |= fs.ModeSymlink
	case 4, 11:
		n.mode |= fs.ModeDevice
	case 5, 12:
		n.mode |= fs.ModeDevice | fs.ModeCharDevice
	case 6, 13:
		n.mode |= fs.ModeNamedPipe
	case 7, 14:
		n.mode |= fs.ModeSocket
	default:
		return nil, fmt.Errorf("squashfs: invalid inode type")
	}
	if _, e := io.ReadFull(r, b); e != nil {
		return nil, e
	}
	switch n.typ {
	case 1:
		n.dirStart = le.Uint32(b)
		n.size = uint64(le.Uint16(b[8:]))
		n.dirOff = le.Uint16(b[10:])
	case 8:
		n.size = uint64(le.Uint32(b[4:]))
		n.dirStart = le.Uint32(b[8:])
		n.dirOff = le.Uint16(b[18:])
	case 2:
		n.start = uint64(le.Uint32(b))
		n.fragment = le.Uint32(b[4:])
		n.fragOff = le.Uint32(b[8:])
		n.size = uint64(le.Uint32(b[12:]))
	case 9:
		n.start = le.Uint64(b)
		n.size = le.Uint64(b[8:])
		n.fragment = le.Uint32(b[28:])
		n.fragOff = le.Uint32(b[32:])
	case 3, 10:
		size := le.Uint32(b[4:])
		if size > 4096 {
			return nil, fmt.Errorf("squashfs: symlink too long")
		}
		v := make([]byte, size)
		if _, e := io.ReadFull(r, v); e != nil {
			return nil, e
		}
		n.target = string(v)
		n.size = uint64(size)
	}
	if n.mode.IsDir() {
		if n.size > 2<<20 || n.size > f.used {
			return nil, fmt.Errorf("squashfs: invalid directory size")
		}
		return n, nil
	}
	if n.typ == 2 || n.typ == 9 {
		if n.size > 1<<40 {
			return nil, fmt.Errorf("squashfs: invalid file size")
		}
		count := n.size / uint64(f.block)
		if n.fragment == 0xffffffff && n.size%uint64(f.block) != 0 {
			count++
		}
		if f.dirs < f.inodes {
			return nil, fmt.Errorf("squashfs: invalid file inode")
		}
		maxBlocks := (f.dirs-f.inodes)/3 + 1
		if maxBlocks <= ^uint64(0)/8192 && count*4 > maxBlocks*8192 {
			return nil, fmt.Errorf("squashfs: invalid file inode")
		}
		n.blocks = make([]uint32, int(count))
		for i := range n.blocks {
			var v [4]byte
			if _, e := io.ReadFull(r, v[:]); e != nil {
				return nil, e
			}
			n.blocks[i] = le.Uint32(v[:])
		}
	}
	return n, nil
}
func (f *FS) list(n *node) ([]entry, error) {
	if !n.mode.IsDir() {
		return nil, fs.ErrInvalid
	}
	if n.size <= 3 {
		return []entry{}, nil
	}
	size := n.size - 3
	if uint64(n.dirStart) > f.used || f.dirs > f.used-uint64(n.dirStart) {
		return nil, fmt.Errorf("squashfs: invalid directory")
	}
	r := &metaReader{f: f, pos: f.dirs + uint64(n.dirStart), off: int(n.dirOff)}
	data := make([]byte, int(size))
	if _, e := io.ReadFull(r, data); e != nil {
		return nil, e
	}
	var out []entry
	for p := 0; p < len(data); {
		if len(data)-p < 12 {
			return nil, fmt.Errorf("squashfs: truncated directory")
		}
		count := uint64(le.Uint32(data[p:])) + 1
		start := le.Uint32(data[p+4:])
		p += 12
		if count > 256 || count > uint64((len(data)-p)/8) {
			return nil, fmt.Errorf("squashfs: invalid directory")
		}
		for i := uint64(0); i < count; i++ {
			if len(data)-p < 8 {
				return nil, io.ErrUnexpectedEOF
			}
			offset := le.Uint16(data[p:])
			length := int(le.Uint16(data[p+6:])) + 1
			p += 8
			if length > 256 || length > len(data)-p {
				return nil, fmt.Errorf("squashfs: invalid directory")
			}
			name := string(data[p : p+length])
			p += length
			if !fs.ValidPath(name) || name == "." {
				return nil, fmt.Errorf("squashfs: invalid name")
			}
			ref := uint64(start)<<16 | uint64(offset)
			child, e := f.inode(ref)
			if e != nil {
				return nil, e
			}
			out = append(out, entry{info{name, child}, ref})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name() < out[j].Name() })
	return out, nil
}
func (f *FS) blockData(pos uint64, v uint32) ([]byte, error) {
	size := uint64(v & 0xffffff)
	if size > uint64(f.block) {
		return nil, fmt.Errorf("squashfs: invalid data size")
	}
	b, e := f.readAt(pos, size)
	if e != nil {
		return nil, e
	}
	if v&0x1000000 == 0 {
		return f.decompress(b, int(f.block))
	}
	return b, nil
}
func (f *FS) data(n *node) ([]byte, error) {
	out := make([]byte, int(n.size))
	pos := n.start
	written := 0
	for _, v := range n.blocks {
		expected := int(f.block)
		if expected > len(out)-written {
			expected = len(out) - written
		}
		size := uint64(v & 0xffffff)
		if size > 0 {
			b, e := f.blockData(pos, v)
			if e != nil {
				return nil, e
			}
			if len(b) != expected {
				return nil, fmt.Errorf("squashfs: invalid block length")
			}
			copy(out[written:], b)
		}
		if pos > f.used || size > f.used-pos {
			return nil, fmt.Errorf("squashfs: invalid block position")
		}
		pos += size
		written += expected
	}
	if written < len(out) {
		idx := uint64(n.fragment)
		pos := f.fragments + (idx/512)*8
		if pos < f.fragments {
			return nil, fmt.Errorf("squashfs: invalid fragment")
		}
		b, e := f.readAt(pos, 8)
		if e != nil {
			return nil, e
		}
		mr := &metaReader{f: f, pos: le.Uint64(b), off: int(idx%512) * 16}
		var rec [16]byte
		if _, e = io.ReadFull(mr, rec[:]); e != nil {
			return nil, e
		}
		block, e := f.blockData(le.Uint64(rec[:]), le.Uint32(rec[8:]))
		if e != nil {
			return nil, e
		}
		off := uint64(n.fragOff)
		if off > uint64(len(block)) || uint64(len(out)-written) > uint64(len(block))-off {
			return nil, fmt.Errorf("squashfs: invalid fragment offset")
		}
		copy(out[written:], block[off:])
	}
	return out, nil
}
