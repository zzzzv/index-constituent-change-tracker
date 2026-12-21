package main

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"index-tracker/internal/model"
	"index-tracker/internal/store"
)

// flakySource 在每只代码前 failUntil 次原始行情请求上返回错误，用来模拟限流。
type flakySource struct {
	name       string
	mu         sync.Mutex
	failUntil  map[string]int
	rawAttempt map[string]int
}

func newFlakySource(name string, failUntil map[string]int) *flakySource {
	return &flakySource{name: name, failUntil: failUntil, rawAttempt: map[string]int{}}
}

func (s *flakySource) Name() string                    { return s.name }
func (s *flakySource) Supports(string, bool) bool      { return true }
func (s *flakySource) Probe(ctx context.Context) error { return nil }
func (s *flakySource) Kline(ctx context.Context, code string, index, adjusted bool, begin, end model.Date) (quoteResult, error) {
	if !adjusted {
		s.mu.Lock()
		s.rawAttempt[code]++
		attempt := s.rawAttempt[code]
		s.mu.Unlock()
		if attempt <= s.failUntil[code] {
			return quoteResult{}, fmt.Errorf("transient failure for %s", code)
		}
	}
	return quoteResult{
		Name: "测试" + code,
		Bars: []model.Bar{{Date: 20261218, Close: 10}},
	}, nil
}

func testStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	return st
}

func TestFetchQuotesRetriesFailedCodes(t *testing.T) {
	oldDelay := fetchRetryDelay
	fetchRetryDelay = func(int) time.Duration { return 0 }
	t.Cleanup(func() { fetchRetryDelay = oldDelay })

	st := testStore(t)
	codes := []string{"00001", "00002", "00003"}
	for _, code := range codes {
		st.Merge(code, "测试"+code, "flaky",
			[]model.Bar{{Date: 20261217, Close: 9}},
			[]model.Bar{{Date: 20261217, Close: 9}})
	}
	src := newFlakySource("flaky", map[string]int{"00001": 1, "00002": 1, "00003": 1})
	if _, err := fetchQuotes(context.Background(), st, []quoteSource{src}, codes, 20261201, 20991231, false, 0); err != nil {
		t.Fatalf("fetchQuotes: %v", err)
	}
	for _, code := range codes {
		if got := st.Last(code, "flaky"); got != 20261218 {
			t.Errorf("%s last = %d, want 20261218", code, got)
		}
		if got := src.rawAttempt[code]; got != 2 {
			t.Errorf("%s raw attempts = %d, want 2（首轮失败 + 补抓成功）", code, got)
		}
	}
}

func TestFetchQuotesFailsWhenRecentCodeStillMissing(t *testing.T) {
	oldDelay := fetchRetryDelay
	fetchRetryDelay = func(int) time.Duration { return 0 }
	t.Cleanup(func() { fetchRetryDelay = oldDelay })

	st := testStore(t)
	// 其他代码已更新到最新，作为截止日参照。
	st.Merge("00001", "正常", "ok",
		[]model.Bar{{Date: 20261218, Close: 10}},
		[]model.Bar{{Date: 20261218, Close: 10}})
	// 近期仍在交易的代码抓取失败，不能静默发布半截数据。
	st.Merge("00002", "活跃", "flaky",
		[]model.Bar{{Date: 20261217, Close: 10}},
		[]model.Bar{{Date: 20261217, Close: 10}})
	// 早已退市的代码失败是常态。
	st.Merge("00003", "退市", "flaky",
		[]model.Bar{{Date: 20240102, Close: 1}},
		[]model.Bar{{Date: 20240102, Close: 1}})

	src := newFlakySource("flaky", map[string]int{"00002": 100, "00003": 100})
	_, err := fetchQuotes(context.Background(), st, []quoteSource{src}, []string{"00002", "00003"}, 20261201, 20991231, false, 0)
	if err == nil {
		t.Fatal("预期返回错误，实际成功")
	}
	if !strings.Contains(err.Error(), "00002") {
		t.Errorf("错误信息应包含 00002: %v", err)
	}
	if strings.Contains(err.Error(), "00003") {
		t.Errorf("退市代码 00003 不应被视为近期未更新: %v", err)
	}
}

func TestFetchQuotesIgnoresOldDelistedFailures(t *testing.T) {
	oldDelay := fetchRetryDelay
	fetchRetryDelay = func(int) time.Duration { return 0 }
	t.Cleanup(func() { fetchRetryDelay = oldDelay })

	st := testStore(t)
	st.Merge("00001", "正常", "ok",
		[]model.Bar{{Date: 20261218, Close: 10}},
		[]model.Bar{{Date: 20261218, Close: 10}})
	st.Merge("00003", "退市", "flaky",
		[]model.Bar{{Date: 20240102, Close: 1}},
		[]model.Bar{{Date: 20240102, Close: 1}})

	src := newFlakySource("flaky", map[string]int{"00003": 100})
	if _, err := fetchQuotes(context.Background(), st, []quoteSource{src}, []string{"00003"}, 20261201, 20991231, false, 0); err != nil {
		t.Fatalf("旧退市代码失败不应阻塞更新: %v", err)
	}
}
