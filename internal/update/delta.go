package update

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
)

type DeltaStats struct{ Reused, Downloaded int64 }

var (
	ErrRangeUnsupported = errors.New("update: server does not support range requests")
	ErrDeltaMismatch    = errors.New("update: delta result does not match SHA-1")
)

type deltaBlock struct {
	sum    uint32
	digest []byte
}
type deltaRange struct{ start, end int64 }

func deltaSum(p []byte) (uint16, uint16) {
	var a, b uint16
	for i, c := range p {
		a += uint16(c)
		b += uint16(len(p)-i) * uint16(c)
	}
	return a, b
}

func scanSeed(ctx context.Context, h ZsyncHeader, blocks []deltaBlock, index map[uint32][]int32, seed *os.File, seedSize int64, f *os.File, amask, bmask uint16) ([]bool, int64, error) {
	var err error
	var reused int64
	known := make([]bool, len(blocks))
	remaining := len(blocks)
	bs := int(h.Blocksize)
	keyOf := func(a, b uint16) uint32 { return uint32(a&amask)<<16 | uint32(b&bmask) }
	pairs := make(map[uint64][]int32)
	lastIndex := make(map[uint32]int32)
	filter := make([]uint64, 1<<14)
	hash := func(key uint64) uint64 {
		key ^= key >> 33
		key *= 0xff51afd7ed558ccd
		key ^= key >> 33
		return key & ((1 << 20) - 1)
	}
	if h.SeqMatches == 2 {
		lastIndex[blocks[len(blocks)-1].sum] = int32(len(blocks) - 1)
		for i := 0; i+1 < len(blocks); i++ {
			key := uint64(blocks[i].sum)<<32 | uint64(blocks[i+1].sum)
			pairs[key] = append(pairs[key], int32(i))
			bit := hash(key)
			filter[bit>>6] |= uint64(1) << (bit & 63)
		}
	} else {
		for key := range index {
			bit := hash(uint64(key))
			filter[bit>>6] |= uint64(1) << (bit & 63)
		}
	}
	writeBlock := func(i int, p []byte) error {
		size := h.Blocksize
		if left := h.Length - int64(i)*h.Blocksize; left < size {
			size = left
		}
		n, e := f.WriteAt(p[:int(size)], int64(i)*h.Blocksize)
		if e != nil {
			return e
		}
		if n != int(size) {
			return io.ErrShortWrite
		}
		if !known[i] {
			known[i] = true
			remaining--
			reused += size
		}
		return nil
	}
	const chunk = 16 << 20
	// Each read covers a chunk of window positions and two blocks of lookahead.
	var pos int64
	for pos < seedSize && remaining > 0 {
		if err = ctx.Err(); err != nil {
			return nil, 0, err
		}
		limit := pos + chunk
		if limit > seedSize {
			limit = seedSize
		}
		buf := make([]byte, int(limit-pos)+2*bs)
		n, readErr := seed.ReadAt(buf, pos)
		if readErr != nil && readErr != io.EOF {
			return nil, 0, readErr
		}
		_ = n
		off := 0
		end := int(limit - pos)
		a, b := deltaSum(buf[:bs])
		c, d := deltaSum(buf[bs : 2*bs])
		for off < end && remaining > 0 {
			first := keyOf(a, b)
			key := uint64(first)
			if h.SeqMatches == 2 {
				key = key<<32 | uint64(keyOf(c, d))
			}
			var candidates []int32
			bit := hash(key)
			if filter[bit>>6]&(uint64(1)<<(bit&63)) != 0 {
				if h.SeqMatches == 2 {
					if pos+int64(off+bs) <= seedSize {
						candidates = pairs[key]
					}
				} else {
					candidates = index[first]
				}
			}
			last := false
			if h.SeqMatches == 2 && !known[len(blocks)-1] && blocks[len(blocks)-1].sum == first {
				_, last = lastIndex[first]
			}
			numCandidates := len(candidates)
			if last {
				numCandidates++
			}
			accepted := false
			var sum, nextSum [16]byte
			haveSum, haveNext := false, false
			for j := 0; j < numCandidates; j++ {
				i := len(blocks) - 1
				if j < len(candidates) {
					i = int(candidates[j])
				}
				if known[i] {
					continue
				}
				if !haveSum {
					sum = md4Sum(buf[off : off+bs])
					haveSum = true
				}
				if !bytes.Equal(sum[:h.ChecksumBytes], blocks[i].digest) {
					continue
				}
				if h.SeqMatches == 2 && i+1 < len(blocks) {
					if !haveNext {
						nextSum = md4Sum(buf[off+bs : off+2*bs])
						haveNext = true
					}
					if !bytes.Equal(nextSum[:h.ChecksumBytes], blocks[i+1].digest) {
						continue
					}
				}
				if err = writeBlock(i, buf[off:off+bs]); err != nil {
					return nil, 0, err
				}
				if h.SeqMatches == 2 && i+1 < len(blocks) && !known[i+1] {
					if err = writeBlock(i+1, buf[off+bs:off+2*bs]); err != nil {
						return nil, 0, err
					}
				}
				accepted = true
				break
			}
			if accepted {
				off += bs
				if off < end {
					a, b = deltaSum(buf[off : off+bs])
					c, d = deltaSum(buf[off+bs : off+2*bs])
				}
			} else {
				old, newByte := buf[off], buf[off+bs]
				a += uint16(newByte) - uint16(old)
				b += a - uint16(uint32(old)*uint32(bs))
				old, newByte = buf[off+bs], buf[off+2*bs]
				c += uint16(newByte) - uint16(old)
				d += c - uint16(uint32(old)*uint32(bs))
				off++
			}
		}
		pos += int64(off)
	}
	if err = ctx.Err(); err != nil {
		return nil, 0, err
	}
	return known, reused, nil
}

