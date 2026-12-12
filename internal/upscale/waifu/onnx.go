// Package waifu specializes the pinned nunif SwinUNet V3 Art export for Core ML.
package waifu

import (
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"strconv"

	"google.golang.org/protobuf/encoding/protowire"
)

// Only the pinned export is accepted. Its anonymous initializer names are
// specific to that export, not an interface shared by other ONNX models.
const sourceSHA256 = "b65708769207dd1cfbdbd95a09dc16f8ffb1ea0d4ffd70d8c0b85aeb38fd6dec"

// Convert builds the fixed 256 × 256 FP16 graph from the unmodified FP32 export.
func Convert(source []byte) ([]byte, error) {
	if fmt.Sprintf("%x", sha256.Sum256(source)) != sourceSHA256 {
		return nil, errors.New("waifu: unexpected model digest")
	}
	g := &graph{body: make(message, 0, 8<<20)}
	for _, t := range fields(fields(source, 7)[0], 5) {
		if numbers(t, 2)[0] != 1 { // TensorProto.FLOAT
			continue
		}
		name := string(fields(t, 8)[0])
		raw := fields(t, 9)[0]
		dims := numbers(t, 1)
		if name == "val_15" || name == "val_378" { // exponent and mask folded into the graph
			continue
		}
		if name == "val_2684" { // Resize requires float32 scales.
			g.tensor(name, dims, 1, raw)
			continue
		}
		data := make([]byte, len(raw)/2)
		for i := 0; i < len(data)/2; i++ {
			j := i
			if len(dims) == 2 {
				j = i%dims[0]*dims[1] + i/dims[0]
			}
			binary.LittleEndian.PutUint16(data[i*2:], half(binary.LittleEndian.Uint32(raw[j*4:])))
		}
		// Linear [in,out] -> pointwise convolution [out,in,1,1].
		if len(dims) == 2 {
			dims = []int{dims[1], dims[0], 1, 1}
		}
		g.tensor(name, dims, 10, data)
	}
	return g.model(), nil
}

// Match the existing float16 export, including saturation and ties to even.
// All nonzero values in this export are finite and bounded after clipping.
func half(bits uint32) uint16 {
	sign := uint16(bits>>16) & 0x8000
	mag := bits & 0x7fffffff
	if mag == 0 {
		return sign
	}
	mag = min(max(mag, math.Float32bits(1e-7)), math.Float32bits(60000))
	if mag < 0x38800000 {
		return sign | uint16(math.RoundToEven(float64(math.Float32frombits(mag))*(1<<24)))
	}
	return sign | uint16((mag-0x38000000+0xfff+((mag>>13)&1))>>13)
}

// Read only ModelProto.graph, GraphProto.initializer and the tensor
// fields of the digest-checked export. No protobuf schema at runtime.
func fields(b []byte, field protowire.Number) [][]byte {
	var out [][]byte
	for len(b) > 0 {
		n, typ, k := protowire.ConsumeTag(b)
		b = b[k:]
		if n == field && typ == protowire.BytesType {
			v, _ := protowire.ConsumeBytes(b)
			out = append(out, v)
		}
		b = b[protowire.ConsumeFieldValue(n, typ, b):]
	}
	return out
}

func numbers(b []byte, field protowire.Number) []int {
	var out []int
	for len(b) > 0 {
		n, typ, k := protowire.ConsumeTag(b)
		b = b[k:]
		if n == field && typ == protowire.VarintType {
			v, _ := protowire.ConsumeVarint(b)
			out = append(out, int(v))
		}
		b = b[protowire.ConsumeFieldValue(n, typ, b):]
	}
	return out
}

type message []byte

func (m message) num(k protowire.Number, v int) message {
	return protowire.AppendVarint(protowire.AppendTag(m, k, protowire.VarintType), uint64(v))
}

func (m message) blob(k protowire.Number, v []byte) message {
	return protowire.AppendBytes(protowire.AppendTag(m, k, protowire.BytesType), v)
}

func (m message) str(k protowire.Number, s string) message { return m.blob(k, []byte(s)) }

func (m message) list(k protowire.Number, v []int) message {
	for _, i := range v {
		m = m.num(k, i)
	}
	return m
}

type graph struct {
	body   message
	serial int
}

func (g *graph) name() string {
	g.serial++
	return "t" + strconv.Itoa(g.serial)
}

func (g *graph) tensor(name string, shape []int, kind int, raw []byte) string {
	t := message(nil).list(1, shape).num(2, kind).str(8, name).blob(9, raw)
	g.body = g.body.blob(5, t)
	return name
}

func (g *graph) ints(v ...int) string {
	var raw []byte
	for _, i := range v {
		raw = binary.LittleEndian.AppendUint64(raw, uint64(i))
	}
	return g.tensor(g.name(), []int{len(v)}, 7, raw)
}

func attr(name string, i int) message { return message(nil).str(1, name).num(20, 2).num(3, i) }

func text(name, s string) message { return message(nil).str(1, name).num(20, 3).str(4, s) }

func list(name string, v ...int) message { return message(nil).str(1, name).num(20, 7).list(8, v) }

func (g *graph) node(kind string, in []string, out []string, attrs ...message) {
	var n message
	for _, s := range in {
		n = n.str(1, s)
	}
	for _, s := range out {
		n = n.str(2, s)
	}
	n = n.str(3, "op_"+out[0]).str(4, kind)
	for _, a := range attrs {
		n = n.blob(5, a)
	}
	g.body = g.body.blob(1, n)
}

func (g *graph) op(kind string, in []string, attrs ...message) string {
	out := g.name()
	g.node(kind, in, []string{out}, attrs...)
	return out
}

func valueInfo(name string, side int) message {
	var shape message
	for _, d := range []int{1, 3, side, side} {
		shape = shape.blob(1, message(nil).num(1, d))
	}
	tensor := message(nil).num(1, 10).blob(2, shape)
	return message(nil).str(1, name).blob(2, message(nil).blob(1, tensor))
}
