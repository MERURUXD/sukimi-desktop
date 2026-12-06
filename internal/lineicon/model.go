// Package lineicon 提供基于 Kubai Icons（MIT 许可）线性风格的图标数据、SVG 生成与弹簧动效计算。
// 图标绘制在 24×24 网格上，常规线宽 2 下直线边缘对齐整像素，同一份定义支持线性（outline）、
// 线性双色（line-duo）、面性（fill）与面性填充（solid-tint）四种变体。
package lineicon

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"sort"
	"strings"
	"sync"
)

//go:embed icons_data.json
var iconsDataJSON []byte

// Variant 是线性图标的四种渲染变体。
type Variant string

const (
	VariantOutline   Variant = "outline"    // 线性：单色描边
	VariantLineDuo   Variant = "line-duo"   // 线性双色：内部与关键部件浅色，外框深色
	VariantFill      Variant = "fill"       // 面性：闭合形状填实，细节镂空
	VariantSolidTint Variant = "solid-tint" // 面性填充：深色描边叠在浅色填色上
)

// AllVariants 按展示顺序列出全部四种变体。
var AllVariants = []Variant{VariantOutline, VariantLineDuo, VariantFill, VariantSolidTint}

// DefaultStroke 是常规字重（400）对应的标准线宽。
const DefaultStroke = 2.0

// StrokePresets 是与字重（细/常规/中等/粗）对应的四档常用线宽。
var StrokePresets = []float64{1.5, 2.0, 2.25, 2.5}

// Icon 描述一个线性图标的完整几何快照与动效定义。
type Icon struct {
	Name     string               `json:"name"`
	ZH       string               `json:"zh"`
	Category string               `json:"category"`
	FX       []EffectSpec         `json:"fx"`
	W        map[string]*Snapshot `json:"w"`

	// 预计算的几何缓存，避免动画每帧重复解析路径或随机遍历 map。
	preparedOnce sync.Once
	snapOrder    []snapEntry
}

type snapEntry struct {
	width float64
	snap  *Snapshot
}

// Snapshot 保存单个线宽档位（1.5 / 2 / 2.5）下的图层快照。
type Snapshot struct {
	O []Layer `json:"o"` // 线性 / 线性双色 / 面性填充使用的描边层
	F []Layer `json:"f"` // 面性变体使用的填充层
	X []Layer `json:"x"` // 面性填充额外闭合填色区
	A []Layer `json:"a"` // 面性填充围合填色区
}

// Layer 描述图标里的单个绘制图层。
type Layer struct {
	D     string     `json:"d"`
	K     string     `json:"k"` // "shell" | "line" | "solid"
	Key   string     `json:"key"`
	Part  string     `json:"part"`
	On    string     `json:"on,omitempty"`
	Gap   bool       `json:"gap,omitempty"`
	Occ   bool       `json:"occ,omitempty"`
	CutD  string     `json:"cutD,omitempty"`
	Cut   *CutStroke `json:"cut,omitempty"`
	Cap   string     `json:"cap,omitempty"` // "" ("round") | "butt"
	Ghost bool       `json:"ghost,omitempty"`
	TF    string     `json:"tf,omitempty"`
	SC    float64    `json:"sc,omitempty"`
	VC    *int       `json:"vc,omitempty"`
	Lit   bool       `json:"lit,omitempty"`
	Clip  []ClipRule `json:"clip,omitempty"`
	Tint  bool       `json:"tint,omitempty"`

	// 预计算字段（不进 JSON）。
	pathLen   float64
	maxSubLen float64
	center    [2]float64
	hasCenter bool
}

// CutStroke 描述斜线等按笔画宽度切开背景的遮罩路径。
type CutStroke struct {
	D string  `json:"d"`
	W float64 `json:"w"`
}

// ClipRule 描述 line-duo 下浅色层在深色线边缘的裁切规则：[targetKey, kind, optionalPath]。
type ClipRule struct {
	Key  string
	Kind string // "in" | "out" | "strip" | "side"
	D    string
}

// UnmarshalJSON 解析 Kubai JSON 中的二元或三元数组格式。
func (r *ClipRule) UnmarshalJSON(data []byte) error {
	var raw []string
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	if len(raw) >= 1 {
		r.Key = raw[0]
	}
	if len(raw) >= 2 {
		r.Kind = raw[1]
	}
	if len(raw) >= 3 {
		r.D = raw[2]
	}
	return nil
}

