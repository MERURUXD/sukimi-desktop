package apitest

import (
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"sort"
	"strconv"
)

// Tracker 是追踪网站的公开资料，不包含登录凭据。
type Tracker struct {
	ID                      int           `json:"id"`
	Name                    string        `json:"name"`
	Icon                    string        `json:"icon"`
	IsLoggedIn              bool          `json:"isLoggedIn"`
	IsTokenExpired          bool          `json:"isTokenExpired"`
	SupportsPrivateTracking bool          `json:"supportsPrivateTracking"`
	SupportsReadingDates    bool          `json:"supportsReadingDates"`
	SupportsTrackDeletion   bool          `json:"supportsTrackDeletion"`
	Scores                  []string      `json:"scores"`
	Statuses                []TrackStatus `json:"statuses"`
}

type TrackStatus struct {
	Name  string `json:"name"`
	Value int    `json:"value"`
}

// Track 的远端编号和毫秒日期保持 LongString，避免大整数精度丢失。
type Track struct {
	ID              int     `json:"id"`
	TrackerID       int     `json:"trackerId"`
	MangaID         int     `json:"mangaId"`
	RemoteID        string  `json:"remoteId"`
	RemoteURL       string  `json:"remoteUrl"`
	Title           string  `json:"title"`
	Status          int     `json:"status"`
	LastChapterRead float64 `json:"lastChapterRead"`
	TotalChapters   int     `json:"totalChapters"`
	Score           float64 `json:"score"`
	DisplayScore    string  `json:"displayScore"`
	StartDate       string  `json:"startDate"`
	FinishDate      string  `json:"finishDate"`
	Private         bool    `json:"private"`
}

type TrackSearch struct {
	ID               int    `json:"id"`
	RemoteID         string `json:"remoteId"`
	Title            string `json:"title"`
	CoverURL         string `json:"coverUrl"`
	Summary          string `json:"summary"`
	PublishingStatus string `json:"publishingStatus"`
	PublishingType   string `json:"publishingType"`
	StartDate        string `json:"startDate"`
	TotalChapters    int    `json:"totalChapters"`
	TrackingURL      string `json:"trackingUrl"`
}

type trackRemoteKey struct {
	trackerID int
	remoteID  string
}

type trackSearchKey struct {
	trackerID int
	query     string
}

type trackFailureKey struct {
	op       string
	id       int
	isRecord bool
}

type trackingState struct {
	trackers       map[int]Tracker
	local          map[int]Track
	remote         map[trackRemoteKey]Track
	catalog        map[trackSearchKey][]TrackSearch
	searched       map[trackRemoteKey]TrackSearch
	failures       map[trackFailureKey]int
	chapterNumbers map[int]float64
	nextID         int
}

func (f *Server) trackingState() *trackingState {
	if f.tracking == nil {
		f.tracking = &trackingState{
			trackers: map[int]Tracker{1: {
				ID: 1, Name: "虚构追踪", Icon: "/tracker/fake.svg",
				SupportsPrivateTracking: true, SupportsReadingDates: true, SupportsTrackDeletion: true,
				Scores:   []string{"0", "1", "2", "3", "4", "5"},
				Statuses: []TrackStatus{{Name: "Reading", Value: 1}, {Name: "Completed", Value: 2}},
			}},
			local: map[int]Track{}, remote: map[trackRemoteKey]Track{},
			catalog: map[trackSearchKey][]TrackSearch{}, searched: map[trackRemoteKey]TrackSearch{},
			failures: map[trackFailureKey]int{}, chapterNumbers: map[int]float64{}, nextID: 1,
		}
	}
	return f.tracking
}

// SetTrackers 替换网站资料；分数和状态列表会复制，已有记录保留。
func (f *Server) SetTrackers(trackers []Tracker) {
	f.mu.Lock()
	defer f.mu.Unlock()
	s := f.trackingState()
	s.trackers = make(map[int]Tracker, len(trackers))
	for _, tracker := range trackers {
		tracker.Scores = append([]string{}, tracker.Scores...)
		tracker.Statuses = append([]TrackStatus{}, tracker.Statuses...)
		s.trackers[tracker.ID] = tracker
	}
}

