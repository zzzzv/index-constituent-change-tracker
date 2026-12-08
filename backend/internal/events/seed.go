package events

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"

	"index-tracker/internal/model"
)

// errSeedMissing 表示远端还没有这个指数的事件文件（首次发布前是正常情况）。
var errSeedMissing = errors.New("远端没有该事件文件")

// SeedRemote 从公开数据基址（<base>/events/<code>.json）补齐本地缺失的事件文件。
//
// 全新克隆时 data/events 是空的，先取站点上的历史事件，再让官网增量更新在其上叠加；
// 已存在的本地文件永不覆盖，避免远端较旧的副本冲掉本地刚抓到的结果。
// 返回成功补齐的指数代码与逐个失败原因，调用方决定是否作为告警展示。
func (m *Manager) SeedRemote(ctx context.Context, baseURL string) (seeded, problems []string) {
	base := strings.TrimSpace(baseURL)
	if base == "" {
		return nil, nil
	}
	base = strings.TrimRight(base, "/") + "/"

	existing, err := m.Load()
	if err != nil {
		return nil, []string{err.Error()}
	}

	client := &http.Client{Timeout: 20 * time.Second}
	for _, def := range model.Indices {
		if file, ok := existing[def.Code]; ok && len(file.Events) > 0 {
			continue
		}
		file, err := fetchSeed(ctx, client, base+"events/"+def.Code+".json", def.Code)
		if errors.Is(err, errSeedMissing) {
			continue
		}
		if err != nil {
			problems = append(problems, fmt.Sprintf("%s 事件种子下载失败: %v", def.Code, err))
			continue
		}
		if err := m.Save(map[string]*model.EventsFile{def.Code: file}); err != nil {
			problems = append(problems, fmt.Sprintf("%s 事件种子写入失败: %v", def.Code, err))
			continue
		}
		seeded = append(seeded, def.Code)
	}
	sort.Strings(seeded)
	return seeded, problems
}

func fetchSeed(ctx context.Context, client *http.Client, url, code string) (*model.EventsFile, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return nil, errSeedMissing
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, err
	}
	var file model.EventsFile
	if err := json.Unmarshal(raw, &file); err != nil {
		return nil, fmt.Errorf("解析 JSON 失败: %w", err)
	}
	if err := validateSeed(&file, code); err != nil {
		return nil, err
	}
	return &file, nil
}

// validateSeed 校验远端事件文件的形状，拒绝错位、空文件与未知类型，
// 避免把格式不符的数据写进 data/events 破坏后续增量。
func validateSeed(file *model.EventsFile, code string) error {
	if file.Code != code {
		return fmt.Errorf("文件里的指数代码是 %q，应为 %q", file.Code, code)
	}
	if len(file.Events) == 0 {
		return errors.New("事件列表为空")
	}
	seen := make(map[string]bool, len(file.Events))
	for i := range file.Events {
		ev := &file.Events[i]
		if ev.ID == "" {
			return fmt.Errorf("第 %d 条事件缺少 id", i+1)
		}
		if seen[ev.ID] {
			return fmt.Errorf("事件 id 重复: %s", ev.ID)
		}
		seen[ev.ID] = true
		if ev.IndexCode != code {
			return fmt.Errorf("事件 %s 的 indexCode 是 %q", ev.ID, ev.IndexCode)
		}
		if ev.EffectiveDate <= 0 {
			return fmt.Errorf("事件 %s 缺少生效日", ev.ID)
		}
		switch ev.Kind {
		case model.KindQuarterly, model.KindThematic, model.KindSemiAnnual, model.KindAdhoc:
		default:
			return fmt.Errorf("事件 %s 的类型 %q 不受支持", ev.ID, ev.Kind)
		}
		for _, m := range ev.Added {
			if m.Code == "" {
				return fmt.Errorf("事件 %s 有缺少代码的调入成分", ev.ID)
			}
		}
		for _, m := range ev.Removed {
			if m.Code == "" {
				return fmt.Errorf("事件 %s 有缺少代码的调出成分", ev.ID)
			}
		}
	}
	return nil
}