// EffectSpec 描述单条动效规则（兼容 Kubai Icons line-motion.js 规范）。
type EffectSpec struct {
	T       string          `json:"t"`
	On      TargetSpec      `json:"on"`
	By      bool            `json:"by,omitempty"`
	O       *[2]float64     `json:"o,omitempty"`
	OBadge  bool            `json:"oBadge,omitempty"`
	Deg     *float64        `json:"deg,omitempty"`
	Dip     float64         `json:"dip,omitempty"`
	Hz      *float64        `json:"hz,omitempty"`
	Z       *float64        `json:"z,omitempty"`
	Amp     *float64        `json:"amp,omitempty"`
	Dir     string          `json:"dir,omitempty"`
	Delay   float64         `json:"delay,omitempty"`
	MS      *float64        `json:"ms,omitempty"`
	Hold    *float64        `json:"hold,omitempty"`
	Stagger *float64        `json:"stagger,omitempty"`
	Step    *float64        `json:"step,omitempty"`
	Mode    string          `json:"mode,omitempty"`
	Turns   *float64        `json:"turns,omitempty"`
	RRadius *float64        `json:"R,omitempty"`
	Axis    string          `json:"axis,omitempty"`
	At      []float64       `json:"at,omitempty"`
	Edge    *[2]float64     `json:"edge,omitempty"`
	X0      *float64        `json:"x0,omitempty"`
	X1      *float64        `json:"x1,omitempty"`
	Y0      *float64        `json:"y0,omitempty"`
	Y1      *float64        `json:"y1,omitempty"`
	Ghost   bool            `json:"ghost,omitempty"`
	X       NumList         `json:"x,omitempty"`
	Y       NumList         `json:"y,omitempty"`
	R       NumList         `json:"r,omitempty"`
	S       NumList         `json:"s,omitempty"`
	SX      NumList         `json:"sx,omitempty"`
	SY      NumList         `json:"sy,omitempty"`
	GX      NumList         `json:"gx,omitempty"`
	GY      NumList         `json:"gy,omitempty"`
	A       NumList         `json:"a,omitempty"`
	Fill    *EffectOverride `json:"fill,omitempty"`
}

// EffectOverride 表示面性变体（fill）下需要覆盖的部分动效参数。
type EffectOverride struct {
	On     *TargetSpec `json:"on,omitempty"`
	Edge   *[2]float64 `json:"edge,omitempty"`
	A      *NumList    `json:"a,omitempty"`
	ClearA bool        // JSON 中明确写了 "a": null
}

// UnmarshalJSON 区分 fill 覆盖对象里的省略与显式 null。
func (o *EffectOverride) UnmarshalJSON(data []byte) error {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	if v, ok := raw["on"]; ok && string(v) != "null" {
		var ts TargetSpec
		if err := json.Unmarshal(v, &ts); err != nil {
			return err
		}
		o.On = &ts
	}
	if v, ok := raw["edge"]; ok && string(v) != "null" {
		var e [2]float64
		if err := json.Unmarshal(v, &e); err != nil {
			return err
		}
		o.Edge = &e
	}
	if v, ok := raw["a"]; ok {
		if strings.TrimSpace(string(v)) == "null" {
			o.ClearA = true
		} else {
			var nl NumList
			if err := json.Unmarshal(v, &nl); err != nil {
				return err
			}
			o.A = &nl
		}
	}
	return nil
}

// TargetSpec 表示动效作用的图层目标：整张图（All）或若干图层组。
type TargetSpec struct {
	All    bool
	Groups [][]string
}

// UnmarshalJSON 解析 "all"、["a","b"] 或 [["a"],["b"]]。
func (t *TargetSpec) UnmarshalJSON(data []byte) error {
	s := strings.TrimSpace(string(data))
	if s == "" || s == "null" {
		t.All = true
		return nil
	}
	if strings.HasPrefix(s, `"`) {
		var str string
		if err := json.Unmarshal(data, &str); err != nil {
			return err
		}
		if str == "" || str == "all" {
			t.All = true
		} else {
			t.Groups = [][]string{{str}}
		}
		return nil
	}
	var arr []json.RawMessage
	if err := json.Unmarshal(data, &arr); err != nil {
		return err
	}
	t.Groups = make([][]string, 0, len(arr))
	for _, item := range arr {
		is := strings.TrimSpace(string(item))
		if strings.HasPrefix(is, "[") {
			var g []string
			if err := json.Unmarshal(item, &g); err != nil {
				return err
			}
			t.Groups = append(t.Groups, g)
		} else {
			var one string
			if err := json.Unmarshal(item, &one); err != nil {
				return err
			}
			t.Groups = append(t.Groups, []string{one})
		}
	}
	return nil
}

// NumList 兼容单个数值或数值数组（keys / from 关键帧字段）。
type NumList struct {
	Set    bool
	Values []float64
}

// UnmarshalJSON 解析单个数字或数字数组。
func (n *NumList) UnmarshalJSON(data []byte) error {
	s := strings.TrimSpace(string(data))
	if s == "" || s == "null" {
		n.Set = false
		n.Values = nil
		return nil
	}
	if strings.HasPrefix(s, "[") {
		var arr []float64
		if err := json.Unmarshal(data, &arr); err != nil {
			return err
		}
		n.Set = len(arr) > 0
		n.Values = arr
		return nil
	}
	var one float64
	if err := json.Unmarshal(data, &one); err != nil {
		return err
	}
	n.Set = true
	n.Values = []float64{one}
	return nil
}

var (
	loadOnce sync.Once
	iconMap  map[string]*Icon
	iconList []string
)