// SetTracks 替换本地和远端记录；同一漫画和网站只保留最后一条。
func (f *Server) SetTracks(records []Track) {
	f.mu.Lock()
	defer f.mu.Unlock()
	s := f.trackingState()
	s.local, s.remote = map[int]Track{}, map[trackRemoteKey]Track{}
	for _, record := range records {
		if record.ID <= 0 {
			record.ID = s.nextID
		}
		s.nextID = max(s.nextID, record.ID+1)
		for id, other := range s.local {
			if other.MangaID == record.MangaID && other.TrackerID == record.TrackerID {
				delete(s.local, id)
			}
		}
		record = trackDates(record)
		s.local[record.ID] = record
		s.remote[trackRemoteKey{record.TrackerID, record.RemoteID}] = record
	}
}

// SetTrackSearch 预置搜索目录，只有实际成功搜索才会进入绑定缓存。
func (f *Server) SetTrackSearch(trackerID int, query string, results []TrackSearch) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.trackingState().catalog[trackSearchKey{trackerID, query}] = append([]TrackSearch{}, results...)
}

// SetRemoteTrack 只改变远端，FetchTrack 成功后才会更新本地。
func (f *Server) SetRemoteTrack(record Track) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.trackingState().remote[trackRemoteKey{record.TrackerID, record.RemoteID}] = trackDates(record)
}

// SetTrackChapterNumber 单独设定同步用的话数，不改变章节排序。
func (f *Server) SetTrackChapterNumber(chapterID int, number float64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.trackingState().chapterNumbers[chapterID] = number
}

// FailTracker 让指定网站的 operation 失败 times 次，0 清除失败。
func (f *Server) FailTracker(trackerID int, operation string, times int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.trackingState().failures[trackFailureKey{op: operation, id: trackerID}] = times
}

// FailTrack 让指定记录的 operation 失败 times 次，0 清除失败。
func (f *Server) FailTrack(recordID int, operation string, times int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.trackingState().failures[trackFailureKey{op: operation, id: recordID, isRecord: true}] = times
}

func trackDates(record Track) Track {
	if record.StartDate == "" {
		record.StartDate = "0"
	}
	if record.FinishDate == "" {
		record.FinishDate = "0"
	}
	return record
}

func trackJSON(value any) string {
	encoded, err := json.Marshal(value)
	if err != nil {
		return "!追踪响应无法编码"
	}
	return string(encoded)
}

func (s *trackingState) records(mangaID int) []Track {
	out := []Track{}
	for _, record := range s.local {
		if record.MangaID == mangaID {
			out = append(out, record)
		}
	}
	slices.SortFunc(out, func(a, b Track) int { return a.ID - b.ID })
	return out
}

func trackInt(value any) (int, bool) {
	n, ok := value.(float64)
	if !ok || math.IsNaN(n) || math.IsInf(n, 0) || n != math.Trunc(n) || n < 1 || n > math.MaxInt32 {
		return 0, false
	}
	return int(n), true
}

func (s *trackingState) writable(trackerID int) (Tracker, error) {
	tracker, exists := s.trackers[trackerID]
	if !exists {
		return Tracker{}, fmt.Errorf("追踪网站不存在")
	}
	if !tracker.IsLoggedIn || tracker.IsTokenExpired {
		return Tracker{}, fmt.Errorf("追踪网站未登录或登录已过期")
	}
	return tracker, nil
}

func (s *trackingState) writeFailure(op string, trackerID, recordID int) bool {
	for _, key := range []trackFailureKey{{op: op, id: trackerID}, {op: op, id: recordID, isRecord: true}} {
		if s.failures[key] > 0 {
			s.failures[key]--
			return true
		}
	}
	return false
}

