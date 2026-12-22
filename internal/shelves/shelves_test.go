package shelves

import (
	"errors"
	"math"
	"slices"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

func TestValidateRuleAndDefinition(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		def     backend.SmartShelfDefinition
		wantErr error
	}{
		{
			name: "valid all rule kinds",
			def: backend.SmartShelfDefinition{
				Name:     "综合书架",
				Position: 0,
				Match:    MatchAll,
				Rules: []backend.SmartShelfRule{
					{Field: FieldStarted, Op: OpIs},
					{Field: FieldFavorite, Op: OpIsNot},
					{Field: FieldLater, Op: OpIs},
					{Field: FieldNSFW, Op: OpIsNot},
					{Field: FieldCategory, Op: OpIs, Number: 3},
					{Field: FieldSource, Op: OpIsNot, Number: 4242},
					{Field: FieldAuthor, Op: OpIs, Text: "虚构作者"},
					{Field: FieldGenre, Op: OpIsNot, Text: "科幻"},
					{Field: FieldTag, Op: OpIs, Text: "连载"},
					{Field: FieldUnread, Op: OpGte, Number: 5},
					{Field: FieldDownloaded, Op: OpLte, Number: 10},
					{Field: FieldDownloadedUnread, Op: OpEq, Number: 0},
					{Field: FieldLastReadDays, Op: OpLte, Number: 7},
					{Field: FieldUpdatedDays, Op: OpGte, Number: 1},
					{Field: FieldEstimatedMinutes, Op: OpLte, Number: 0},
				},
			},
		},
		{
			name: "unknown future field preserved verbatim",
			def: backend.SmartShelfDefinition{
				Name:     "未来规则",
				Position: 2,
				Match:    MatchAny,
				Rules: []backend.SmartShelfRule{
					{Field: "futureMetric", Op: "between", Number: 42, Text: "x"},
				},
			},
		},
		{
			name: "empty name",
			def: backend.SmartShelfDefinition{
				Name:  "   ",
				Match: MatchAll,
				Rules: []backend.SmartShelfRule{{Field: FieldFavorite, Op: OpIs}},
			},
			wantErr: ErrEmptyName,
		},
		{
			name: "negative position",
			def: backend.SmartShelfDefinition{
				Name:     "负位置",
				Position: -1,
				Match:    MatchAll,
				Rules:    []backend.SmartShelfRule{{Field: FieldFavorite, Op: OpIs}},
			},
			wantErr: ErrNegativePosition,
		},
		{
			name: "invalid match",
			def: backend.SmartShelfDefinition{
				Name:  "错误模式",
				Match: "none",
				Rules: []backend.SmartShelfRule{{Field: FieldFavorite, Op: OpIs}},
			},
			wantErr: ErrInvalidMatch,
		},
		{
			name: "empty rules",
			def: backend.SmartShelfDefinition{
				Name:  "空规则",
				Match: MatchAll,
			},
			wantErr: ErrEmptyRules,
		},
		{
			name: "empty field",
			def: backend.SmartShelfDefinition{
				Name:  "空字段",
				Match: MatchAll,
				Rules: []backend.SmartShelfRule{{Field: "", Op: OpIs}},
			},
			wantErr: ErrEmptyField,
		},
		{
			name: "empty op",
			def: backend.SmartShelfDefinition{
				Name:  "空操作",
				Match: MatchAll,
				Rules: []backend.SmartShelfRule{{Field: FieldFavorite, Op: ""}},
			},
			wantErr: ErrEmptyOp,
		},
		{
			name: "bad op for bool field",
			def: backend.SmartShelfDefinition{
				Name:  "错布尔操作",
				Match: MatchAll,
				Rules: []backend.SmartShelfRule{{Field: FieldFavorite, Op: OpEq}},
			},
			wantErr: ErrInvalidOp,
		},
		{
			name: "bad op for numeric field",
			def: backend.SmartShelfDefinition{
				Name:  "错数字操作",
				Match: MatchAll,
				Rules: []backend.SmartShelfRule{{Field: FieldUnread, Op: "gt", Number: 5}},
			},
			wantErr: ErrInvalidOp,
		},
		{
			name: "source ID placed in Text instead of Number",
			def: backend.SmartShelfDefinition{
				Name:  "图源错位",
				Match: MatchAll,
				Rules: []backend.SmartShelfRule{{Field: FieldSource, Op: OpIs, Text: "4242"}},
			},
			wantErr: ErrSourceIDInText,
		},
		{
			name: "source ID placed in both Number and Text",
			def: backend.SmartShelfDefinition{
				Name:  "图源双填",
				Match: MatchAll,
				Rules: []backend.SmartShelfRule{{Field: FieldSource, Op: OpIs, Number: 4242, Text: "4242"}},
			},
			wantErr: ErrSourceIDInText,
		},
		{
			name: "source zero Number",
			def: backend.SmartShelfDefinition{
				Name:  "图源零",
				Match: MatchAll,
				Rules: []backend.SmartShelfRule{{Field: FieldSource, Op: OpIs, Number: 0}},
			},
			wantErr: ErrInvalidID,
		},
		{
			name: "category negative ID",
			def: backend.SmartShelfDefinition{
				Name:  "分类负",
				Match: MatchAll,
				Rules: []backend.SmartShelfRule{{Field: FieldCategory, Op: OpIs, Number: -2}},
			},
			wantErr: ErrInvalidID,
		},
		{
			name: "text rule blank",
			def: backend.SmartShelfDefinition{
				Name:  "空文本",
				Match: MatchAll,
				Rules: []backend.SmartShelfRule{{Field: FieldAuthor, Op: OpIs, Text: "  "}},
			},
			wantErr: ErrEmptyText,
		},
		{
			name: "numeric rule negative",
			def: backend.SmartShelfDefinition{
				Name:  "负数",
				Match: MatchAll,
				Rules: []backend.SmartShelfRule{{Field: FieldUnread, Op: OpGte, Number: -1}},
			},
			wantErr: ErrNegativeNumber,
		},
		{
			name: "estimatedMinutes negative",
			def: backend.SmartShelfDefinition{
				Name:  "负时长",
				Match: MatchAll,
				Rules: []backend.SmartShelfRule{{Field: FieldEstimatedMinutes, Op: OpLte, Number: -5}},
			},
			wantErr: ErrNegativeNumber,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			err := ValidateDefinition(tc.def)
			if tc.wantErr == nil {
				if err != nil {
					t.Fatalf("ValidateDefinition unexpected err: %v", err)
				}
				return
			}
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("ValidateDefinition err = %v; want %v", err, tc.wantErr)
			}
		})
	}
}

