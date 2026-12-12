package waifu

import (
	"crypto/sha256"
	"encoding/binary"
	"fmt"
)

func (g *graph) add(x, y string) string { return g.op("Add", []string{x, y}) }

func (g *graph) mul(x, y string) string { return g.op("Mul", []string{x, y}) }

func (g *graph) silu(x string) string { return g.mul(x, g.op("Sigmoid", []string{x})) }

func (g *graph) reshape(x string, shape ...int) string {
	return g.op("Reshape", []string{x, g.ints(shape...)})
}

func (g *graph) transpose(x string, axes ...int) string {
	return g.op("Transpose", []string{x}, list("perm", axes...))
}

func (g *graph) slice(x string, axis, lo, hi int) string {
	return g.op("Slice", []string{x, g.ints(lo), g.ints(hi), g.ints(axis)})
}

func (g *graph) cat(axis int, x ...string) string { return g.op("Concat", x, attr("axis", axis)) }

func (g *graph) resize(x, mode, coords string) string {
	return g.op("Resize", []string{x, "", "val_2684"}, text("mode", mode), text("coordinate_transformation_mode", coords), text("nearest_mode", "floor"))
}

// ORT's Core ML provider cannot lower edge Pad. Keep replicated edges
// even inside the network, where zero padding changes the result.
func (g *graph) edge(x string, side, pad int) string {
	for _, axis := range []int{2, 3} {
		left, right := g.slice(x, axis, 0, 1), g.slice(x, axis, side-1, side)
		for range pad {
			x = g.cat(axis, left, x, right)
		}
	}
	return x
}

func (g *graph) conv(x, name string, kernel, stride int) string {
	return g.op("Conv", []string{x, "unet." + name + ".weight", "unet." + name + ".bias"}, list("kernel_shape", kernel, kernel), list("pads", 0, 0, 0, 0), list("strides", stride, stride))
}

func (g *graph) norm(x, weight string, axis int, eps string) string {
	mean := g.op("ReduceMean", []string{g.mul(x, x), g.ints(axis)}, attr("keepdims", 1))
	// Core ML inserts an extra epsilon for Reciprocal. Div keeps only the trained RMSNorm epsilon.
	den := g.op("Sqrt", []string{g.add(mean, eps)})
	return g.mul(g.op("Div", []string{x, den}), weight)
}

func (g *graph) residual(x, name, norm string, side int) string {
	t := g.conv(g.norm(x, norm, 1, "val_19"), name+".w1", 1, 1)
	a, b := g.name(), g.name()
	g.node("Split", []string{t}, []string{a, b}, attr("axis", 1), attr("num_outputs", 2))
	t = g.edge(g.mul(g.silu(a), b), side, 1)
	return g.add(x, g.conv(t, name+".w2", 3, 1))
}

type block struct{ norm, qkv, q, k, proj, mlp string }

// Anonymous initializers from the pinned export in encoder order.
var blocks = [...]block{
	{"add_295", "val_148", "add_371", "add_536", "val_390", "add_787"},
	{"add_864", "val_450", "add_940", "add_1105", "val_682", "add_1346"},
	{"add_1505", "val_814", "add_1581", "add_1746", "val_1051", "add_1997"},
	{"add_2074", "val_1110", "add_2150", "add_2315", "val_1342", "add_2556"},
	{"add_2715", "val_1474", "add_2791", "add_2956", "val_1711", "add_3207"},
	{"add_3284", "val_1770", "add_3360", "add_3525", "val_2002", "add_3766"},
	{"add_3925", "val_2134", "add_4001", "add_4166", "val_2371", "add_4417"},
	{"add_4494", "val_2430", "add_4570", "add_4735", "val_2662", "add_4976"},
}

// Fold the constant mask to one row per shifted window. Padded query
// rows are discarded before projection, so only keys need masking.
func (g *graph) mask() {
	var data []byte
	for y := range 17 {
		for x := range 17 {
			for k := range 64 {
				row, col := 8*y+k/8, 8*x+k%8
				var v uint16
				if row < 4 || row >= 132 || col < 4 || col >= 132 {
					v = 0xfb53 // -60000 in the FP16 export
				}
				data = binary.LittleEndian.AppendUint16(data, v)
			}
		}
	}
	g.tensor("mask", []int{289, 1, 1, 64}, 10, data)
	g.tensor("rows", []int{1, 128, 4, 128}, 10, make([]byte, 128*4*128*2))
	g.tensor("cols", []int{1, 128, 136, 4}, 10, make([]byte, 128*136*4*2))
	g.tensor("minusOne", []int{1}, 10, []byte{0, 0xbc})
}

