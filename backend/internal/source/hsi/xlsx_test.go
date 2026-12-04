package hsi

import (
	"os"
	"testing"
)

// TestParseThematicReal 需要设置 HSI_XLSX_FILE。
func TestParseThematicReal(t *testing.T) {
	path := os.Getenv("HSI_XLSX_FILE")
	if path == "" {
		t.Skip("未设置 HSI_XLSX_FILE")
	}
	changes, err := ParseThematicXLSX(path)
	if err != nil {
		t.Fatal(err)
	}
	hsiii, ok := changes["HSIII"]
	if !ok {
		t.Fatalf("没有 HSIII：%+v", changes)
	}
	t.Logf("HSIII +%d -%d, HSHCI +%d -%d",
		len(hsiii.Added), len(hsiii.Removed), len(changes["HSHCI"].Added), len(changes["HSHCI"].Removed))
	if len(hsiii.Added)+len(hsiii.Removed) == 0 {
		t.Fatalf("HSIII 没有调仓")
	}
	for _, m := range hsiii.Added {
		t.Logf("add %s %s", m.Code, m.Name)
	}
	for _, m := range hsiii.Removed {
		t.Logf("del %s %s", m.Code, m.Name)
	}
}