func TestValidateOrder(t *testing.T) {
	t.Parallel()

	if err := ValidateOrder(nil); err != nil {
		t.Fatalf("empty ValidateOrder err = %v", err)
	}
	if err := ValidateOrder([]backend.SmartShelfOrder{
		{ID: 1, Revision: 2, Position: 0},
		{ID: 2, Revision: 1, Position: 1},
	}); err != nil {
		t.Fatalf("valid ValidateOrder err = %v", err)
	}
	for name, bad := range map[string][]backend.SmartShelfOrder{
		"zero id":       {{ID: 0, Revision: 1, Position: 0}},
		"zero revision": {{ID: 1, Revision: 0, Position: 0}},
		"neg position":  {{ID: 1, Revision: 1, Position: -1}},
		"duplicate id":  {{ID: 1, Revision: 1, Position: 0}, {ID: 1, Revision: 2, Position: 1}},
	} {
		if err := ValidateOrder(bad); !errors.Is(err, ErrInvalidOrder) {
			t.Fatalf("%s: err = %v; want ErrInvalidOrder", name, err)
		}
	}
}

func TestCombineMatchTruthTable(t *testing.T) {
	t.Parallel()

	// Complete 2-input truth tables for "all" and "any".
	tests := []struct {
		match string
		a, b  TriState
		want  TriState
	}{
		// all
		{MatchAll, MatchYes, MatchYes, MatchYes},
		{MatchAll, MatchYes, MatchNo, MatchNo},
		{MatchAll, MatchYes, MatchUnknown, MatchUnknown},
		{MatchAll, MatchNo, MatchYes, MatchNo},
		{MatchAll, MatchNo, MatchNo, MatchNo},
		{MatchAll, MatchNo, MatchUnknown, MatchNo},
		{MatchAll, MatchUnknown, MatchYes, MatchUnknown},
		{MatchAll, MatchUnknown, MatchNo, MatchNo},
		{MatchAll, MatchUnknown, MatchUnknown, MatchUnknown},
		// any
		{MatchAny, MatchYes, MatchYes, MatchYes},
		{MatchAny, MatchYes, MatchNo, MatchYes},
		{MatchAny, MatchYes, MatchUnknown, MatchYes},
		{MatchAny, MatchNo, MatchYes, MatchYes},
		{MatchAny, MatchNo, MatchNo, MatchNo},
		{MatchAny, MatchNo, MatchUnknown, MatchUnknown},
		{MatchAny, MatchUnknown, MatchYes, MatchYes},
		{MatchAny, MatchUnknown, MatchNo, MatchUnknown},
		{MatchAny, MatchUnknown, MatchUnknown, MatchUnknown},
		// unknown match mode fails closed
		{"futureMode", MatchYes, MatchYes, MatchUnknown},
		{"", MatchNo, MatchNo, MatchUnknown},
	}

	for _, tc := range tests {
		got := CombineMatch(tc.match, tc.a, tc.b)
		if got != tc.want {
			t.Errorf("CombineMatch(%q, %v, %v) = %v; want %v", tc.match, tc.a, tc.b, got, tc.want)
		}
	}
	if got := CombineMatch(MatchAll); got != MatchUnknown {
		t.Errorf("CombineMatch(all, empty) = %v; want unknown", got)
	}
	if got := CombineMatch(MatchAny); got != MatchUnknown {
		t.Errorf("CombineMatch(any, empty) = %v; want unknown", got)
	}
}