func (g *graph) rope(x, weight string, n int) string {
	x = g.norm(x, weight, 3, "val_146")
	rotate := func(offset int, axis string) string {
		a := g.reshape(g.slice(x, 3, offset, offset+16), n, 4, 8, 8, 16)
		b := g.cat(4, g.mul(g.slice(a, 4, 8, 16), "minusOne"), g.slice(a, 4, 0, 8))
		const prefix = "unet.wac2.blocks.0.rope."
		return g.add(g.mul(a, prefix+"cos_"+axis), g.mul(b, prefix+"sin_"+axis))
	}
	return g.reshape(g.cat(4, rotate(0, "h"), rotate(16, "w")), n, 4, 64, 32)
}

func (g *graph) attention(x, name string, b block, shift bool) string {
	// Pointwise linear maps commute with partitioning. Keeping them in
	// NCHW avoids the large flattened Linear operations that spill to CPU.
	t := g.norm(x, g.reshape(b.norm, 1, 128, 1, 1), 1, "val_146")
	t = g.op("Conv", []string{t, b.qkv}, list("kernel_shape", 1, 1), list("pads", 0, 0, 0, 0), list("strides", 1, 1))
	w := 16
	if shift {
		w++
	}
	n := w * w
	split := []string{g.name(), g.name(), g.name()}
	g.node("Split", []string{t}, split, attr("axis", 1), attr("num_outputs", 3))
	for i, a := range split {
		if shift {
			a = g.cat(3, "cols", g.cat(2, "rows", a, "rows"), "cols")
		}
		// Drop the singleton batch so all reorders stay within rank five.
		a = g.transpose(g.reshape(a, 128, w, 8, w, 8), 1, 3, 2, 4, 0)
		split[i] = g.transpose(g.reshape(a, n, 64, 4, 32), 0, 2, 1, 3)
	}
	q := g.mul(g.rope(split[0], b.q, n), "val_373")
	k := g.mul(g.rope(split[1], b.k, n), "val_373")
	scores := g.op("MatMul", []string{q, g.transpose(k, 0, 1, 3, 2)})
	if shift {
		scores = g.add(scores, "mask")
	}
	prob := g.op("Softmax", []string{scores}, attr("axis", 3))
	t = g.op("MatMul", []string{prob, split[2]})
	t = g.reshape(g.transpose(t, 0, 2, 1, 3), w, w, 8, 8, 128)
	t = g.reshape(g.transpose(t, 4, 0, 2, 1, 3), 1, 128, w*8, w*8)
	if shift {
		t = g.slice(g.slice(t, 2, 4, 132), 3, 4, 132)
	}
	t = g.op("Conv", []string{t, b.proj, "unet." + name + ".mha.mha.head_proj.bias"}, list("kernel_shape", 1, 1), list("pads", 0, 0, 0, 0), list("strides", 1, 1))
	return g.add(x, t)
}

func (g *graph) model() []byte {
	g.mask()
	x := g.conv(g.edge("x", 256, 2), "emb.0", 3, 1)
	x = g.conv(g.silu(x), "emb.2", 3, 1)
	for i, norm := range []string{"add_49", "add_122"} {
		x = g.residual(x, fmt.Sprintf("res1_1.blocks.%d.conv", i), norm, 256)
	}
	skip := x
	x = g.conv(g.edge(x, 256, 1), "down1.conv", 3, 2)
	for i, b := range blocks {
		name := fmt.Sprintf("wac2.blocks.%d", i)
		x = g.attention(x, name, b, i%2 == 0)
		x = g.residual(x, name+".mlp", b.mlp, 128)
	}
	x = g.cat(1, g.resize(x, "nearest", "asymmetric"), skip)
	x = g.conv(g.edge(x, 256, 1), "up1.fuse", 3, 1)
	for i, norm := range []string{"add_5069", "add_5142", "add_5215"} {
		x = g.residual(x, fmt.Sprintf("res1_2.blocks.%d.conv", i), norm, 256)
	}
	x = g.conv(x, "to_image.proj", 1, 1)
	x = g.op("DepthToSpace", []string{x}, attr("blocksize", 2), text("mode", "CRD"))
	x = g.add(g.resize("x", "linear", "half_pixel"), g.mul(x, "unet.to_image.scale_bias"))
	x = g.op("Slice", []string{x, g.ints(16, 16), g.ints(496, 496), g.ints(2, 3)})
	g.node("Clip", []string{x, "val_2708", "val_2709"}, []string{"y"})
	graph := g.body.str(2, "waifu").blob(11, valueInfo("x", 256)).blob(12, valueInfo("y", 480))
	// Installation stages the model in a temporary directory. ORT otherwise
	// keys the compiled model by the absolute path, which changes on commit.
	key := message(nil).str(1, "COREML_CACHE_KEY").str(2, fmt.Sprintf("waifu%x", sha256.Sum224(graph)))
	return message(nil).num(1, 9).blob(7, graph).blob(8, message(nil).num(2, 18)).blob(14, key)
}
