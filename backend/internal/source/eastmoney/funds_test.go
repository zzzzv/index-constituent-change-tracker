package eastmoney

import "testing"

func TestParseFundList(t *testing.T) {
	body := []byte("\ufeffvar r = [[\"000071\",\"HXHSETFLJA\",\"华夏恒生ETF联接A\",\"指数型-海外股票\",\"HUAXIAHESHENGETFLIANJIEA\"],[\"009301\",\"HSQHDZZQA\",\"恒生前海短债债券A\",\"债券型-中短债\",\"HESHENGQIANHAIDUANZHAI\"],[\"bad\"]];")

	items, err := parseFundList(body)
	if err != nil {
		t.Fatalf("parseFundList: %v", err)
	}
	if len(items) != 2 {
		t.Fatalf("want 2 items, got %d: %+v", len(items), items)
	}
	if items[0].Code != "000071" || items[0].Name != "华夏恒生ETF联接A" || items[0].Type != "指数型-海外股票" {
		t.Errorf("unexpected first item: %+v", items[0])
	}
	if items[1].Code != "009301" {
		t.Errorf("unexpected second item: %+v", items[1])
	}
}

func TestParseFundListRejectsGarbage(t *testing.T) {
	if _, err := parseFundList([]byte("<html>blocked</html>")); err == nil {
		t.Fatal("want error for non-list body")
	}
}
