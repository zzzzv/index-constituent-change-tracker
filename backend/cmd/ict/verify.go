package main

import (
	"flag"
	"fmt"
	"log/slog"
	"path/filepath"
	"time"

	"index-tracker/internal/events"
	"index-tracker/internal/model"
	"index-tracker/internal/source/hsi"
	"index-tracker/internal/store"
)

func runVerify(args []string) error {
	fs := flag.NewFlagSet("verify", flag.ContinueOnError)
	dataDir := fs.String("data", "data", "数据目录")
	if err := fs.Parse(args); err != nil {
		return err
	}

	mgr := events.New(filepath.Join(*dataDir, "events"), filepath.Join(*dataDir, "cache", "events"), hsi.New())
	files, err := mgr.Load()
	if err != nil {
		return err
	}
	st, err := store.Open(*dataDir)
	if err != nil {
		return err
	}
	now := time.Now().In(time.FixedZone("HKT", 8*3600))
	today := model.Date(now.Year()*10000 + int(now.Month())*100 + now.Day())

	var problems int
	total := 0
	for code, file := range files {
		if _, ok := model.IndexByCode(code); !ok {
			fmt.Printf("✖ 未知指数代码 %s\n", code)
			problems++
		}
		for _, ev := range file.Events {
			total++
			if msg := checkEvent(st, code, ev, today); msg != "" {
				fmt.Printf("✖ %s: %s\n", ev.ID, msg)
				problems++
			}
			if ev.EffectiveDate > 0 {
				if wd := model.Date(ev.EffectiveDate).Time().Weekday(); wd == time.Saturday || wd == time.Sunday {
					slog.Warn("生效日不是工作日", "event", ev.ID, "date", ev.EffectiveDate)
				}
			}
		}
	}
	fmt.Printf("事件 %d 条，问题 %d 处\n", total, problems)
	if problems > 0 {
		return fmt.Errorf("校验未通过")
	}
	return nil
}

func checkEvent(st *store.Store, code string, ev model.Event, today model.Date) string {
	if ev.Before != nil && len(ev.Before.Weights) > 0 {
		var sum float64
		for _, w := range ev.Before.Weights {
			sum += w
		}
		if sum < 98 || sum > 102 {
			return fmt.Sprintf("Before 权重合计 %.2f", sum)
		}
	}
	if ev.After != nil && len(ev.After.Weights) > 0 {
		var sum float64
		for _, w := range ev.After.Weights {
			sum += w
		}
		if sum < 98 || sum > 102 {
			return fmt.Sprintf("After 权重合计 %.2f", sum)
		}
	}
	if ev.Before != nil && ev.After != nil && len(ev.Before.Weights) > 0 {
		for _, m := range ev.Added {
			if _, ok := ev.After.Weights[m.Code]; !ok {
				return fmt.Sprintf("调入 %s 不在 After 快照", m.Code)
			}
			if _, ok := ev.Before.Weights[m.Code]; ok {
				return fmt.Sprintf("调入 %s 仍在 Before 快照", m.Code)
			}
		}
		for _, m := range ev.Removed {
			if _, ok := ev.Before.Weights[m.Code]; !ok {
				return fmt.Sprintf("调出 %s 不在 Before 快照", m.Code)
			}
			if _, ok := ev.After.Weights[m.Code]; ok {
				return fmt.Sprintf("调出 %s 仍在 After 快照", m.Code)
			}
		}
	}
	if model.Date(ev.EffectiveDate) > today {
		// 未生效的事件还没有对应行情可校验。
		return ""
	}
	for _, m := range ev.Added {
		if !hasQuoteAfter(st, m.Code, model.Date(ev.EffectiveDate)) {
			return fmt.Sprintf("调入 %s 在生效日之后没有行情", m.Code)
		}
	}
	for _, m := range ev.Removed {
		last, ok := lastQuoteDate(st, m.Code)
		if !ok {
			return fmt.Sprintf("调出 %s 没有任何行情", m.Code)
		}
		// 因退市被剔除的样本，行情止于退市日（早于生效日），不属于数据缺失。
		if last < model.Date(ev.EffectiveDate) {
			slog.Warn("调出成分在生效日前已退市", "event", ev.ID, "code", m.Code, "last", last)
			continue
		}
	}
	return ""
}

func hasQuoteAfter(st *store.Store, code string, date model.Date) bool {
	last, ok := lastQuoteDate(st, code)
	return ok && last >= date
}

func lastQuoteDate(st *store.Store, code string) (model.Date, bool) {
	series, ok := st.Pick(code)
	if !ok || len(series.Price) == 0 {
		return 0, false
	}
	return series.Price[len(series.Price)-1].Date, true
}