func TestEvalEstimatedMinutesUnknownNeverEqualsZero(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		rule backend.SmartShelfRule
		dur  time.Duration
		ok   bool
		want TriState
	}{
		{"unknown never matches lte 0", backend.SmartShelfRule{Field: FieldEstimatedMinutes, Op: OpLte, Number: 0}, 0, false, MatchUnknown},
		{"unknown never matches eq 0", backend.SmartShelfRule{Field: FieldEstimatedMinutes, Op: OpEq, Number: 0}, 0, false, MatchUnknown},
		{"unknown never matches gte 0", backend.SmartShelfRule{Field: FieldEstimatedMinutes, Op: OpGte, Number: 0}, 0, false, MatchUnknown},
		{"unknown never matches lte 60", backend.SmartShelfRule{Field: FieldEstimatedMinutes, Op: OpLte, Number: 60}, 0, false, MatchUnknown},
		{"negative duration is unknown", backend.SmartShelfRule{Field: FieldEstimatedMinutes, Op: OpLte, Number: 10}, -time.Minute, true, MatchUnknown},
		{"negative threshold is unknown", backend.SmartShelfRule{Field: FieldEstimatedMinutes, Op: OpGte, Number: -1}, 5 * time.Minute, true, MatchUnknown},
		{"known 0 matches eq 0", backend.SmartShelfRule{Field: FieldEstimatedMinutes, Op: OpEq, Number: 0}, 0, true, MatchYes},
		{"known 0 matches lte 0", backend.SmartShelfRule{Field: FieldEstimatedMinutes, Op: OpLte, Number: 0}, 0, true, MatchYes},
		{"known 1s rounds to 1m and fails lte 0", backend.SmartShelfRule{Field: FieldEstimatedMinutes, Op: OpLte, Number: 0}, time.Second, true, MatchNo},
		{"known 1s rounds to 1m and matches eq 1", backend.SmartShelfRule{Field: FieldEstimatedMinutes, Op: OpEq, Number: 1}, time.Second, true, MatchYes},
		{"known 10m30s rounds to 11m and fails lte 10", backend.SmartShelfRule{Field: FieldEstimatedMinutes, Op: OpLte, Number: 10}, 10*time.Minute + 30*time.Second, true, MatchNo},
		{"known 10m30s rounds to 11m and matches gte 11", backend.SmartShelfRule{Field: FieldEstimatedMinutes, Op: OpGte, Number: 11}, 10*time.Minute + 30*time.Second, true, MatchYes},
		{"known 10m matches eq 10", backend.SmartShelfRule{Field: FieldEstimatedMinutes, Op: OpEq, Number: 10}, 10 * time.Minute, true, MatchYes},
		{"known 10m30s rounds to 11m and fails eq 10", backend.SmartShelfRule{Field: FieldEstimatedMinutes, Op: OpEq, Number: 10}, 10*time.Minute + 30*time.Second, true, MatchNo},
		{"overflow threshold lte maxInt64", backend.SmartShelfRule{Field: FieldEstimatedMinutes, Op: OpLte, Number: math.MaxInt64}, 5 * time.Minute, true, MatchYes},
		{"overflow threshold gte maxInt64", backend.SmartShelfRule{Field: FieldEstimatedMinutes, Op: OpGte, Number: math.MaxInt64}, 5 * time.Minute, true, MatchNo},
		{"future op stays unknown", backend.SmartShelfRule{Field: FieldEstimatedMinutes, Op: "between", Number: 10}, 5 * time.Minute, true, MatchUnknown},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := EvalEstimatedMinutes(tc.rule, tc.dur, tc.ok); got != tc.want {
				t.Fatalf("EvalEstimatedMinutes(%+v, %v, %v) = %v; want %v", tc.rule, tc.dur, tc.ok, got, tc.want)
			}
		})
	}
}