func (f *Server) serveTracking(op string, vars map[string]any) (string, bool) {
	if !slices.Contains([]string{"Trackers", "MangaTracks", "TrackedMangaIds", "TrackingChapters", "SearchTracker", "BindTrack", "UpdateTrack", "FetchTrack", "UnbindTrack"}, op) {
		return "", false
	}
	s := f.trackingState()
	switch op {
	case "Trackers":
		nodes := []Tracker{}
		for _, tracker := range s.trackers {
			nodes = append(nodes, tracker)
		}
		slices.SortFunc(nodes, func(a, b Tracker) int { return a.ID - b.ID })
		return trackJSON(map[string]any{"trackers": map[string]any{"nodes": nodes}}), true
	case "MangaTracks":
		id, ok := trackInt(vars["id"])
		if !ok {
			return "!漫画编号无效", true
		}
		return trackJSON(map[string]any{"manga": map[string]any{"id": id, "trackRecords": map[string]any{"nodes": s.records(id)}}}), true
	case "TrackedMangaIds":
		ids, ok := vars["ids"].([]any)
		if !ok {
			return "!漫画编号列表无效", true
		}
		selected := map[int]bool{}
		for _, value := range ids {
			id, ok := trackInt(value)
			if !ok {
				return "!漫画编号无效", true
			}
			selected[id] = true
		}
		nodes := []Track{}
		for _, record := range s.local {
			if selected[record.MangaID] {
				nodes = append(nodes, record)
			}
		}
		slices.SortFunc(nodes, func(a, b Track) int { return a.ID - b.ID })
		return trackJSON(map[string]any{"trackRecords": map[string]any{"nodes": nodes}}), true
	case "TrackingChapters":
		id, ok := trackInt(vars["mangaId"])
		if !ok {
			return "!漫画编号无效", true
		}
		nodes := []map[string]any{}
		for _, chapter := range f.chapters(id) {
			number, exists := s.chapterNumbers[chapter.ID]
			if !exists {
				number = float64(chapter.Order)
			}
			nodes = append(nodes, map[string]any{"id": chapter.ID, "chapterNumber": number, "user": map[string]bool{"isRead": chapter.Read}})
		}
		return trackJSON(map[string]any{"chapters": map[string]any{"nodes": nodes}}), true
	case "SearchTracker", "BindTrack":
		trackerID, ok := trackInt(vars["trackerId"])
		if !ok {
			return "!追踪网站编号无效", true
		}
		tracker, err := s.writable(trackerID)
		if err != nil {
			return "!" + err.Error(), true
		}
		if op == "SearchTracker" {
			query, ok := vars["query"].(string)
			if !ok {
				return "!搜索词无效", true
			}
			if s.writeFailure(op, trackerID, 0) {
				return "!追踪搜索失败（测试）", true
			}
			nodes := append([]TrackSearch{}, s.catalog[trackSearchKey{trackerID, query}]...)
			for _, result := range nodes {
				s.searched[trackRemoteKey{trackerID, result.RemoteID}] = result
			}
			return trackJSON(map[string]any{"searchTracker": map[string]any{"trackSearches": nodes}}), true
		}
		return f.bindTrack(vars, tracker), true
	case "UpdateTrack", "FetchTrack", "UnbindTrack":
		input := vars
		if op == "UpdateTrack" {
			var ok bool
			input, ok = vars["input"].(map[string]any)
			if !ok {
				return "!追踪输入无效", true
			}
		}
		recordID, ok := trackInt(input["recordId"])
		if !ok {
			return "!追踪记录编号无效", true
		}
		record, exists := s.local[recordID]
		if !exists {
			if op == "UnbindTrack" {
				return `{"unbindTrack":{"trackRecord":null}}`, true
			}
			return "!追踪记录不存在", true
		}
		tracker, err := s.writable(record.TrackerID)
		if err != nil {
			return "!" + err.Error(), true
		}
		if f.FailWrites || s.writeFailure(op, record.TrackerID, recordID) {
			return "!追踪写入失败（测试）", true
		}
		key := trackRemoteKey{record.TrackerID, record.RemoteID}
		switch op {
		case "FetchTrack":
			fresh, exists := s.remote[key]
			if !exists {
				return "!远端追踪记录不存在", true
			}
			fresh.ID, fresh.MangaID, fresh.TrackerID, fresh.RemoteID = record.ID, record.MangaID, record.TrackerID, record.RemoteID
			s.local[record.ID] = fresh
			return trackJSON(map[string]any{"fetchTrack": map[string]any{"trackRecord": fresh}}), true
		case "UnbindTrack":
			remove, err := trackBool(input["deleteRemoteTrack"])
			if err != nil || remove && !tracker.SupportsTrackDeletion {
				return "!追踪网站不支持删除或删除参数无效", true
			}
			delete(s.local, recordID)
			if remove {
				delete(s.remote, key)
			}
			return trackJSON(map[string]any{"unbindTrack": map[string]any{"trackRecord": map[string]int{"id": recordID}}}), true
		case "UpdateTrack":
			updated, unbind, err := updateTrackInput(record, tracker, input)
			if err != nil {
				return "!" + err.Error(), true
			}
			if unbind {
				delete(s.local, recordID)
				return `{"updateTrack":{"trackRecord":null}}`, true
			}
			s.local[recordID], s.remote[key] = updated, updated
			return trackJSON(map[string]any{"updateTrack": map[string]any{"trackRecord": updated}}), true
		}
	}
	return "", false
}

func trackBool(value any) (bool, error) {
	if value == nil {
		return false, nil
	}
	b, ok := value.(bool)
	if !ok {
		return false, fmt.Errorf("布尔参数无效")
	}
	return b, nil
}