func loadAll() {
	loadOnce.Do(func() {
		var m map[string]*Icon
		if err := json.Unmarshal(iconsDataJSON, &m); err != nil {
			panic(fmt.Sprintf("lineicon: 解析内嵌图标数据失败：%v", err))
		}
		names := make([]string, 0, len(m))
		for k := range m {
			names = append(names, k)
		}
		sort.Strings(names)
		iconMap = m
		iconList = names
	})
}

// Get 按名称获取图标定义，不存在返回 nil。
func Get(name string) *Icon {
	loadAll()
	ic := iconMap[name]
	if ic != nil {
		ic.prepare()
	}
	return ic
}

// MustGet 按名称获取图标定义，不存在则 panic。
func MustGet(name string) *Icon {
	ic := Get(name)
	if ic == nil {
		panic(fmt.Sprintf("lineicon: 找不到图标 %q", name))
	}
	return ic
}

// Names 返回全部已内置图标的名称（按字典序）。
func Names() []string {
	loadAll()
	return slices.Clone(iconList)
}

func (ic *Icon) prepare() {
	ic.preparedOnce.Do(func() {
		entries := make([]snapEntry, 0, len(ic.W))
		for k, snap := range ic.W {
			for i := range snap.O {
				prepareLayer(&snap.O[i])
			}
			for i := range snap.F {
				prepareLayer(&snap.F[i])
			}
			for i := range snap.X {
				prepareLayer(&snap.X[i])
			}
			for i := range snap.A {
				prepareLayer(&snap.A[i])
			}
			var w float64
			fmt.Sscanf(k, "%f", &w)
			entries = append(entries, snapEntry{width: w, snap: snap})
		}
		sort.Slice(entries, func(i, j int) bool { return entries[i].width < entries[j].width })
		ic.snapOrder = entries
	})
}

func prepareLayer(l *Layer) {
	l.pathLen, l.maxSubLen = MeasurePathLength(l.D)
	if cx, cy, ok := PathCenter(l.D); ok {
		l.center = [2]float64{cx, cy}
		l.hasCenter = true
	}
}

// NormalizeStroke 规整线宽，非正数或非法数回退默认线宽 2。
func NormalizeStroke(s float64) float64 {
	if math.IsNaN(s) || math.IsInf(s, 0) || s <= 0 {
		return DefaultStroke
	}
	return round3(s)
}

// NormalizeVariant 规整变体名，未知值回退线性变体。
func NormalizeVariant(v Variant) Variant {
	switch v {
	case VariantOutline, VariantLineDuo, VariantFill, VariantSolidTint:
		return v
	default:
		return VariantOutline
	}
}

// SnapshotFor 返回最接近线宽 s 的几何快照；等距时（如 2.25 介于 2 与 2.5 之间）按线宽升序稳定取较小档位。
func (ic *Icon) SnapshotFor(s float64) *Snapshot {
	ic.prepare()
	s = NormalizeStroke(s)
	if len(ic.snapOrder) == 0 {
		return nil
	}
	best := ic.snapOrder[0]
	bestDist := math.Abs(best.width - s)
	for _, e := range ic.snapOrder[1:] {
		if d := math.Abs(e.width - s); d < bestDist {
			bestDist = d
			best = e
		}
	}
	return best.snap
}

// NeedsMask 报告该图标在指定变体与线宽下渲染时是否需要 SVG 遮罩（<mask>）或复杂路径裁切。
// 不含遮罩且无静态 tf 的图标可走高速矢量直接绘制路径；含遮罩时走完整 SVG 渲染以保持 100% 像素精确。
func (ic *Icon) NeedsMask(s float64, variant Variant) bool {
	snap := ic.SnapshotFor(s)
	variant = NormalizeVariant(variant)
	if variant == VariantFill {
		// 面性变体若存在嵌套在宿主上的细节（on != ""）或遮罩属性，需要遮罩镂空。
		for _, l := range snap.F {
			if l.On != "" || l.Gap || l.Occ || l.CutD != "" || l.Cut != nil || l.TF != "" {
				return true
			}
		}
		return false
	}
	for _, l := range snap.O {
		if l.Gap || l.Occ || l.CutD != "" || l.Cut != nil || l.TF != "" {
			return true
		}
		if variant == VariantLineDuo && l.Lit && len(l.Clip) > 0 {
			return true
		}
		if variant == VariantSolidTint && l.Tint {
			for _, m := range snap.O {
				if m.On == l.Key && m.K != "line" {
					return true
				}
			}
		}
	}
	return false
}

// PrimaryEffect 返回该图标用于界面标签展示的主动效类型名。
func (ic *Icon) PrimaryEffect() string {
	if len(ic.FX) == 0 {
		return "none"
	}
	// 优先展示更有特征的动效（如 leaf/turn/scan/orbit/wiggle/rotate/draw/variable）。
	for _, fx := range ic.FX {
		if fx.T != "" && fx.T != "keys" {
			return fx.T
		}
	}
	return ic.FX[0].T
}

func round3(v float64) float64 {
	return math.Round(v*1000) / 1000
}