func TestEvalEstimatedMinutesRoundingTable(t *testing.T) {
	t.Parallel()

	// Canonical rounding contract matching #374 readspeed.EstimatedMinutes / rsDuration:
	// exact 0 -> 0m; positive -> max(1, int64(math.Round(d.Minutes()))).
	cases := []struct {
		dur  time.Duration
		mins int64
	}{
		{0, 0},
		{30 * time.Second, 1},
		{59 * time.Second, 1},
		{time.Minute, 1},
		{10*time.Minute + time.Second, 10},
		{10*time.Minute + 20*time.Second, 10},
		{10*time.Minute + 30*time.Second, 11},
	}

	for _, tc := range cases {
		for _, threshold := range []int64{0, 1, 10, 11} {
			wantEq, wantGte, wantLte := MatchNo, MatchNo, MatchNo
			if tc.mins == threshold {
				wantEq = MatchYes
			}
			if tc.mins >= threshold {
				wantGte = MatchYes
			}
			if tc.mins <= threshold {
				wantLte = MatchYes
			}
			if got := EvalEstimatedMinutes(backend.SmartShelfRule{Field: FieldEstimatedMinutes, Op: OpEq, Number: threshold}, tc.dur, true); got != wantEq {
				t.Errorf("dur=%v eq %d (rounded %d) = %v; want %v", tc.dur, threshold, tc.mins, got, wantEq)
			}
			if got := EvalEstimatedMinutes(backend.SmartShelfRule{Field: FieldEstimatedMinutes, Op: OpGte, Number: threshold}, tc.dur, true); got != wantGte {
				t.Errorf("dur=%v gte %d (rounded %d) = %v; want %v", tc.dur, threshold, tc.mins, got, wantGte)
			}
			if got := EvalEstimatedMinutes(backend.SmartShelfRule{Field: FieldEstimatedMinutes, Op: OpLte, Number: threshold}, tc.dur, true); got != wantLte {
				t.Errorf("dur=%v lte %d (rounded %d) = %v; want %v", tc.dur, threshold, tc.mins, got, wantLte)
			}
		}
	}
}

