// Package lineicon provides icon data, SVG generation, and motion evaluation based on Kubai Icons (MIT license).
// The icons use a 24 x 24 grid designed for straight-edge pixel alignment at stroke width 2. One definition supports outline,
// line-duo, fill, and solid-tint.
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

// icons_data.json holds the icons-line definitions of Kubai Icons 0.31.1 unchanged, except that fx is always an array and
// unused metadata is dropped. Seven icons have no upstream counterpart and are drawn here on the same keylines, so redraw
// them when upstream changes its keylines: window-restore, sort-asc, sort-desc, archive-restore, library-plus, info, and
// circle-alert.
//
//go:embed icons_data.json
var iconsDataJSON []byte

type Variant string

const (
	VariantOutline   Variant = "outline"    // Outline: a single-color stroke.
	VariantLineDuo   Variant = "line-duo"   // Light inner details and accents with a dark outer outline.
	VariantFill      Variant = "fill"       // Fill: solid closed shapes with details cut out.
	VariantSolidTint Variant = "solid-tint" // Solid tint: dark strokes over a light fill.
)

// AllVariants lists all four variants in display order.
var AllVariants = []Variant{VariantOutline, VariantLineDuo, VariantFill, VariantSolidTint}

// DefaultStroke is the standard stroke width for regular weight (400).
const DefaultStroke = 2.0

// StrokePresets lists the widths for thin, regular, medium, and bold weights.
var StrokePresets = []float64{1.5, 2.0, 2.25, 2.5}

// Icon stores a line icon's geometry snapshots and animation rules.
type Icon struct {
	Name     string               `json:"name"`
	ZH       string               `json:"zh"`
	Category string               `json:"category"`
	FX       []EffectSpec         `json:"fx"`
	W        map[string]*Snapshot `json:"w"`

	// Prepare path geometry once and cache snapshots in sorted order so lookups do not walk the width map on each frame.
	preparedOnce sync.Once
	snapOrder    []snapEntry
}

type snapEntry struct {
	width float64
	snap  *Snapshot
}

// Snapshot stores the layers for one stroke-width geometry tier (1.5 / 2 / 2.5).
type Snapshot struct {
	O []Layer `json:"o"` // Stroke layers used by outline, line-duo, and solid-tint.
	F []Layer `json:"f"` // Layers used to render the fill variant.
	X []Layer `json:"x"` // Additional closed regions for solid-tint fill.
	A []Layer `json:"a"` // Enclosed areas filled by solid-tint.
}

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

	// Precomputed fields are not serialized to JSON.
	pathLen   float64
	maxSubLen float64
	center    [2]float64
	hasCenter bool
}

// CutStroke supplies the path and width for a stroked cutout, such as the gap behind a slash.
type CutStroke struct {
	D string  `json:"d"`
	W float64 `json:"w"`
}

// ClipRule describes how line-duo clips light strokes at dark stroke edges: [targetKey, kind, optionalPath].
type ClipRule struct {
	Key  string
	Kind string // "in" | "out" | "strip" | "side"
	D    string
}

// UnmarshalJSON decodes the Kubai JSON tuple, assigning up to three fields when present.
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

// EffectSpec describes one animation rule in the Kubai Icons line-motion.js format.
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

// EffectOverride contains effect settings that the fill variant can replace.
type EffectOverride struct {
	On     *TargetSpec `json:"on,omitempty"`
	Edge   *[2]float64 `json:"edge,omitempty"`
	A      *NumList    `json:"a,omitempty"`
	ClearA bool        // JSON explicitly specifies "a": null.
}

// UnmarshalJSON distinguishes an omitted alpha field from explicit null in the fill override.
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

// TargetSpec identifies either the whole icon (All) or specific layer groups.
type TargetSpec struct {
	All    bool
	Groups [][]string
}

// UnmarshalJSON accepts "all", ["a","b"], or [["a"],["b"]].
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

// NumList accepts a number or an array of numbers for the keys and from effects.
type NumList struct {
	Set    bool
	Values []float64
}

// UnmarshalJSON accepts a number or an array of numbers; null and an empty array leave the list unset.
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
			panic(fmt.Sprintf("lineicon: failed to parse embedded icon data: %v", err))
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

// Get returns the icon definition for the given name, or nil if it does not exist.
func Get(name string) *Icon {
	loadAll()
	ic := iconMap[name]
	if ic != nil {
		ic.prepare()
	}
	return ic
}

// MustGet is like Get but calls panic if the icon name is unknown.
func MustGet(name string) *Icon {
	ic := Get(name)
	if ic == nil {
		panic(fmt.Sprintf("lineicon: icon %q not found", name))
	}
	return ic
}

// Names returns all built-in icon names in lexicographic order.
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

// NormalizeStroke rounds valid positive widths to three decimal places and uses the default width of 2 for other inputs.
func NormalizeStroke(s float64) float64 {
	if math.IsNaN(s) || math.IsInf(s, 0) || s <= 0 {
		return DefaultStroke
	}
	return round3(s)
}

// NormalizeVariant returns a known variant unchanged and defaults to outline otherwise.
func NormalizeVariant(v Variant) Variant {
	switch v {
	case VariantOutline, VariantLineDuo, VariantFill, VariantSolidTint:
		return v
	default:
		return VariantOutline
	}
}

// SnapshotFor returns the stored geometry closest to stroke width s without interpolation. Equal distances favor the smaller width (for example, 2.25 selects 2 rather than 2.5).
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

// NeedsMask reports whether the variant and stroke width need SVG support for a <mask> or complex path clipping.
// A static tf can require SVG even without a mask. This is a rendering-path check, not a guarantee of 100% pixel parity.
func (ic *Icon) NeedsMask(s float64, variant Variant) bool {
	snap := ic.SnapshotFor(s)
	variant = NormalizeVariant(variant)
	if variant == VariantFill {
		// For the fill variant, an attached detail (on != "") or a mask-related attribute requires cutout handling.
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

// PrimaryEffect returns the effect type shown in the UI label.
func (ic *Icon) PrimaryEffect() string {
	if len(ic.FX) == 0 {
		return "none"
	}
	// Prefer the first nonempty effect other than keys (for example, leaf/turn/scan/orbit/wiggle/rotate/draw/variable).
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
