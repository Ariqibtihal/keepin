// Package webmtest builds synthetic WebM files for tests: Opus as YouTube
// serves it. The packets are no sound: each holds its number, so a test can
// tell which of them a cut kept.
package webmtest

import (
	"bytes"
	"encoding/binary"
	"math"
)

// perCluster is ten seconds of 20 ms packets.
const perCluster = 500

// Opus builds a file of so many seconds: headers, the index (Cues) when asked
// for, then clusters of ten seconds. groups writes the packets as block
// groups; live gives the clusters no size.
func Opus(seconds int, index, groups, live bool) []byte {
	n := seconds * 50
	length := binary.BigEndian.AppendUint64(nil, math.Float64bits(float64(n*20)))
	info := elem(0x1549A966, cat(elem(0x2AD7B1, []byte{0x0F, 0x42, 0x40}), elem(0x4489, length), elem(0x4D80, []byte("test"))))
	// A pre-skip of 312 samples, the 6.5 ms of the track's CodecDelay.
	head := append([]byte("OpusHead\x01\x02"), 0x38, 0x01, 0x80, 0xBB, 0, 0, 0, 0, 0)
	tracks := elem(0x1654AE6B, elem(0xAE, cat(elem(0xD7, []byte{1}), elem(0x86, []byte("A_OPUS")),
		elem(0x56AA, number(6_500_000)), elem(0x63A2, head))))
	var clusters [][]byte
	for c := 0; c*perCluster < n; c++ {
		body := elem(0xE7, number(int64(c*perCluster*20)))
		for i := c * perCluster; i < min((c+1)*perCluster, n); i++ {
			b := cat([]byte{0x81}, binary.BigEndian.AppendUint16(nil, uint16((i-c*perCluster)*20)), []byte{0x80}, Sound(i))
			if groups {
				body = append(body, elem(0xA0, elem(0xA1, b))...)
			} else {
				body = append(body, elem(0xA3, b)...)
			}
		}
		e := elem(0x1F43B675, body)
		if live {
			copy(e[4:], []byte{0x01, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF})
		}
		clusters = append(clusters, e)
	}
	cues := func(at int) []byte {
		var out []byte
		for c, e := range clusters {
			out = append(out, elem(0xBB, cat(elem(0xB3, number(int64(c*perCluster*20))),
				elem(0xB7, cat(elem(0xF7, []byte{1}), elem(0xF1, number(int64(at)))))))...)
			at += len(e)
		}
		return elem(0x1C53BB6B, out)
	}
	front := cat(info, tracks)
	if index {
		front = append(front, cues(len(front)+len(cues(0)))...)
	}
	return cat(elem(0x1A45DFA3, elem(0x4282, []byte("webm"))), elem(0x18538067, cat(front, bytes.Join(clusters, nil))))
}

// Sound is the content of packet i.
func Sound(i int) []byte {
	return append(binary.BigEndian.AppendUint32(nil, uint32(i)), bytes.Repeat([]byte{byte(i)}, 40)...)
}

func elem(id uint32, body []byte) []byte {
	out := bytes.TrimLeft(binary.BigEndian.AppendUint32(nil, id), "\x00")
	out = binary.BigEndian.AppendUint64(out, 1<<56|uint64(len(body)))
	return append(out, body...)
}

func number(v int64) []byte { return binary.BigEndian.AppendUint64(nil, uint64(v)) }

func cat(parts ...[]byte) []byte { return bytes.Join(parts, nil) }
