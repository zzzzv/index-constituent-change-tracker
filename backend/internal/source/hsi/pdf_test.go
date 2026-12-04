package hsi

import (
	"os"
	"strings"
	"testing"
)

const synthetic = `Hang Seng Indexes Company Announces Index Review Results

Constituent changes will take effect on 7 September 2026 (Monday).

                                          Appendix 1
                                             Hang Seng Index
Constituent List (Assuming the rebalancing had been taken place on 19 August 2026)

Stock Code               Company                                 FAF (%)^                   Weighting (%) *
                                                                                    Before          After **

Financials (2 constituents)                                                        19.00                    18.00

           5             HSBC HOLDINGS                           100                10.00                     9.00
                                                                  40
           939           CCB (H)                                                    9.00                     9.00
                                                                 100
Appendix 1
                                             Hang Seng Index
Constituent List (Assuming the rebalancing had been taken place on 19 August 2026)

Stock Code               Company                                 FAF (%)^                   Weighting (%) *

Information Technology (2 constituents)                                            81.00                    82.00

           700           TENCENT                                 70                41.00                     41.00
           1347          HUA HONG GRACE                                             40.00                     40.00
           780           TONGCHENGTRAVEL                                            0.54                        -
           9903          ILUVATAR COREX (H)                                           -                       1.00

Total (5 constituents)                                                            100.00                   100.00

                                          Hang Seng China Enterprises Index                                          Appendix 2
Constituent List (Assuming the rebalancing had taken place on 19 August 2026)

Stock Code               Company                                 FAF (%)^                   Weighting (%) *
                                                                                    Before          After **

           700           TENCENT                                 70                20.00                     20.00
           939           CCB (H)                                                    20.00                     20.00
           1             CKH HOLDINGS                                               7.50                      7.50
           2             CLP HOLDINGS                                               7.50                      7.50
           3             HK & CHINA GAS                                             7.50                      7.50
           6             POWER ASSETS                                               7.50                      7.50
           11            HANG SENG BANK                                             7.50                      7.50
           12            HENDERSON LAND                                             7.50                      7.50
           16            SHK PROPERTIES                                             7.50                      7.50
           17            NEW WORLD DEV                                              7.50                      7.50
`

func TestParseReviewSynthetic(t *testing.T) {
	review, err := ParseReview(synthetic, 20260821, "test")
	if err != nil {
		t.Fatalf("ParseReview: %v", err)
	}
	if review.EffectiveDate != 20260907 {
		t.Fatalf("effective = %d", review.EffectiveDate)
	}
	if review.CalcDate != 20260819 {
		t.Fatalf("calc = %d", review.CalcDate)
	}
	if len(review.Events) != 2 {
		t.Fatalf("events = %d, want 2", len(review.Events))
	}
	hsi := review.Events[0]
	if hsi.IndexCode != "HSI" {
		t.Fatalf("index = %s", hsi.IndexCode)
	}
	if len(hsi.Before.Weights) != 5 || len(hsi.After.Weights) != 5 {
		t.Fatalf("before=%d after=%d", len(hsi.Before.Weights), len(hsi.After.Weights))
	}
	if len(hsi.Added) != 1 || hsi.Added[0].Code != "09903" {
		t.Fatalf("added = %+v", hsi.Added)
	}
	if len(hsi.Removed) != 1 || hsi.Removed[0].Code != "00780" {
		t.Fatalf("removed = %+v", hsi.Removed)
	}
	if hsi.Before.Names["00005"] != "HSBC HOLDINGS" {
		t.Fatalf("name = %q", hsi.Before.Names["00005"])
	}
}

// TestSplitRow 覆盖表格中 FAF、脚注与权重混排的情况。
func TestSplitRow(t *testing.T) {
	cases := []struct {
		in   string
		name string
		vals []string
	}{
		{"MIDEA GROUP (H)                                  95   #          -                        0.33", "MIDEA GROUP (H)", []string{"-", "0.33"}},
		{"MIDEA GROUP (H)                                      95    #              1.54                         1.47", "MIDEA GROUP (H)", []string{"1.54", "1.47"}},
		{"J&T EXPRESS - W 65 # 1.2 1.1", "J&T EXPRESS-W", []string{"1.2", "1.1"}},
		{"HSBC HOLDINGS 5.2 ##", "HSBC HOLDINGS", []string{"5.2"}},
		{"AUTOHOME-S 6 # - 0.05", "AUTOHOME-S", []string{"-", "0.05"}},
		{"TENCENT 8.12 7.95", "TENCENT", []string{"8.12", "7.95"}},
	}
	for _, c := range cases {
		vals, name := splitRow(c.in)
		if name != c.name {
			t.Errorf("splitRow(%q) name = %q, want %q", c.in, name, c.name)
		}
		if len(vals) != len(c.vals) {
			t.Errorf("splitRow(%q) vals = %v, want %v", c.in, vals, c.vals)
			continue
		}
		for i := range vals {
			if vals[i] != c.vals[i] {
				t.Errorf("splitRow(%q) vals = %v, want %v", c.in, vals, c.vals)
				break
			}
		}
	}
}

// TestParseRealReview 在设置了 HSI_TEXT_FILE 时用真实公告跑一遍，便于本地排错。
func TestParseRealReview(t *testing.T) {
	path := os.Getenv("HSI_TEXT_FILE")
	if path == "" {
		t.Skip("未设置 HSI_TEXT_FILE")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	review, err := ParseReview(string(raw), 20260821, "test")
	if err != nil {
		t.Fatalf("ParseReview: %v", err)
	}
	if len(review.Events) < 3 {
		t.Fatalf("events = %d: %s", len(review.Events), strings.Join(review.Warnings, "; "))
	}
	for _, ev := range review.Events {
		t.Logf("%s before=%d after=%d added=%d removed=%d", ev.IndexCode, len(ev.Before.Weights), len(ev.After.Weights), len(ev.Added), len(ev.Removed))
	}
	if len(review.Warnings) > 0 {
		t.Fatalf("warnings: %s", strings.Join(review.Warnings, "; "))
	}
	// 附录 1 跨页重复标题，必须合并成一份 95 只成分的快照。
	for _, ev := range review.Events {
		if ev.IndexCode == "HSI" {
			if len(ev.Before.Weights) != 93 || len(ev.After.Weights) != 95 {
				t.Fatalf("HSI before/after = %d/%d, want 93/95", len(ev.Before.Weights), len(ev.After.Weights))
			}
			if len(ev.Added) != 2 || ev.Added[0].Code != "01347" {
				t.Fatalf("HSI added = %+v", ev.Added)
			}
		}
	}
}
