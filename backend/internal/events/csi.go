package events

import (
	"context"
	"fmt"
	"sort"
	"time"

	"index-tracker/internal/model"
	"index-tracker/internal/source/csindex"
)

// UpdateCSI 用中证官网的“当前样本 / 拟生效样本”生成定期调样事件。
//
// 中证只在指数页公布拟生效样本，没有历史样本接口，所以只能同步尚未生效的那一次调样；
// 事件一旦写入 data/events 就会保留，后续 update 不会删除。
func (m *Manager) UpdateCSI(ctx context.Context, client *csindex.Client) (bool, error) {
	files, err := m.Load()
	if err != nil {
		return false, err
	}
	now := time.Now().In(time.FixedZone("HKT", 8*3600))
	today := model.Date(now.Year()*10000 + int(now.Month())*100 + now.Day())

	changed := false
	for _, def := range model.Indices {
		if def.Family != model.FamilyCSI {
			continue
		}
		_, current, ok, err := client.Sample(ctx, def.Code, false)
		if err != nil {
			m.Warnings = append(m.Warnings, fmt.Sprintf("%s 当前样本读取失败: %v", def.Code, err))
			continue
		}
		if !ok {
			continue
		}
		date, next, ok, err := client.Sample(ctx, def.Code, true)
		if err != nil {
			m.Warnings = append(m.Warnings, fmt.Sprintf("%s 拟生效样本读取失败: %v", def.Code, err))
			continue
		}
		// 没有拟生效文件，或文件对应的调样已经生效（当前样本已是新名单）。
		if !ok || date <= today {
			continue
		}
		added, removed := diffSample(current, next)
		if len(added) == 0 && len(removed) == 0 {
			continue
		}
		ev := model.Event{
			ID:            fmt.Sprintf("%s-%d-semi-annual", def.Code, date),
			IndexCode:     def.Code,
			Kind:          model.KindSemiAnnual,
			EffectiveDate: int(date),
			Added:         added,
			Removed:       removed,
			Source:        fmt.Sprintf("https://www.csindex.com.cn/#/indices/family/detail?indexCode=%s", def.Code),
		}
		// 生效日未到，官方名单还可能变，允许覆盖已有事件。
		if upsertEvent(files, ev) {
			changed = true
		}
	}
	if changed {
		if err := m.Save(files); err != nil {
			return false, err
		}
	}
	return changed, nil
}

// diffSample 返回 next 相对 current 的调入与调出。
func diffSample(current, next []csindex.SampleMember) (added, removed []model.Member) {
	cur := make(map[string]string, len(current))
	for _, m := range current {
		cur[m.Code] = m.Name
	}
	nextSet := make(map[string]string, len(next))
	for _, m := range next {
		nextSet[m.Code] = m.Name
	}
	for _, m := range next {
		if _, ok := cur[m.Code]; !ok {
			added = append(added, model.Member{Code: m.Code, Name: m.Name})
		}
	}
	for _, m := range current {
		if _, ok := nextSet[m.Code]; !ok {
			removed = append(removed, model.Member{Code: m.Code, Name: m.Name})
		}
	}
	sortMembers(added)
	sortMembers(removed)
	return added, removed
}

func sortMembers(list []model.Member) {
	sort.Slice(list, func(i, j int) bool { return list[i].Code < list[j].Code })
}

// upsertEvent 写入或更新事件；成员没变时返回 false。
func upsertEvent(files map[string]*model.EventsFile, ev model.Event) bool {
	file, ok := files[ev.IndexCode]
	if !ok {
		file = &model.EventsFile{Code: ev.IndexCode}
		files[ev.IndexCode] = file
	}
	for i, existing := range file.Events {
		if existing.ID != ev.ID {
			continue
		}
		if sameMembers(existing.Added, ev.Added) && sameMembers(existing.Removed, ev.Removed) {
			return false
		}
		file.Events[i] = ev
		sortEvents(file.Events)
		return true
	}
	file.Events = append(file.Events, ev)
	sortEvents(file.Events)
	return true
}

func sameMembers(a, b []model.Member) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].Code != b[i].Code || a[i].Name != b[i].Name {
			return false
		}
	}
	return true
}