func TestEvaluateResultModesAndPreservation(t *testing.T) {
	t.Parallel()

	durations := map[int]time.Duration{
		1: 8 * time.Minute,
		2: 15 * time.Minute,
		// 3 intentionally missing -> unknown
		4: 0,
	}
	durFn := func(id int) (time.Duration, bool) {
		d, ok := durations[id]
		return d, ok
	}

	t.Run("server-only preserves matched and unknown verbatim", func(t *testing.T) {
		t.Parallel()
		res := backend.SmartShelfResult{
			SmartShelf: backend.SmartShelf{
				ID:       10,
				Revision: 2,
				SmartShelfDefinition: backend.SmartShelfDefinition{
					Name:  "未读五话",
					Match: MatchAll,
					Rules: []backend.SmartShelfRule{{Field: FieldUnread, Op: OpGte, Number: 5}},
				},
			},
			Matched: []int{1, 1, 2},
			Unknown: []int{3, 2}, // 2 overlaps -> fail closed to Unknown
		}
		v := EvaluateResult(res, durFn)
		if v.ClientEvaluated {
			t.Fatal("server-only shelf must not claim ClientEvaluated")
		}
		if !slices.Equal(v.Membership.Matched, []int{1}) {
			t.Fatalf("Matched = %v; want [1]", v.Membership.Matched)
		}
		if !slices.Equal(v.Membership.Unknown, []int{3, 2}) {
			t.Fatalf("Unknown = %v; want [3 2]", v.Membership.Unknown)
		}
		if !v.SafeForAutoDownload || v.BlockReason != "" {
			t.Fatalf("expected auto-download safe, got safe=%v reason=%q", v.SafeForAutoDownload, v.BlockReason)
		}
	})

	t.Run("client-only all shelf promotes known match and excludes over limit", func(t *testing.T) {
		t.Parallel()
		res := backend.SmartShelfResult{
			SmartShelf: backend.SmartShelf{
				ID:       11,
				Revision: 1,
				SmartShelfDefinition: backend.SmartShelfDefinition{
					Name:  "十分钟内",
					Match: MatchAll,
					Rules: []backend.SmartShelfRule{
						{Field: FieldEstimatedMinutes, Op: OpLte, Number: 10},
					},
				},
				BackgroundBlock: BlockClientOnly,
			},
			Unknown: []int{1, 2, 3, 4},
		}
		v := EvaluateResult(res, durFn)
		if !v.ClientEvaluated {
			t.Fatal("expected ClientEvaluated = true")
		}
		if !slices.Equal(v.Membership.Matched, []int{1, 4}) {
			t.Fatalf("Matched = %v; want [1 4]", v.Membership.Matched)
		}
		if !slices.Equal(v.Membership.Unknown, []int{3}) {
			t.Fatalf("Unknown = %v; want [3]", v.Membership.Unknown)
		}
		if v.SafeForAutoDownload || v.BlockReason != BlockClientOnly {
			t.Fatalf("expected clientOnly block, got safe=%v reason=%q", v.SafeForAutoDownload, v.BlockReason)
		}
	})

	t.Run("all with estimatedMinutes lte 0 never matches unknown duration", func(t *testing.T) {
		t.Parallel()
		res := backend.SmartShelfResult{
			SmartShelf: backend.SmartShelf{
				ID:       12,
				Revision: 1,
				SmartShelfDefinition: backend.SmartShelfDefinition{
					Name:  "零分钟",
					Match: MatchAll,
					Rules: []backend.SmartShelfRule{{Field: FieldEstimatedMinutes, Op: OpLte, Number: 0}},
				},
				BackgroundBlock: BlockClientOnly,
			},
			Unknown: []int{3, 4},
		}
		v := EvaluateResult(res, durFn)
		if !slices.Equal(v.Membership.Matched, []int{4}) {
			t.Fatalf("Matched = %v; want [4]", v.Membership.Matched)
		}
		if !slices.Equal(v.Membership.Unknown, []int{3}) {
			t.Fatalf("Unknown = %v; want [3]", v.Membership.Unknown)
		}
	})

	t.Run("mixed all with category or missingCategory fails closed when client matches", func(t *testing.T) {
		t.Parallel()
		for _, block := range []string{BlockClientOnly, BlockMissingCategory} {
			res := backend.SmartShelfResult{
				SmartShelf: backend.SmartShelf{
					ID:       13,
					Revision: 1,
					SmartShelfDefinition: backend.SmartShelfDefinition{
						Name:  "分类十分钟",
						Match: MatchAll,
						Rules: []backend.SmartShelfRule{
							{Field: FieldCategory, Op: OpIs, Number: 3},
							{Field: FieldEstimatedMinutes, Op: OpLte, Number: 10},
						},
					},
					BackgroundBlock: block,
				},
				Unknown: []int{1, 2, 3, 4},
			}
			v := EvaluateResult(res, durFn)
			if len(v.Membership.Matched) != 0 {
				t.Fatalf("block=%q: Matched = %v; want empty (fail closed)", block, v.Membership.Matched)
			}
			if !slices.Equal(v.Membership.Unknown, []int{1, 3, 4}) {
				t.Fatalf("block=%q: Unknown = %v; want [1 3 4]", block, v.Membership.Unknown)
			}
			if v.SafeForAutoDownload || v.BlockReason != block {
				t.Fatalf("block=%q: safe=%v reason=%q", block, v.SafeForAutoDownload, v.BlockReason)
			}
		}
	})

	t.Run("mixed any with downloadedUnread keeps server matches, promotes client matches, fails closed on client no", func(t *testing.T) {
		t.Parallel()
		res := backend.SmartShelfResult{
			SmartShelf: backend.SmartShelf{
				ID:       14,
				Revision: 1,
				SmartShelfDefinition: backend.SmartShelfDefinition{
					Name:  "下载未读或短篇",
					Match: MatchAny,
					Rules: []backend.SmartShelfRule{
						{Field: FieldDownloadedUnread, Op: OpGte, Number: 1},
						{Field: FieldEstimatedMinutes, Op: OpLte, Number: 10},
					},
				},
				BackgroundBlock: BlockClientOnly,
			},
			Matched: []int{99}, // server confirmed downloadedUnread >= 1
			Unknown: []int{1, 2, 3},
		}
		v := EvaluateResult(res, durFn)
		if !slices.Equal(v.Membership.Matched, []int{99, 1}) {
			t.Fatalf("Matched = %v; want [99 1]", v.Membership.Matched)
		}
		// 2 fails estimatedMinutes (15m > 10m), but downloadedUnread may be unknown on server -> stays Unknown.
		if !slices.Equal(v.Membership.Unknown, []int{2, 3}) {
			t.Fatalf("Unknown = %v; want [2 3]", v.Membership.Unknown)
		}
	})

	t.Run("mixed all with lastReadDays and estimatedMinutes fails closed when client matches", func(t *testing.T) {
		t.Parallel()
		res := backend.SmartShelfResult{
			SmartShelf: backend.SmartShelf{
				ID:       15,
				Revision: 1,
				SmartShelfDefinition: backend.SmartShelfDefinition{
					Name:  "近七天短篇",
					Match: MatchAll,
					Rules: []backend.SmartShelfRule{
						{Field: FieldLastReadDays, Op: OpLte, Number: 7},
						{Field: FieldEstimatedMinutes, Op: OpLte, Number: 10},
					},
				},
				BackgroundBlock: BlockClientOnly,
			},
			Unknown: []int{1, 2},
		}
		v := EvaluateResult(res, durFn)
		if len(v.Membership.Matched) != 0 {
			t.Fatalf("Matched = %v; want empty", v.Membership.Matched)
		}
		if !slices.Equal(v.Membership.Unknown, []int{1}) {
			t.Fatalf("Unknown = %v; want [1]", v.Membership.Unknown)
		}
	})

	t.Run("unknown field, unknown op on known field, and unknown BackgroundBlock preserved verbatim", func(t *testing.T) {
		t.Parallel()
		futureRule := backend.SmartShelfRule{Field: "futureMetric", Op: "between", Number: 7, Text: "y"}
		futureOpRule := backend.SmartShelfRule{Field: FieldUnread, Op: "near", Number: 3}
		res := backend.SmartShelfResult{
			SmartShelf: backend.SmartShelf{
				ID:       15,
				Revision: 4,
				SmartShelfDefinition: backend.SmartShelfDefinition{
					Name:  "未来书架",
					Match: MatchAll,
					Rules: []backend.SmartShelfRule{futureRule, futureOpRule},
				},
				BackgroundBlock: "futureBlockReason",
			},
			Unknown: []int{1},
		}
		v := EvaluateResult(res, durFn)
		if !v.HasUnknownRules {
			t.Fatal("expected HasUnknownRules = true")
		}
		if !slices.Equal(v.Rules, []backend.SmartShelfRule{futureRule, futureOpRule}) {
			t.Fatalf("rules were mutated/dropped: %+v", v.Rules)
		}
		if v.BackgroundBlock != "futureBlockReason" || v.BlockReason != "futureBlockReason" {
			t.Fatalf("BackgroundBlock = %q, BlockReason = %q", v.BackgroundBlock, v.BlockReason)
		}
		if !BlocksAutoDownload(v.SmartShelf) || v.SafeForAutoDownload {
			t.Fatal("unknown BackgroundBlock must block auto-download")
		}
	})

	t.Run("any shelf with downloadDependent or unknown BackgroundBlock is still blocked", func(t *testing.T) {
		t.Parallel()
		for _, reason := range []string{BlockMissingCategory, BlockInvalidRule, BlockClientOnly, BlockDownloadDependent, "futureReason"} {
			sh := backend.SmartShelf{
				ID:       20,
				Revision: 1,
				SmartShelfDefinition: backend.SmartShelfDefinition{
					Name:  "阻断",
					Match: MatchAny,
					Rules: []backend.SmartShelfRule{{Field: FieldFavorite, Op: OpIs}},
				},
				BackgroundBlock: reason,
			}
			if !BlocksAutoDownload(sh) || SafeForAutoDownload(sh) || AutoDownloadBlockReason(sh) != reason {
				t.Fatalf("reason=%q: blocked=%v safe=%v gotReason=%q",
					reason, BlocksAutoDownload(sh), SafeForAutoDownload(sh), AutoDownloadBlockReason(sh))
			}
		}
		// Even if server omitted BackgroundBlock, local clientOnly/downloadDependent rules fail closed.
		dlShelf := backend.SmartShelf{
			ID:       21,
			Revision: 1,
			SmartShelfDefinition: backend.SmartShelfDefinition{
				Name:  "下载相关",
				Match: MatchAny,
				Rules: []backend.SmartShelfRule{{Field: FieldDownloaded, Op: OpGte, Number: 1}},
			},
		}
		if SafeForAutoDownload(dlShelf) || AutoDownloadBlockReason(dlShelf) != BlockDownloadDependent {
			t.Fatalf("dlShelf safe=%v reason=%q", SafeForAutoDownload(dlShelf), AutoDownloadBlockReason(dlShelf))
		}
	})
}

func TestBuildViewsSortsByPositionThenID(t *testing.T) {
	t.Parallel()

	input := []backend.SmartShelfResult{
		{SmartShelf: backend.SmartShelf{ID: 3, SmartShelfDefinition: backend.SmartShelfDefinition{Position: 1, Name: "C"}}},
		{SmartShelf: backend.SmartShelf{ID: 1, SmartShelfDefinition: backend.SmartShelfDefinition{Position: 1, Name: "A"}}},
		{SmartShelf: backend.SmartShelf{ID: 2, SmartShelfDefinition: backend.SmartShelfDefinition{Position: 0, Name: "B"}}},
	}
	views, byID := BuildViews(input, nil)
	if len(views) != 3 || views[0].ID != 2 || views[1].ID != 1 || views[2].ID != 3 {
		t.Fatalf("sorted order = [%d %d %d]; want [2 1 3]", views[0].ID, views[1].ID, views[2].ID)
	}
	if byID[1].Name != "A" || byID[2].Name != "B" || byID[3].Name != "C" {
		t.Fatalf("byID mismatch: %+v", byID)
	}
	// Original slice order untouched.
	if input[0].ID != 3 {
		t.Fatal("BuildViews must not mutate caller slice")
	}
}