func (f *Server) bindTrack(vars map[string]any, tracker Tracker) string {
	s := f.trackingState()
	mangaID, ok := trackInt(vars["mangaId"])
	if !ok {
		return "!漫画编号无效"
	}
	remoteID, ok := vars["remoteId"].(string)
	if _, err := strconv.ParseInt(remoteID, 10, 64); !ok || err != nil {
		return "!远端编号无效"
	}
	private, err := trackBool(vars["private"])
	if err != nil || vars["private"] != nil && !tracker.SupportsPrivateTracking {
		return "!追踪网站不支持私密设置或参数无效"
	}
	key := trackRemoteKey{tracker.ID, remoteID}
	search, exists := s.searched[key]
	if !exists {
		return "!远端条目尚未在此网站搜索命中"
	}
	if f.FailWrites || s.writeFailure("BindTrack", tracker.ID, 0) {
		return "!追踪绑定失败（测试）"
	}
	for _, record := range s.local {
		if record.MangaID == mangaID && record.TrackerID == tracker.ID {
			if record.RemoteID != remoteID {
				return "!该漫画已绑定此追踪网站"
			}
			return trackJSON(map[string]any{"bindTrack": map[string]any{"trackRecord": record}})
		}
	}
	record, exists := s.remote[key]
	if !exists {
		record = trackDates(Track{RemoteID: remoteID, RemoteURL: search.TrackingURL, Title: search.Title, TotalChapters: search.TotalChapters})
		if len(tracker.Statuses) > 0 {
			record.Status = tracker.Statuses[0].Value
		}
		if len(tracker.Scores) > 0 {
			record.DisplayScore = tracker.Scores[0]
		}
	}
	record.ID, record.MangaID, record.TrackerID = s.nextID, mangaID, tracker.ID
	if vars["private"] != nil {
		record.Private = private
	}
	s.nextID++
	s.local[record.ID], s.remote[key] = record, record
	return trackJSON(map[string]any{"bindTrack": map[string]any{"trackRecord": record}})
}

func updateTrackInput(record Track, tracker Tracker, input map[string]any) (Track, bool, error) {
	keys := make([]string, 0, len(input))
	for key := range input {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		value := input[key]
		switch key {
		case "recordId":
		case "clientMutationId":
			if value != nil {
				if _, ok := value.(string); !ok {
					return record, false, fmt.Errorf("变更编号无效")
				}
			}
		case "status":
			if value == nil {
				continue
			}
			n, ok := value.(float64)
			if !ok || !slices.ContainsFunc(tracker.Statuses, func(status TrackStatus) bool { return float64(status.Value) == n }) {
				return record, false, fmt.Errorf("追踪状态无效")
			}
			record.Status = int(n)
		case "scoreString":
			if value == nil {
				continue
			}
			score, ok := value.(string)
			if !ok || !slices.Contains(tracker.Scores, score) {
				return record, false, fmt.Errorf("追踪评分无效")
			}
			record.DisplayScore = score
			record.Score, _ = strconv.ParseFloat(score, 64)
			if math.IsNaN(record.Score) || math.IsInf(record.Score, 0) {
				record.Score = 0
			}
		case "lastChapterRead":
			if value == nil {
				continue
			}
			n, ok := value.(float64)
			if !ok || math.IsNaN(n) || math.IsInf(n, 0) || n < 0 {
				return record, false, fmt.Errorf("追踪话数无效")
			}
			record.LastChapterRead = n
		case "startDate", "finishDate":
			if value == nil {
				continue
			}
			date, ok := value.(string)
			ms, err := strconv.ParseInt(date, 10, 64)
			if !ok || err != nil || ms < 0 || !tracker.SupportsReadingDates {
				return record, false, fmt.Errorf("追踪日期无效或网站不支持阅读日期")
			}
			if key == "startDate" {
				record.StartDate = date
			} else {
				record.FinishDate = date
			}
		case "private", "unbind":
			if value == nil {
				continue
			}
			b, err := trackBool(value)
			if err != nil || key == "private" && !tracker.SupportsPrivateTracking {
				return record, false, fmt.Errorf("私密参数无效或网站不支持")
			}
			if key == "private" {
				record.Private = b
			}
		default:
			return record, false, fmt.Errorf("未定义的追踪字段 %s", key)
		}
	}
	unbind, _ := trackBool(input["unbind"])
	return record, unbind, nil
}
