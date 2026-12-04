// Package events 负责把恒生官网的检讨公告解析成可审计的事件文件。
package events

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"time"

	"index-tracker/internal/model"
	"index-tracker/internal/source/hsi"
)

// Manager 维护 data/events 目录。
type Manager struct {
	// Dir 存放解析后的事件 JSON，随仓库提交。
	Dir string
	// CacheDir 存放下载的原始 PDF / XLSX 与 pdftotext 文本，不入库。
	CacheDir string
	Client   *hsi.Client
	Warnings []string
}

// New 创建管理器；cacheDir 用于缓存原始公告文件。
func New(dir, cacheDir string, client *hsi.Client) *Manager {
	return &Manager{Dir: dir, CacheDir: cacheDir, Client: client}
}

type sourceState struct {
	Processed []processedDoc `json:"processed"`
}

type processedDoc struct {
	URL    string `json:"url"`
	Date   int    `json:"date"`
	Kind   string `json:"kind"`
	Result string `json:"result"`
}

// Update 发现并解析新公告，返回是否有改动。
func (m *Manager) Update(ctx context.Context) (bool, error) {
	if err := os.MkdirAll(m.CacheDir, 0o755); err != nil {
		return false, err
	}
	files, err := m.Load()
	if err != nil {
		return false, err
	}
	state := m.loadState()
	done := map[string]bool{}
	for _, p := range state.Processed {
		done[p.URL] = true
	}

	docs, err := m.Client.Discover(ctx)
	if err != nil {
		return false, fmt.Errorf("获取公告清单失败: %w", err)
	}

	// 先处理旗舰 PDF，因为主题指数需要复用其生效日。
	byDate := map[model.Date]model.Date{}
	for _, events := range files {
		for _, ev := range events.Events {
			if ev.Kind == "quarterly" {
				byDate[model.Date(ev.AnnounceDate)] = model.Date(ev.EffectiveDate)
			}
		}
	}

	changed := false
	for _, kind := range []string{"flagship", "thematic"} {
		for _, doc := range docs {
			if doc.Kind != kind || done[doc.URL] {
				continue
			}
			path, err := m.Client.Download(ctx, doc, m.CacheDir)
			if err != nil {
				m.Warnings = append(m.Warnings, fmt.Sprintf("下载失败 %s: %v", doc.URL, err))
				continue
			}
			switch kind {
			case "flagship":
				text, err := hsi.ExtractText(path)
				if err != nil {
					m.Warnings = append(m.Warnings, fmt.Sprintf("PDF 解析失败 %s: %v", doc.URL, err))
					continue
				}
				review, err := hsi.ParseReview(text, doc.PublishDate, doc.URL)
				for _, w := range review.Warnings {
					m.Warnings = append(m.Warnings, fmt.Sprintf("%s: %s", doc.URL, w))
				}
				if err != nil {
					m.Warnings = append(m.Warnings, fmt.Sprintf("检讨解析失败 %s: %v", doc.URL, err))
					continue
				}
				for _, ev := range review.Events {
					if !mergeEvent(files, ev) {
						continue
					}
					changed = true
					byDate[model.Date(ev.AnnounceDate)] = model.Date(ev.EffectiveDate)
				}
			case "thematic":
				changes, err := hsi.ParseThematicXLSX(path)
				if err != nil {
					m.Warnings = append(m.Warnings, fmt.Sprintf("XLSX 解析失败 %s: %v", doc.URL, err))
					continue
				}
				effective, ok := byDate[doc.PublishDate]
				inferred := false
				if !ok {
					effective = inferEffective(doc.PublishDate)
					inferred = true
					m.Warnings = append(m.Warnings, fmt.Sprintf("%s 未找到同日旗舰公告，生效日按第三个周一推导为 %s", doc.URL, effective))
				}
				for _, code := range []string{"HSIII", "HSHCI"} {
					change, ok := changes[code]
					if !ok || (len(change.Added) == 0 && len(change.Removed) == 0) {
						continue
					}
					ev := model.Event{
						ID:                fmt.Sprintf("%s-%d-thematic", code, effective),
						IndexCode:         code,
						Kind:              "thematic",
						AnnounceDate:      int(doc.PublishDate),
						CalcDate:          int(doc.PublishDate),
						EffectiveDate:     int(effective),
						EffectiveInferred: inferred,
						Added:             change.Added,
						Removed:           change.Removed,
						Source:            doc.URL,
					}
					if mergeEvent(files, ev) {
						changed = true
					}
				}
			}
			state.Processed = append(state.Processed, processedDoc{
				URL: doc.URL, Date: int(doc.PublishDate), Kind: kind, Result: "ok",
			})
			done[doc.URL] = true
		}
	}

	if changed {
		if err := m.Save(files); err != nil {
			return false, err
		}
	}
	if err := m.saveState(state); err != nil {
		return false, err
	}
	return changed, nil
}

// Load 读取全部事件文件。
func (m *Manager) Load() (map[string]*model.EventsFile, error) {
	out := map[string]*model.EventsFile{}
	entries, err := os.ReadDir(m.Dir)
	if os.IsNotExist(err) {
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	for _, entry := range entries {
		if entry.IsDir() || filepath.Ext(entry.Name()) != ".json" || entry.Name() == "_sources.json" {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(m.Dir, entry.Name()))
		if err != nil {
			return nil, err
		}
		var file model.EventsFile
		if err := json.Unmarshal(raw, &file); err != nil {
			return nil, fmt.Errorf("解析 %s 失败: %w", entry.Name(), err)
		}
		if file.Code == "" {
			continue
		}
		out[file.Code] = &file
	}
	return out, nil
}

// Save 按指数写回事件文件。
func (m *Manager) Save(files map[string]*model.EventsFile) error {
	if err := os.MkdirAll(m.Dir, 0o755); err != nil {
		return err
	}
	for code, file := range files {
		sortEvents(file.Events)
		raw, err := json.MarshalIndent(file, "", "  ")
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(m.Dir, code+".json"), append(raw, '\n'), 0o644); err != nil {
			return err
		}
	}
	return nil
}

func sortEvents(list []model.Event) {
	sort.Slice(list, func(i, j int) bool {
		if list[i].EffectiveDate == list[j].EffectiveDate {
			return list[i].ID < list[j].ID
		}
		return list[i].EffectiveDate < list[j].EffectiveDate
	})
}

func mergeEvent(files map[string]*model.EventsFile, ev model.Event) bool {
	file, ok := files[ev.IndexCode]
	if !ok {
		file = &model.EventsFile{Code: ev.IndexCode}
		files[ev.IndexCode] = file
	}
	for _, existing := range file.Events {
		if existing.ID == ev.ID {
			return false
		}
	}
	file.Events = append(file.Events, ev)
	sortEvents(file.Events)
	return true
}

func (m *Manager) loadState() sourceState {
	var state sourceState
	raw, err := os.ReadFile(filepath.Join(m.Dir, "_sources.json"))
	if err == nil {
		_ = json.Unmarshal(raw, &state)
	}
	return state
}

func (m *Manager) saveState(state sourceState) error {
	raw, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(m.Dir, "_sources.json"), append(raw, '\n'), 0o644)
}

// inferEffective：公告后的第三个周一。
func inferEffective(announce model.Date) model.Date {
	t := announce.Time()
	for t.Weekday() != time.Monday {
		t = t.AddDate(0, 0, 1)
	}
	t = t.AddDate(0, 0, 14)
	return model.Date(t.Year()*10000 + int(t.Month())*100 + t.Day())
}