func DeltaDownload(ctx context.Context, c *http.Client, zsyncURL, seedPath, destDir string, progress func(done, total int64)) (name string, stats DeltaStats, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, zsyncURL, nil)
	if err != nil {
		return "", stats, err
	}
	req.Header.Set("User-Agent", UserAgent)
	resp, err := c.Do(req)
	if err != nil {
		return "", stats, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", stats, fmt.Errorf("update: zsync: %s", resp.Status)
	}
	br := bufio.NewReader(io.LimitReader(resp.Body, 64<<20))
	h, err := parseZsyncHeader(br)
	if err != nil {
		return "", stats, err
	}
	if h.Blocksize < 512 || h.Blocksize > 1<<20 || h.Blocksize&(h.Blocksize-1) != 0 || h.Length <= 0 || h.SeqMatches < 1 || h.SeqMatches > 2 || h.RsumBytes < 1 || h.RsumBytes > 4 || h.ChecksumBytes < 3 || h.ChecksumBytes > 16 {
		return "", stats, fmt.Errorf("update: invalid zsync parameters")
	}
	count := (h.Length-1)/h.Blocksize + 1
	width := h.RsumBytes + h.ChecksumBytes
	if count > int64((64<<20)/width) || count > 1<<31-1 {
		return "", stats, fmt.Errorf("update: zsync block sums too large")
	}
	sums := make([]byte, int(count)*width)
	if _, err = io.ReadFull(br, sums); err != nil {
		return "", stats, err
	}
	ref, err := url.Parse(h.URL)
	if err != nil {
		return "", stats, err
	}
	base, err := url.Parse(zsyncURL)
	if err != nil {
		return "", stats, err
	}
	dataURL := base.ResolveReference(ref).String()
	var amask, bmask uint16
	if h.RsumBytes == 3 {
		amask = 0xff
	} else if h.RsumBytes == 4 {
		amask = 0xffff
	}
	bmask = 0xffff
	if h.RsumBytes == 1 {
		bmask = 0xff
	}
	blocks := make([]deltaBlock, int(count))
	index := make(map[uint32][]int32)
	for i := range blocks {
		p := sums[i*width:]
		var key uint32
		for _, v := range p[:h.RsumBytes] {
			key = key<<8 | uint32(v)
		}
		blocks[i] = deltaBlock{key, p[h.RsumBytes:width]}
		index[key] = append(index[key], int32(i))
	}
	seed, err := os.Open(seedPath)
	if err != nil {
		return "", stats, err
	}
	defer seed.Close()
	info, err := seed.Stat()
	if err != nil {
		return "", stats, err
	}
	f, err := os.CreateTemp(destDir, ".download-*.part")
	if err != nil {
		return "", stats, err
	}
	name = f.Name()
	tempPath := name
	defer func() {
		if err != nil {
			f.Close()
			os.Remove(tempPath)
			name = ""
		}
	}()
	if err = f.Chmod(0755); err != nil {
		return "", stats, err
	}
	if err = f.Truncate(h.Length); err != nil {
		return "", stats, err
	}
	known, reused, err := scanSeed(ctx, h, blocks, index, seed, info.Size(), f, amask, bmask)
	if err != nil {
		return "", stats, err
	}
	stats.Reused = reused
	if progress != nil {
		progress(stats.Reused, h.Length)
	}
	var ranges []deltaRange
	for i := 0; i < len(known); {
		if known[i] {
			i++
			continue
		}
		start := int64(i) * h.Blocksize
		for i < len(known) && !known[i] {
			i++
		}
		end := int64(i)*h.Blocksize - 1
		if end >= h.Length {
			end = h.Length - 1
		}
		if len(ranges) > 0 && start-ranges[len(ranges)-1].end-1 <= 64<<10 {
			ranges[len(ranges)-1].end = end
		} else {
			ranges = append(ranges, deltaRange{start, end})
		}
	}
	done := stats.Reused
	for _, r := range ranges {
		if err = ctx.Err(); err != nil {
			return "", stats, err
		}
		req, err = http.NewRequestWithContext(ctx, http.MethodGet, dataURL, nil)
		if err != nil {
			return "", stats, err
		}
		req.Header.Set("User-Agent", UserAgent)
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", r.start, r.end))
		var response *http.Response
		response, err = c.Do(req)
		if err != nil {
			return "", stats, err
		}
		if response.StatusCode != http.StatusPartialContent {
			response.Body.Close()
			return "", stats, fmt.Errorf("%w: %s", ErrRangeUnsupported, response.Status)
		}
		if !strings.HasPrefix(response.Header.Get("Content-Range"), fmt.Sprintf("bytes %d-%d/", r.start, r.end)) {
			response.Body.Close()
			return "", stats, fmt.Errorf("update: invalid Content-Range")
		}
		length := r.end - r.start + 1
		var copied int64
		copied, err = io.CopyN(io.NewOffsetWriter(f, r.start), response.Body, length)
		response.Body.Close()
		if err != nil {
			return "", stats, err
		}
		stats.Downloaded += copied
		for i := int(r.start / h.Blocksize); int64(i)*h.Blocksize <= r.end; i++ {
			if !known[i] {
				size := h.Blocksize
				if left := h.Length - int64(i)*h.Blocksize; left < size {
					size = left
				}
				done += size
			}
		}
		if progress != nil {
			progress(done, h.Length)
		}
	}
	if err = f.Close(); err != nil {
		return "", stats, err
	}
	if err = Verify(name, h.SHA1, ""); err != nil {
		return "", stats, fmt.Errorf("%w: %v", ErrDeltaMismatch, err)
	}
	return name, stats, nil
}
