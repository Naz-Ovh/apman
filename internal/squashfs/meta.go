package squashfs

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"fmt"
	"io"

	"github.com/klauspost/compress/zstd"
	"github.com/ulikunitz/xz"
)

func (f *FS) readAt(pos uint64, n uint64) ([]byte, error) {
	if n > 2<<20 || pos > f.used || n > f.used-pos {
		return nil, fmt.Errorf("squashfs: invalid block bounds")
	}
	b := make([]byte, int(n))
	_, err := f.r.ReadAt(b, int64(pos))
	return b, err
}
func (f *FS) decompress(b []byte, limit int) ([]byte, error) {
	var r io.Reader
	switch f.compression {
	case 1:
		z, e := zlib.NewReader(bytes.NewReader(b))
		if e != nil {
			return nil, e
		}
		defer z.Close()
		r = z
	case 4:
		x, e := xz.NewReader(bytes.NewReader(b))
		if e != nil {
			return nil, e
		}
		r = x
	case 6:
		d, e := zstd.NewReader(nil, zstd.WithDecoderConcurrency(1), zstd.WithDecoderMaxMemory(uint64(limit)+1<<20))
		if e != nil {
			return nil, e
		}
		defer d.Close()
		// Streaming limits output even for a malicious frame with a large declared size.
		if e = d.Reset(bytes.NewReader(b)); e != nil {
			return nil, e
		}
		r = d
	default:
		return nil, ErrUnsupportedCompression
	}
	out, e := io.ReadAll(io.LimitReader(r, int64(limit)+1))
	if e != nil {
		return nil, e
	}
	if len(out) > limit {
		return nil, fmt.Errorf("squashfs: decompressed block too large")
	}
	return out, nil
}

type metaBlock struct {
	data []byte
	next uint64
}

func (f *FS) metadata(pos uint64) (metaBlock, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if b, ok := f.cache[pos]; ok {
		return b, nil
	}
	h, e := f.readAt(pos, 2)
	if e != nil {
		return metaBlock{}, e
	}
	v := binary.LittleEndian.Uint16(h)
	n := uint64(v & 0x7fff)
	if n == 0 || n > 8192 {
		return metaBlock{}, fmt.Errorf("squashfs: invalid metadata size")
	}
	b, e := f.readAt(pos+2, n)
	if e != nil {
		return metaBlock{}, e
	}
	if v&0x8000 == 0 {
		b, e = f.decompress(b, 8192)
		if e != nil {
			return metaBlock{}, e
		}
	}
	m := metaBlock{b, pos + 2 + n}
	f.cache[pos] = m
	return m, nil
}

type metaReader struct {
	f   *FS
	pos uint64
	off int
}

func (m *metaReader) Read(p []byte) (int, error) {
	total := 0
	for len(p) > 0 {
		b, e := m.f.metadata(m.pos)
		if e != nil {
			return total, e
		}
		if m.off > len(b.data) {
			return total, fmt.Errorf("squashfs: invalid metadata offset")
		}
		if m.off == len(b.data) {
			m.pos = b.next
			m.off = 0
			continue
		}
		n := copy(p, b.data[m.off:])
		total += n
		p = p[n:]
		m.off += n
	}
	return total, nil
}
