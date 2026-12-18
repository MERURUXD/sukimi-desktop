package upscale

import "math"

// IEEE-754 binary32 to and from binary16 for ONNX FP16 input and output (SPAN / AnimeSharpV4).
func float32ToFloat16(f float32) uint16 {
	bits := math.Float32bits(f)
	sign := uint16((bits >> 16) & 0x8000)
	exp := int((bits>>23)&0xff) - 127 + 15
	mant := bits & 0x7fffff
	if exp <= 0 {
		if exp < -10 {
			return sign
		}
		mant |= 0x800000
		shift := uint(14 - exp)
		return sign | uint16((mant+uint32(1<<(shift-1)))>>shift)
	}
	if exp >= 31 {
		if exp == 143 && mant != 0 {
			return sign | 0x7e00
		}
		return sign | 0x7c00
	}
	rounded := (mant + 0x1000) >> 13
	if rounded == 0x400 {
		exp++
		rounded = 0
		if exp >= 31 {
			return sign | 0x7c00
		}
	}
	return sign | uint16(exp<<10) | uint16(rounded)
}

func float16ToFloat32(h uint16) float32 {
	sign := uint32(h&0x8000) << 16
	exp := int32((h >> 10) & 0x1f)
	mant := uint32(h & 0x3ff)
	switch exp {
	case 0:
		if mant == 0 {
			return math.Float32frombits(sign)
		}
		for (mant & 0x400) == 0 {
			mant <<= 1
			exp--
		}
		exp++
		mant &= ^uint32(0x400)
		return math.Float32frombits(sign | (uint32(exp+127-15) << 23) | (mant << 13))
	case 31:
		return math.Float32frombits(sign | 0x7f800000 | (mant << 13))
	default:
		return math.Float32frombits(sign | (uint32(exp+127-15) << 23) | (mant << 13))
	}
}
